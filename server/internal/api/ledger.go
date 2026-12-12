package api

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

// Account Ledger: shop operating expenses. Fully independent of documents,
// invoices and payments — nothing here reads or writes those tables, so sales
// reports are never altered and nothing is double counted.

// ledgerAuth = role permission + the per-company "account_ledger" feature
// flag the SaaS owner toggles in Owner Portal → Company → Feature access.
func (s *Server) ledgerAuth(perm string, h http.HandlerFunc) http.HandlerFunc {
	return s.auth(perm, func(w http.ResponseWriter, r *http.Request) {
		f, err := s.loadMergedFeatures(r, companyFrom(r.Context()))
		if err != nil {
			handleErr(w, err)
			return
		}
		if !f["account_ledger"] {
			writeJSON(w, 403, map[string]any{
				"error":        "Account Ledger is not enabled for your shop. Contact your Fixora administrator.",
				"missingAddon": "account_ledger",
			})
			return
		}
		h(w, r)
	})
}

func (s *Server) ledgerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ledger/expenses", s.ledgerAuth("ledger.view", s.listExpenses))
	mux.HandleFunc("POST /api/ledger/expenses", s.ledgerAuth("ledger.edit", s.createExpense))
	mux.HandleFunc("GET /api/ledger/expenses/{id}", s.ledgerAuth("ledger.view", s.getExpense))
	mux.HandleFunc("PUT /api/ledger/expenses/{id}", s.ledgerAuth("ledger.edit", s.updateExpense))
	mux.HandleFunc("DELETE /api/ledger/expenses/{id}", s.ledgerAuth("ledger.edit", s.deleteExpense))
	mux.HandleFunc("POST /api/ledger/expenses/{id}/receipt", s.ledgerAuth("ledger.edit", s.uploadExpenseReceipt))
	mux.HandleFunc("GET /api/ledger/expenses/{id}/receipt", s.ledgerAuth("ledger.view", s.downloadExpenseReceipt))
	mux.HandleFunc("DELETE /api/ledger/expenses/{id}/receipt", s.ledgerAuth("ledger.edit", s.deleteExpenseReceipt))
	mux.HandleFunc("GET /api/ledger/summary", s.ledgerAuth("ledger.view", s.ledgerSummary))
	mux.HandleFunc("GET /api/ledger/report", s.ledgerAuth("ledger.view", s.ledgerReport))
	mux.HandleFunc("GET /api/ledger/categories", s.ledgerAuth("ledger.view", s.listExpenseCategories))
	mux.HandleFunc("POST /api/ledger/categories", s.ledgerAuth("ledger.edit", s.createExpenseCategory))
	mux.HandleFunc("DELETE /api/ledger/categories/{id}", s.ledgerAuth("ledger.edit", s.deleteExpenseCategory))
}

var expensePaymentMethods = map[string]string{
	"cash": "Cash", "credit_card": "Credit Card", "debit_card": "Debit Card",
	"bank_transfer": "Bank Transfer", "check": "Check", "other": "Other",
}

// maxMoney matches numeric(12,2).
var maxMoney = decimal.New(1, 10)

// parseMoney parses a user-entered amount exactly (no float rounding).
// Empty is zero unless required. Rejects negatives, >2 decimals and overflow.
func parseMoney(raw any, required bool) (decimal.Decimal, string) {
	s := ""
	if raw != nil {
		s = strings.TrimSpace(fmt.Sprint(raw))
	}
	if s == "" {
		if required {
			return decimal.Zero, "Required."
		}
		return decimal.Zero, ""
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return decimal.Zero, "Enter a valid amount."
	}
	if d.IsNegative() {
		return decimal.Zero, "Cannot be negative."
	}
	if !d.Equal(d.Round(2)) {
		return decimal.Zero, "Use at most 2 decimal places."
	}
	if d.GreaterThanOrEqual(maxMoney) {
		return decimal.Zero, "Amount is too large."
	}
	return d, ""
}

type expenseInput struct {
	Date          string `json:"date"`
	CategoryID    any    `json:"categoryId"`
	Description   string `json:"description"`
	Vendor        string `json:"vendor"`
	Reference     string `json:"reference"`
	PaymentMethod string `json:"paymentMethod"`
	Amount        any    `json:"amount"`
	Tax           any    `json:"tax"`
	Notes         string `json:"notes"`
}

type expenseValues struct {
	date, description, vendor, reference, method, notes string
	categoryID                                          int64
	amount, tax                                         decimal.Decimal
}

func (in expenseInput) validate() (expenseValues, error) {
	v := expenseValues{
		date: strings.TrimSpace(in.Date), description: strings.TrimSpace(in.Description),
		vendor: strings.TrimSpace(in.Vendor), reference: strings.TrimSpace(in.Reference),
		method: strings.TrimSpace(in.PaymentMethod), notes: strings.TrimSpace(in.Notes),
	}
	ve := ValidationError{}
	if t, err := time.Parse("2006-01-02", v.date); err != nil || t.Year() < 1900 || t.Year() > 2200 {
		ve["date"] = "Enter a valid date."
	}
	if in.CategoryID != nil {
		v.categoryID, _ = strconv.ParseInt(strings.TrimSpace(fmt.Sprint(in.CategoryID)), 10, 64)
	}
	if v.categoryID <= 0 {
		ve["categoryId"] = "Choose a category."
	}
	lim := func(field, val, label string, max int, required bool) {
		if required && val == "" {
			ve[field] = label + " is required."
		} else if len([]rune(val)) > max {
			ve[field] = fmt.Sprintf("%s must be %d characters or fewer.", label, max)
		}
	}
	lim("description", v.description, "Description", 500, true)
	lim("vendor", v.vendor, "Vendor/Payee", 200, true)
	lim("reference", v.reference, "Reference #", 100, false)
	lim("notes", v.notes, "Notes", 2000, false)
	if _, ok := expensePaymentMethods[v.method]; !ok {
		ve["paymentMethod"] = "Choose a payment method."
	}
	var msg string
	if v.amount, msg = parseMoney(in.Amount, true); msg != "" {
		ve["amount"] = msg
	} else if v.amount.IsZero() {
		ve["amount"] = "Amount must be greater than zero."
	}
	if v.tax, msg = parseMoney(in.Tax, false); msg != "" {
		ve["tax"] = msg
	}
	if v.amount.Add(v.tax).GreaterThanOrEqual(maxMoney) {
		ve["amount"] = "Amount is too large."
	}
	if len(ve) > 0 {
		return v, ve
	}
	return v, nil
}

// ---------------------------------------------------------------- filters

const expenseFrom = ` FROM expenses e JOIN expense_categories c ON c.id = e.category_id `

func validDate(s string) bool { _, err := time.Parse("2006-01-02", s); return err == nil }

// expenseWhere scopes every ledger query to the caller's company (from the
// signed token, never the request) plus optional filters.
func expenseWhere(r *http.Request, cid string) (string, []any) {
	q := r.URL.Query()
	w := []string{"e.company_id::text = $1"}
	a := []any{cid}
	add := func(sql string, v any) { a = append(a, v); w = append(w, fmt.Sprintf(sql, len(a))) }
	if s := q.Get("from"); validDate(s) {
		add("e.expense_date >= $%d::date", s)
	}
	if s := q.Get("to"); validDate(s) {
		add("e.expense_date <= $%d::date", s)
	}
	if id, err := strconv.ParseInt(q.Get("category_id"), 10, 64); err == nil {
		add("e.category_id = $%d", id)
	}
	if pm := q.Get("payment_method"); expensePaymentMethods[pm] != "" {
		add("e.payment_method = $%d", pm)
	}
	if s := strings.TrimSpace(q.Get("q")); s != "" {
		s = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
		a = append(a, "%"+s+"%")
		w = append(w, fmt.Sprintf("(e.description ILIKE $%[1]d OR e.vendor ILIKE $%[1]d OR e.expense_number ILIKE $%[1]d OR e.reference_no ILIKE $%[1]d OR e.notes ILIKE $%[1]d OR c.name ILIKE $%[1]d)", len(a)))
	}
	return strings.Join(w, " AND "), a
}

// shopLocale returns the shop's currency (active labor rate), timezone and
// "today" in that timezone. Falls back to USD / UTC.
func (s *Server) shopLocale(ctx context.Context, cid string) (currency, tz, today string) {
	currency, tz = "USD", "UTC"
	s.db.QueryRow(ctx, `SELECT btrim(currency) FROM labor_rates WHERE company_id::text = $1 AND active ORDER BY effective_date DESC LIMIT 1`, cid).Scan(&currency)
	s.db.QueryRow(ctx, `SELECT coalesce(nullif(timezone, ''), 'UTC') FROM companies WHERE id::text = $1`, cid).Scan(&tz)
	if err := s.db.QueryRow(ctx, `SELECT (now() AT TIME ZONE $1)::date::text`, tz).Scan(&today); err != nil {
		tz = "UTC"
		s.db.QueryRow(ctx, `SELECT (now() AT TIME ZONE 'UTC')::date::text`).Scan(&today)
	}
	return
}

// ---------------------------------------------------------------- read

const expenseCols = `e.id::text, e.expense_number, e.expense_date::text, e.category_id, c.name,
	e.description, e.vendor, e.reference_no, e.payment_method, e.amount::text, e.tax::text, e.total::text,
	e.notes, coalesce(e.receipt_name, ''), coalesce(e.receipt_mime, ''), coalesce(e.receipt_size, 0),
	e.created_by, e.updated_by, e.created_at, e.updated_at`

func scanExpense(row pgx.Row) (map[string]any, error) {
	var id, num, date, cat, desc, vendor, ref, method, amt, tax, tot, notes, rName, rMime, cBy, uBy string
	var catID int64
	var rSize int
	var cAt, uAt time.Time
	if err := row.Scan(&id, &num, &date, &catID, &cat, &desc, &vendor, &ref, &method, &amt, &tax, &tot,
		&notes, &rName, &rMime, &rSize, &cBy, &uBy, &cAt, &uAt); err != nil {
		return nil, err
	}
	return map[string]any{
		"id": id, "expenseNumber": num, "date": date, "categoryId": catID, "category": cat,
		"description": desc, "vendor": vendor, "reference": ref, "paymentMethod": method,
		"paymentMethodLabel": expensePaymentMethods[method],
		"amount": dec(amt), "tax": dec(tax), "total": dec(tot), "notes": notes,
		"hasReceipt": rName != "", "receiptName": rName, "receiptMime": rMime, "receiptSize": rSize,
		"createdBy": cBy, "updatedBy": uBy, "createdAt": cAt, "updatedAt": uAt,
	}, nil
}

var expenseSorts = map[string]string{
	"date": "e.expense_date", "number": "e.expense_number", "category": "lower(c.name)",
	"description": "lower(e.description)", "vendor": "lower(e.vendor)", "payment_method": "e.payment_method",
	"amount": "e.amount", "tax": "e.tax", "total": "e.total", "created_by": "lower(e.created_by)",
}

func (s *Server) listExpenses(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	where, args := expenseWhere(r, companyFrom(r.Context()))
	sortCol, ok := expenseSorts[q.Get("sort")]
	if !ok {
		sortCol = "e.expense_date"
	}
	dir := "DESC"
	if q.Get("dir") == "asc" {
		dir = "ASC"
	}
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 200 {
		limit = 25
	}
	var total int64
	if err := s.db.QueryRow(r.Context(), `SELECT count(*)`+expenseFrom+`WHERE `+where, args...).Scan(&total); err != nil {
		handleErr(w, err)
		return
	}
	rows, err := s.db.Query(r.Context(), `SELECT `+expenseCols+expenseFrom+`WHERE `+where+
		` ORDER BY `+sortCol+` `+dir+`, e.created_at DESC LIMIT `+strconv.Itoa(limit)+` OFFSET `+strconv.Itoa((page-1)*limit), args...)
	if err != nil {
		handleErr(w, err)
		return
	}
	defer rows.Close()
	list := []map[string]any{}
	for rows.Next() {
		e, err := scanExpense(rows)
		if err != nil {
			handleErr(w, err)
			return
		}
		list = append(list, e)
	}
	if err := rows.Err(); err != nil {
		handleErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"expenses": list, "total": total, "page": page, "limit": limit})
}

func (s *Server) getExpense(w http.ResponseWriter, r *http.Request) {
	e, err := scanExpense(s.db.QueryRow(r.Context(), `SELECT `+expenseCols+expenseFrom+
		`WHERE e.id::text = $1 AND e.company_id::text = $2`, r.PathValue("id"), companyFrom(r.Context())))
	if err != nil {
		handleErr(w, err)
		return
	}
	writeJSON(w, 200, e)
}

func (s *Server) ledgerSummary(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cid := companyFrom(ctx)
	currency, tz, today := s.shopLocale(ctx, cid)
	where, args := expenseWhere(r, cid)
	var filtered string
	var count int64
	if err := s.db.QueryRow(ctx, `SELECT coalesce(sum(e.total), 0)::text, count(*)`+expenseFrom+`WHERE `+where, args...).Scan(&filtered, &count); err != nil {
		handleErr(w, err)
		return
	}
	var day, month, year, all string
	err := s.db.QueryRow(ctx, `
		SELECT coalesce(sum(total) FILTER (WHERE expense_date = $2::date), 0)::text,
		       coalesce(sum(total) FILTER (WHERE expense_date >= date_trunc('month', $2::date) AND expense_date < date_trunc('month', $2::date) + interval '1 month'), 0)::text,
		       coalesce(sum(total) FILTER (WHERE expense_date >= date_trunc('year', $2::date) AND expense_date < date_trunc('year', $2::date) + interval '1 year'), 0)::text,
		       coalesce(sum(total), 0)::text
		FROM expenses WHERE company_id::text = $1`, cid, today).Scan(&day, &month, &year, &all)
	if err != nil {
		handleErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{
		"currency": currency, "timezone": tz, "today": today,
		"total": dec(filtered), "count": count,
		"todayTotal": dec(day), "monthTotal": dec(month), "yearTotal": dec(year), "allTimeTotal": dec(all),
	})
}

// ledgerReport is the optional "Include Account Ledger Expenses" block for the
// Reports pages. It is a separate endpoint so existing report APIs are untouched.
func (s *Server) ledgerReport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cid := companyFrom(ctx)
	currency, _, _ := s.shopLocale(ctx, cid)
	where, args := expenseWhere(r, cid)

	var amt, tax, tot string
	var count int64
	if err := s.db.QueryRow(ctx, `SELECT coalesce(sum(e.amount),0)::text, coalesce(sum(e.tax),0)::text, coalesce(sum(e.total),0)::text, count(*)`+
		expenseFrom+`WHERE `+where, args...).Scan(&amt, &tax, &tot, &count); err != nil {
		handleErr(w, err)
		return
	}
	group := func(key, label string) ([]map[string]any, error) {
		rows, err := s.db.Query(ctx, `SELECT `+key+`, count(*), coalesce(sum(e.amount),0)::text, coalesce(sum(e.tax),0)::text, coalesce(sum(e.total),0)::text`+
			expenseFrom+`WHERE `+where+` GROUP BY 1 ORDER BY sum(e.total) DESC`, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var k, a, t, tt string
			var n int64
			if err := rows.Scan(&k, &n, &a, &t, &tt); err != nil {
				return nil, err
			}
			if label == "paymentMethod" {
				k = expensePaymentMethods[k]
			}
			out = append(out, map[string]any{label: k, "count": n, "amount": dec(a), "tax": dec(t), "total": dec(tt)})
		}
		return out, rows.Err()
	}
	byCat, err := group("c.name", "category")
	if err != nil {
		handleErr(w, err)
		return
	}
	byMethod, err := group("e.payment_method", "paymentMethod")
	if err != nil {
		handleErr(w, err)
		return
	}
	// ponytail: detail capped at 5000 rows; paginate if a shop ever exceeds it per report.
	rows, err := s.db.Query(ctx, `SELECT `+expenseCols+expenseFrom+`WHERE `+where+` ORDER BY e.expense_date, e.expense_number LIMIT 5000`, args...)
	if err != nil {
		handleErr(w, err)
		return
	}
	defer rows.Close()
	list := []map[string]any{}
	for rows.Next() {
		e, err := scanExpense(rows)
		if err != nil {
			handleErr(w, err)
			return
		}
		list = append(list, e)
	}
	if err := rows.Err(); err != nil {
		handleErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{
		"currency": currency, "count": count,
		"amount": dec(amt), "tax": dec(tax), "total": dec(tot),
		"byCategory": byCat, "byPaymentMethod": byMethod,
		"expenses": list, "truncated": count > int64(len(list)),
	})
}

// ---------------------------------------------------------------- write

func checkCategory(ctx context.Context, tx pgx.Tx, id int64, cid string) (string, error) {
	var name string
	err := tx.QueryRow(ctx, `SELECT name FROM expense_categories WHERE id = $1 AND (company_id IS NULL OR company_id::text = $2)`, id, cid).Scan(&name)
	if err == pgx.ErrNoRows {
		return "", ValidationError{"categoryId": "Choose a category."}
	}
	return name, err
}

func (s *Server) createExpense(w http.ResponseWriter, r *http.Request) {
	var in expenseInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "Invalid request.")
		return
	}
	v, err := in.validate()
	if err != nil {
		handleErr(w, err)
		return
	}
	ctx := r.Context()
	u := userFrom(ctx)
	cid := u.CompanyID
	var id string
	err = s.tx(ctx, func(tx pgx.Tx) error {
		cat, err := checkCategory(ctx, tx, v.categoryID, cid)
		if err != nil {
			return err
		}
		var n int64
		if err := tx.QueryRow(ctx, `INSERT INTO expense_counters (company_id, last_no) VALUES ($1::uuid, 1)
			ON CONFLICT (company_id) DO UPDATE SET last_no = expense_counters.last_no + 1 RETURNING last_no`, cid).Scan(&n); err != nil {
			return err
		}
		num := fmt.Sprintf("EXP-%06d", n)
		if err := tx.QueryRow(ctx, `INSERT INTO expenses (company_id, expense_number, expense_date, category_id, description, vendor,
			reference_no, payment_method, amount, tax, notes, created_by, updated_by)
			VALUES ($1::uuid, $2, $3::date, $4, $5, $6, $7, $8, $9::numeric, $10::numeric, $11, $12, $12) RETURNING id::text`,
			cid, num, v.date, v.categoryID, v.description, v.vendor, v.reference, v.method,
			v.amount.StringFixed(2), v.tax.StringFixed(2), v.notes, u.Name).Scan(&id); err != nil {
			return err
		}
		return audit(ctx, tx, u, "expense", id, "create", num, "",
			fmt.Sprintf("%s · %s · %s · %s", v.date, cat, v.vendor, v.amount.Add(v.tax).StringFixed(2)), cid)
	})
	if err != nil {
		handleErr(w, err)
		return
	}
	e, err := scanExpense(s.db.QueryRow(ctx, `SELECT `+expenseCols+expenseFrom+`WHERE e.id::text = $1`, id))
	if err != nil {
		handleErr(w, err)
		return
	}
	writeJSON(w, 201, e)
}

func (s *Server) updateExpense(w http.ResponseWriter, r *http.Request) {
	var in expenseInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "Invalid request.")
		return
	}
	v, err := in.validate()
	if err != nil {
		handleErr(w, err)
		return
	}
	ctx := r.Context()
	u := userFrom(ctx)
	cid := u.CompanyID
	id := r.PathValue("id")
	err = s.tx(ctx, func(tx pgx.Tx) error {
		var o expenseValues
		var oAmt, oTax, num string
		if err := tx.QueryRow(ctx, `SELECT expense_number, expense_date::text, category_id, description, vendor, reference_no, payment_method,
			amount::text, tax::text, notes FROM expenses WHERE id::text = $1 AND company_id::text = $2 FOR UPDATE`, id, cid).
			Scan(&num, &o.date, &o.categoryID, &o.description, &o.vendor, &o.reference, &o.method, &oAmt, &oTax, &o.notes); err != nil {
			return err
		}
		if _, err := checkCategory(ctx, tx, v.categoryID, cid); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE expenses SET expense_date = $1::date, category_id = $2, description = $3, vendor = $4,
			reference_no = $5, payment_method = $6, amount = $7::numeric, tax = $8::numeric, notes = $9, updated_by = $10, updated_at = now()
			WHERE id::text = $11 AND company_id::text = $12`,
			v.date, v.categoryID, v.description, v.vendor, v.reference, v.method,
			v.amount.StringFixed(2), v.tax.StringFixed(2), v.notes, u.Name, id, cid); err != nil {
			return err
		}
		changes := [][3]string{
			{"date", o.date, v.date},
			{"category", strconv.FormatInt(o.categoryID, 10), strconv.FormatInt(v.categoryID, 10)},
			{"description", o.description, v.description},
			{"vendor", o.vendor, v.vendor},
			{"reference", o.reference, v.reference},
			{"paymentMethod", o.method, v.method},
			{"amount", dec(oAmt).StringFixed(2), v.amount.StringFixed(2)},
			{"tax", dec(oTax).StringFixed(2), v.tax.StringFixed(2)},
			{"notes", o.notes, v.notes},
		}
		for _, c := range changes {
			if c[1] != c[2] {
				if err := audit(ctx, tx, u, "expense", id, "update", num+" "+c[0], c[1], c[2], cid); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		handleErr(w, err)
		return
	}
	s.getExpense(w, r)
}

func (s *Server) deleteExpense(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := userFrom(ctx)
	cid := u.CompanyID
	id := r.PathValue("id")
	var receipt string
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var num, date, vendor, total string
		if err := tx.QueryRow(ctx, `DELETE FROM expenses WHERE id::text = $1 AND company_id::text = $2
			RETURNING expense_number, expense_date::text, vendor, total::text, coalesce(receipt_path, '')`, id, cid).
			Scan(&num, &date, &vendor, &total, &receipt); err != nil {
			return err
		}
		return audit(ctx, tx, u, "expense", id, "delete", num, fmt.Sprintf("%s · %s · %s", date, vendor, total), "", cid)
	})
	if err != nil {
		handleErr(w, err)
		return
	}
	removeReceipt(receipt)
	w.WriteHeader(204)
}

// ---------------------------------------------------------------- receipts

var receiptExt = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "application/pdf": ".pdf"}

// receipts live on disk under UPLOAD_DIR (the /data volume in production);
// the database stores only the relative path.
func receiptAbs(rel string) (string, bool) {
	if rel == "" || strings.Contains(rel, "..") || filepath.IsAbs(rel) {
		return "", false
	}
	return filepath.Join(photoBaseDir(), filepath.FromSlash(rel)), true
}

func removeReceipt(rel string) {
	if p, ok := receiptAbs(rel); ok {
		_ = os.Remove(p)
	}
}

func (s *Server) uploadExpenseReceipt(w http.ResponseWriter, r *http.Request) {
	name, mime, data, err := readUpload(r, 10<<20, docTypes)
	if err != nil {
		if he, ok := err.(httpError); ok && he.status == 415 {
			err = errStatus(415, "Receipt must be a PDF, PNG, JPG or WebP file.")
		}
		handleErr(w, err)
		return
	}
	ctx := r.Context()
	u := userFrom(ctx)
	cid := u.CompanyID
	id := r.PathValue("id")
	if strings.ContainsAny(cid, `/\.:`) || cid == "" {
		writeErr(w, 400, "Invalid company.")
		return
	}
	var exists bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM expenses WHERE id::text = $1 AND company_id::text = $2)`, id, cid).Scan(&exists); err != nil || !exists {
		writeErr(w, 404, "Not found.")
		return
	}
	rnd, err := randomHex(16)
	if err != nil {
		handleErr(w, err)
		return
	}
	rel := "expense-receipts/" + cid + "/" + rnd + receiptExt[mime]
	abs, _ := receiptAbs(rel)
	if err := os.MkdirAll(filepath.Dir(abs), 0o750); err != nil {
		handleErr(w, err)
		return
	}
	if err := os.WriteFile(abs, data, 0o640); err != nil {
		handleErr(w, err)
		return
	}
	var old string
	err = s.tx(ctx, func(tx pgx.Tx) error {
		var num, oldName string
		if err := tx.QueryRow(ctx, `SELECT expense_number, coalesce(receipt_path, ''), coalesce(receipt_name, '') FROM expenses
			WHERE id::text = $1 AND company_id::text = $2 FOR UPDATE`, id, cid).Scan(&num, &old, &oldName); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE expenses SET receipt_path = $1, receipt_name = $2, receipt_mime = $3, receipt_size = $4,
			updated_by = $5, updated_at = now() WHERE id::text = $6`, rel, name, mime, len(data), u.Name, id); err != nil {
			return err
		}
		return audit(ctx, tx, u, "expense", id, "update", num+" receipt", oldName, name, cid)
	})
	if err != nil {
		removeReceipt(rel)
		handleErr(w, err)
		return
	}
	removeReceipt(old)
	s.getExpense(w, r)
}

func (s *Server) downloadExpenseReceipt(w http.ResponseWriter, r *http.Request) {
	var rel, name, mime string
	err := s.db.QueryRow(r.Context(), `SELECT coalesce(receipt_path, ''), coalesce(receipt_name, ''), coalesce(receipt_mime, '')
		FROM expenses WHERE id::text = $1 AND company_id::text = $2`, r.PathValue("id"), companyFrom(r.Context())).Scan(&rel, &name, &mime)
	if err != nil {
		handleErr(w, err)
		return
	}
	abs, ok := receiptAbs(rel)
	if !ok {
		writeErr(w, 404, "No receipt attached.")
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		writeErr(w, 404, "Receipt file is missing.")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		handleErr(w, err)
		return
	}
	disp := "inline"
	if r.URL.Query().Get("download") == "1" {
		disp = "attachment"
	}
	safe := strings.Map(func(c rune) rune {
		if c < 32 || c == '"' || c == '\\' || c > 126 {
			return '_'
		}
		return c
	}, name)
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Disposition", disp+`; filename="`+safe+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

func (s *Server) deleteExpenseReceipt(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := userFrom(ctx)
	cid := u.CompanyID
	id := r.PathValue("id")
	var old string
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var num, oldName string
		if err := tx.QueryRow(ctx, `SELECT expense_number, coalesce(receipt_path, ''), coalesce(receipt_name, '') FROM expenses
			WHERE id::text = $1 AND company_id::text = $2 FOR UPDATE`, id, cid).Scan(&num, &old, &oldName); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE expenses SET receipt_path = NULL, receipt_name = NULL, receipt_mime = NULL, receipt_size = NULL,
			updated_by = $1, updated_at = now() WHERE id::text = $2`, u.Name, id); err != nil {
			return err
		}
		return audit(ctx, tx, u, "expense", id, "update", num+" receipt", oldName, "", cid)
	})
	if err != nil {
		handleErr(w, err)
		return
	}
	removeReceipt(old)
	s.getExpense(w, r)
}

// ---------------------------------------------------------------- categories

func (s *Server) listExpenseCategories(w http.ResponseWriter, r *http.Request) {
	cid := companyFrom(r.Context())
	rows, err := s.db.Query(r.Context(), `
		SELECT c.id, c.name, c.company_id IS NULL,
		       (SELECT count(*) FROM expenses e WHERE e.category_id = c.id AND e.company_id::text = $1)
		FROM expense_categories c WHERE c.company_id IS NULL OR c.company_id::text = $1
		ORDER BY lower(c.name)`, cid)
	if err != nil {
		handleErr(w, err)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, used int64
		var name string
		var builtin bool
		if err := rows.Scan(&id, &name, &builtin, &used); err != nil {
			handleErr(w, err)
			return
		}
		out = append(out, map[string]any{"id": id, "name": name, "builtin": builtin, "used": used})
	}
	writeJSON(w, 200, out)
}

func (s *Server) createExpenseCategory(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "Invalid request.")
		return
	}
	name := strings.Join(strings.Fields(in.Name), " ")
	if name == "" || len([]rune(name)) > 80 {
		handleErr(w, ValidationError{"name": "Name must be 1–80 characters."})
		return
	}
	ctx := r.Context()
	u := userFrom(ctx)
	cid := u.CompanyID
	var id int64
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var dup bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM expense_categories WHERE (company_id IS NULL OR company_id::text = $1)
			AND lower(btrim(name)) = lower($2))`, cid, name).Scan(&dup); err != nil {
			return err
		}
		if dup {
			return errStatus(409, "A category with this name already exists.")
		}
		if err := tx.QueryRow(ctx, `INSERT INTO expense_categories (company_id, name, created_by) VALUES ($1::uuid, $2, $3) RETURNING id`,
			cid, name, u.Name).Scan(&id); err != nil {
			return err
		}
		return audit(ctx, tx, u, "expense_category", id, "create", "name", "", name, cid)
	})
	if err != nil {
		handleErr(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{"id": id, "name": name, "builtin": false, "used": 0})
}

func (s *Server) deleteExpenseCategory(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := userFrom(ctx)
	cid := u.CompanyID
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 404, "Not found.")
		return
	}
	err = s.tx(ctx, func(tx pgx.Tx) error {
		var name string
		// Built-in categories (company_id NULL) never match, so they can't be deleted.
		if err := tx.QueryRow(ctx, `SELECT name FROM expense_categories WHERE id = $1 AND company_id::text = $2 FOR UPDATE`, id, cid).Scan(&name); err != nil {
			if err == pgx.ErrNoRows {
				return errStatus(404, "Only custom categories can be deleted.")
			}
			return err
		}
		var used int64
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM expenses WHERE category_id = $1`, id).Scan(&used); err != nil {
			return err
		}
		if used > 0 {
			return errStatus(409, fmt.Sprintf("This category is used by %d expense(s). Reassign them first.", used))
		}
		if _, err := tx.Exec(ctx, `DELETE FROM expense_categories WHERE id = $1`, id); err != nil {
			return err
		}
		return audit(ctx, tx, u, "expense_category", id, "delete", "name", name, "", cid)
	})
	if err != nil {
		handleErr(w, err)
		return
	}
	w.WriteHeader(204)
}

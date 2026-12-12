package api

import "testing"

func TestParseMoney(t *testing.T) {
	ok := map[any]string{"12.5": "12.50", "0.10": "0.10", " 7 ": "7.00", "9999999999.99": "9999999999.99"}
	for in, want := range ok {
		d, msg := parseMoney(in, true)
		if msg != "" || d.StringFixed(2) != want {
			t.Errorf("parseMoney(%q) = %s, %q; want %s", in, d.StringFixed(2), msg, want)
		}
	}
	for _, bad := range []any{"-1", "abc", "1.005", "10000000000", "1e3x", ""} {
		if _, msg := parseMoney(bad, true); msg == "" {
			t.Errorf("parseMoney(%q) accepted, want error", bad)
		}
	}
	if d, msg := parseMoney(nil, false); msg != "" || !d.IsZero() {
		t.Errorf("optional empty should be zero")
	}
	// decimal-safe: 0.1 + 0.2 must be exactly 0.30
	a, _ := parseMoney("0.1", true)
	b, _ := parseMoney("0.2", true)
	if a.Add(b).StringFixed(2) != "0.30" {
		t.Errorf("decimal sum wrong")
	}
}

func TestExpenseValidate(t *testing.T) {
	good := expenseInput{Date: "2026-12-01", CategoryID: "3", Description: "Rent", Vendor: "Landlord", PaymentMethod: "check", Amount: "1500", Tax: ""}
	if _, err := good.validate(); err != nil {
		t.Fatalf("valid input rejected: %v", err)
	}
	cases := map[string]func(*expenseInput){
		"date":          func(e *expenseInput) { e.Date = "12/01/2026" },
		"categoryId":    func(e *expenseInput) { e.CategoryID = nil },
		"description":   func(e *expenseInput) { e.Description = "  " },
		"vendor":        func(e *expenseInput) { e.Vendor = "" },
		"paymentMethod": func(e *expenseInput) { e.PaymentMethod = "bitcoin" },
		"amount":        func(e *expenseInput) { e.Amount = "0" },
		"tax":           func(e *expenseInput) { e.Tax = "-5" },
	}
	for field, mut := range cases {
		in := good
		mut(&in)
		_, err := in.validate()
		ve, ok := err.(ValidationError)
		if !ok || ve[field] == "" {
			t.Errorf("%s: expected validation error, got %v", field, err)
		}
	}
}

func TestLedgerPerms(t *testing.T) {
	for role, want := range map[string]bool{"shop_owner": true, "admin": true, "manager": true, "technician": false, "advisor": false, "apprentice": false} {
		u := User{Role: role}
		if u.Can("ledger.view") != want || u.Can("ledger.edit") != want {
			t.Errorf("role %s ledger access = %v, want %v", role, u.Can("ledger.view"), want)
		}
	}
}

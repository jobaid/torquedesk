package api

// Affiliate program.
//
//   www.fixoraerp.com/affiliates          marketing page + application form
//   POST /api/public/affiliates/apply     application (status 'pending')
//   GET  /api/public/r/{trackingID}       click: log, set cookie, redirect
//   GET  /r/{trackingID}                  same, if nginx forwards /r/ here
//   POST /api/public/affiliates/login     email a magic sign-in link
//   POST /api/public/affiliates/session   exchange the link token for a session
//   GET  /api/public/affiliates/me        partner dashboard data
//   /api/owner/affiliates...              SaaS owner: approve, suspend, pay
//
// Attribution is last-click: every click on an active affiliate's link
// overwrites the fixora_aff_id cookie (60 days, Domain=.fixoraerp.com so the
// signup on my.fixoraerp.com can read it). publicSignup binds the cookie's
// affiliate to the new company; the first paid Stripe invoice for that company
// creates ONE commission (affiliates.commission_cents), held 30 days for
// refunds, then approved by a daily sweep and paid by the owner by hand.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	affCookie        = "fixora_aff_id"
	affCookieMaxAge  = 60 * 24 * 60 * 60 // 60 days
	affSessionCookie = "fixora_aff_session"
	affHoldDays      = 30
)

// Short names for common destinations. Any other ?dest= must be a plain path
// on the marketing site (see affDest), so /r/ can never be an open redirect.
var affDestinations = map[string]string{
	"/":         "/",
	"/pricing":  "/pricing",
	"/features": "/features",
	"/demo":     "/contact?topic=demo",
	"/contact":  "/contact",
	"/signup":   "/signup",
}

var affBotUA = regexp.MustCompile(`(?i)bot|crawl|spider|slurp|facebookexternalhit|whatsapp|telegram|discord|preview|embedly|curl|wget|python-requests|go-http-client|headless|lighthouse`)

var publicEmailDomains = map[string]bool{
	"gmail.com": true, "googlemail.com": true, "outlook.com": true, "hotmail.com": true, "live.com": true,
	"msn.com": true, "yahoo.com": true, "ymail.com": true, "aol.com": true, "icloud.com": true, "me.com": true,
	"mac.com": true, "proton.me": true, "protonmail.com": true, "gmx.com": true, "zoho.com": true, "mail.com": true,
}

func siteURL() string {
	if v := strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_SITE_URL")), "/"); v != "" {
		return v
	}
	return "https://www.fixoraerp.com"
}

func (s *Server) affiliateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/public/affiliates/apply", affLimit(affApplyLim, time.Hour, 5, "Too many applications from your network. Please try again in an hour.", s.affiliateApply))
	mux.HandleFunc("GET /api/public/r/{trackingID}", s.affiliateRedirect)
	mux.HandleFunc("GET /r/{trackingID}", s.affiliateRedirect)
	mux.HandleFunc("POST /api/public/affiliates/login", affLimit(affLoginLim, 15*time.Minute, 5, "Too many sign-in requests. Please wait 15 minutes and try again.", s.affiliateLogin))
	mux.HandleFunc("POST /api/public/affiliates/session", s.affiliateSession) // 256-bit one-time token: nothing to brute-force
	mux.HandleFunc("GET /api/public/affiliates/me", s.affiliateMe)
	mux.HandleFunc("POST /api/public/affiliates/logout", s.affiliateLogout)

	mux.HandleFunc("GET /api/owner/affiliates", s.ownerAuth(s.ownerListAffiliates))
	mux.HandleFunc("PATCH /api/owner/affiliates/{id}", s.ownerAuth(s.ownerUpdateAffiliate))
	mux.HandleFunc("GET /api/owner/affiliate-conversions", s.ownerAuth(s.ownerListAffiliateConversions))
	mux.HandleFunc("PATCH /api/owner/affiliate-conversions/{id}", s.ownerAuth(s.ownerUpdateAffiliateConversion))
}

// ------------------------------------------------------------------ helpers

// Per-IP limits, separate from the contact form's so one can't block the other.
var (
	affApplyLim = &ipLimiter{m: map[string]*loginBucket{}} // 5 applications / hour
	affLoginLim = &ipLimiter{m: map[string]*loginBucket{}} // 5 sign-in emails / 15 min
	affClickLim = &ipLimiter{m: map[string]*loginBucket{}} // 30 tracked clicks / minute
)

// hit counts one request from ip and reports whether it is within max per window.
func (l *ipLimiter) hit(ip string, window time.Duration, max int) bool {
	if ip == "" {
		return true
	}
	now := time.Now()
	l.Lock()
	defer l.Unlock()
	if len(l.m) > 50000 { // drop expired buckets so the map can't grow without bound
		for k, b := range l.m {
			if now.After(b.resetAt) {
				delete(l.m, k)
			}
		}
	}
	b, ok := l.m[ip]
	if !ok || now.After(b.resetAt) {
		b = &loginBucket{resetAt: now.Add(window)}
		l.m[ip] = b
	}
	b.count++
	return b.count <= max
}

func affLimit(l *ipLimiter, window time.Duration, max int, msg string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !l.hit(clientIPForLimit(r), window, max) {
			writeErr(w, 429, msg)
			return
		}
		h(w, r)
	}
}

func newTrackingID() (string, error) {
	b := make([]byte, 5)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "fx_" + hex.EncodeToString(b), nil
}

func newSecretToken() (raw, hash string, err error) {
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", "", err
	}
	raw = hex.EncodeToString(b)
	return raw, sha256Hex(raw), nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// ipHash stores no raw IPs: SHA-256 of a server secret, today's date and the
// IP. The date makes the hash change daily, so visits can't be linked across days.
func (s *Server) ipHash(ip string) string {
	h := sha256.New()
	h.Write(s.secret)
	h.Write([]byte(time.Now().UTC().Format("2006-01-02")))
	h.Write([]byte(ip))
	return hex.EncodeToString(h.Sum(nil))
}

func emailDomain(e string) string {
	if i := strings.LastIndex(e, "@"); i >= 0 {
		return strings.ToLower(e[i+1:])
	}
	return ""
}

// cookieDomain shares the cookie across www. and my.fixoraerp.com in
// production and stays host-only anywhere else (localhost, staging IPs).
func cookieDomain(r *http.Request) string {
	host := strings.ToLower(r.Host)
	if i := strings.IndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	if host == "fixoraerp.com" || strings.HasSuffix(host, ".fixoraerp.com") {
		return ".fixoraerp.com"
	}
	return ""
}

// secureCookie: always on the real domain (HTTPS-only behind nginx), and on
// any other host when the request came in over HTTPS.
func secureCookie(r *http.Request) bool {
	return cookieDomain(r) != "" || r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func centsToDollars(c int) string { return fmt.Sprintf("%d.%02d", c/100, c%100) }

func affiliateLinks(trackingID string) map[string]string {
	base := siteURL() + "/r/" + trackingID
	return map[string]string{
		"home":    base,
		"pricing": base + "?dest=/pricing",
		"demo":    base + "?dest=/demo",
		"signup":  base + "?dest=/signup",
	}
}

// activeAffiliateFromCookie returns the tracking id in the visitor's cookie if
// it belongs to an active affiliate.
func (s *Server) activeAffiliateFromCookie(ctx context.Context, r *http.Request) (trackingID, email string) {
	c, err := r.Cookie(affCookie)
	if err != nil || c.Value == "" || len(c.Value) > 40 {
		return "", ""
	}
	_ = s.db.QueryRow(ctx, `SELECT tracking_id, email FROM affiliates WHERE tracking_id = $1 AND status = 'active'`, c.Value).Scan(&trackingID, &email)
	return trackingID, email
}

// affiliateForSignup returns the tracking id to bind to a new shop, or "" when
// there is none or it would be a self-referral (same email, or same company
// email domain unless it is a public mailbox provider).
func (s *Server) affiliateForSignup(ctx context.Context, r *http.Request, emails ...string) string {
	tid, affEmail := s.activeAffiliateFromCookie(ctx, r)
	if tid == "" {
		return ""
	}
	if isSelfReferral(affEmail, emails...) {
		log.Printf("affiliate %s: self-referral blocked", tid)
		return ""
	}
	return tid
}

func isSelfReferral(affEmail string, emails ...string) bool {
	affEmail = strings.ToLower(strings.TrimSpace(affEmail))
	affDomain := emailDomain(affEmail)
	for _, e := range emails {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" {
			continue
		}
		if e == affEmail {
			return true
		}
		if d := emailDomain(e); d != "" && d == affDomain && !publicEmailDomains[d] {
			return true
		}
	}
	return false
}

// platformSender is the address Fixora's platform emails come from, so we can
// tell people exactly which sender to allow. Falls back to the contact address.
func (s *Server) platformSender(ctx context.Context) string {
	var from string
	_ = s.db.QueryRow(ctx, `SELECT from_email FROM platform_mail_settings WHERE singleton = true`).Scan(&from)
	if from = strings.TrimSpace(from); from == "" {
		from = contactNotifyEmail()
	}
	return from
}

func safeSenderHTML(sender string) string {
	return `<div style="margin-top:18px;padding:12px 14px;background:#fff7ed;border:1px solid #fed7aa;border-radius:8px;font-size:13px;color:#7c2d12">
<b>Make sure our emails reach your inbox.</b> Add <b>` + html.EscapeString(sender) + `</b> to your contacts or safe senders list.
If this email landed in spam or junk, mark it &ldquo;Not spam&rdquo;. Your approval email and dashboard sign-in links come from this address.</div>`
}

func safeSenderText(sender string) string {
	return "Make sure our emails reach your inbox: add " + sender + " to your contacts or safe senders list. " +
		"If this email landed in spam or junk, mark it \"Not spam\". Your approval email and dashboard sign-in links come from this address."
}

// ------------------------------------------------------------------ public

type affiliateApplyIn struct {
	Name         string `json:"name"`
	Email        string `json:"email"`
	Company      string `json:"company"`
	Website      string `json:"website"`
	Promotion    string `json:"promotion"`
	PayoutMethod string `json:"payoutMethod"`
	PayoutEmail  string `json:"payoutEmail"`
}

func (s *Server) affiliateApply(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var in affiliateApplyIn
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "Invalid request body.")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	in.Company = strings.TrimSpace(in.Company)
	in.Website = strings.TrimSpace(in.Website)
	in.Promotion = strings.TrimSpace(in.Promotion)
	in.PayoutEmail = strings.ToLower(strings.TrimSpace(in.PayoutEmail))
	if in.PayoutMethod != "paypal" && in.PayoutMethod != "bank" {
		in.PayoutMethod = ""
	}
	if in.Name == "" || in.Email == "" || in.Promotion == "" {
		writeErr(w, 400, "Name, email, and how you plan to promote Fixora are required.")
		return
	}
	if _, err := mail.ParseAddress(in.Email); err != nil {
		writeErr(w, 400, "That doesn't look like a valid email address.")
		return
	}
	if in.PayoutEmail != "" {
		if _, err := mail.ParseAddress(in.PayoutEmail); err != nil {
			writeErr(w, 400, "The PayPal email doesn't look valid.")
			return
		}
	}
	if len(in.Name) > 200 || len(in.Company) > 200 || len(in.Website) > 300 || len(in.Promotion) > 2000 || len(in.PayoutEmail) > 200 {
		writeErr(w, 413, "One of the fields is too long.")
		return
	}
	if in.Website != "" {
		u, err := url.Parse(in.Website)
		if err != nil || (u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https") {
			writeErr(w, 400, "Enter your website as a normal web address, like https://example.com.")
			return
		}
	}

	var exists bool
	_ = s.db.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM affiliates WHERE email = $1)`, in.Email).Scan(&exists)
	if exists {
		writeErr(w, 409, "This email has already applied. If you're approved, sign in to the affiliate dashboard.")
		return
	}

	var id int64
	var tid string
	for attempt := 0; attempt < 5; attempt++ {
		t, err := newTrackingID()
		if err != nil {
			writeErr(w, 500, "Could not create your application. Please try again.")
			return
		}
		err = s.db.QueryRow(r.Context(), `
			INSERT INTO affiliates (name, email, company, website, promotion, tracking_id, payout_method, payout_email, source_ip)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
			ON CONFLICT (tracking_id) DO NOTHING
			RETURNING id`,
			in.Name, in.Email, in.Company, in.Website, in.Promotion, t, in.PayoutMethod, in.PayoutEmail, clientIPForLimit(r)).Scan(&id)
		if err == nil {
			tid = t
			break
		}
		if errors.Is(err, pgx.ErrNoRows) {
			continue // tracking id collision: try another
		}
		if strings.Contains(err.Error(), "affiliates_email_key") {
			writeErr(w, 409, "This email has already applied. If you're approved, sign in to the affiliate dashboard.")
			return
		}
		log.Printf("affiliate apply insert: %v", err)
		writeErr(w, 500, "Could not save your application. Please email info@fixoraerp.com.")
		return
	}
	if tid == "" {
		writeErr(w, 500, "Could not create your application. Please try again.")
		return
	}

	sender := s.platformSender(r.Context())
	go s.notifyAffiliateApplication(context.Background(), id, in, sender)
	writeJSON(w, 200, map[string]any{
		"ok":      true,
		"message": "Thanks for applying! We sent a confirmation to " + in.Email + ". We review every application and will email you within two business days.",
		"sender":  sender,
	})
}

func (s *Server) notifyAffiliateApplication(ctx context.Context, id int64, in affiliateApplyIn, sender string) {
	row := func(k, v string) string {
		if v == "" {
			v = "—"
		}
		return `<tr><td style="padding:4px 12px 4px 0;color:#64748b;vertical-align:top">` + k +
			`</td><td style="padding:4px 0">` + html.EscapeString(v) + `</td></tr>`
	}
	body := `<p>A new affiliate application came in from the website.</p>
<table style="margin:12px 0;border-collapse:collapse;font-size:13px">` +
		row("Name", in.Name) + row("Email", in.Email) + row("Company", in.Company) + row("Website", in.Website) +
		row("Payout", in.PayoutMethod+" "+in.PayoutEmail) + `</table>
<div style="white-space:pre-wrap;background:#f8fafc;border:1px solid #e2e8f0;border-radius:8px;padding:12px;font-size:13px">` +
		html.EscapeString(in.Promotion) + `</div>
<p style="margin-top:16px;color:#64748b;font-size:12px">Approve or reject it in SaaS Admin → Affiliates.</p>`
	idStr := strconv.FormatInt(id, 10)
	if _, err := s.enqueueEmail(ctx, emailEnqueue{
		Scope: "platform", To: contactNotifyEmail(),
		Subject: "[Affiliates] New application — " + in.Name,
		HTML:    demoEmailShell("New affiliate application", body),
		Text:    fmt.Sprintf("New affiliate application from %s <%s>\n\n%s", in.Name, in.Email, in.Promotion),
		Kind:    "affiliate_application_notify", RelatedType: "affiliate", RelatedID: idStr,
		DedupeKey: "affiliate_application_notify:" + idStr,
	}); err != nil {
		log.Printf("affiliate notify email: %v", err)
	}
	if _, err := s.enqueueEmail(ctx, emailEnqueue{
		Scope: "platform", To: in.Email,
		Subject: "We received your Fixora affiliate application",
		HTML: demoEmailShell("Affiliate application received", `<p>Hi `+html.EscapeString(in.Name)+`,</p>
<p>Thanks for applying to the Fixora affiliate program. We review every application and will email you within two business days.</p>
<p>Once you're approved you'll get your personal referral links and access to your affiliate dashboard.</p>`+safeSenderHTML(sender)),
		Text: "Thanks for applying to the Fixora affiliate program. We'll email you within two business days.\n\n" + safeSenderText(sender),
		Kind: "affiliate_application_received", RelatedType: "affiliate", RelatedID: idStr,
		DedupeKey: "affiliate_application_received:" + idStr,
	}); err != nil {
		log.Printf("affiliate applicant email: %v", err)
	}
}

func (s *Server) affiliateRedirect(w http.ResponseWriter, r *http.Request) {
	tid := r.PathValue("trackingID")
	destKey, dest := affDest(r.URL.Query().Get("dest"))
	target := siteURL() + dest
	if destKey == "/signup" {
		target = signupLinkURL()
	}

	// Click-flooding: past 30 clicks a minute from one IP the visitor is still
	// redirected, but nothing is looked up, logged, or credited.
	var active bool
	if len(tid) <= 40 && affClickLim.hit(clientIPForLimit(r), time.Minute, 30) {
		_ = s.db.QueryRow(r.Context(), `SELECT status = 'active' FROM affiliates WHERE tracking_id = $1`, tid).Scan(&active)
	}
	if active {
		http.SetCookie(w, &http.Cookie{
			Name: affCookie, Value: tid, Domain: cookieDomain(r), Path: "/",
			MaxAge: affCookieMaxAge, HttpOnly: true, Secure: secureCookie(r), SameSite: http.SameSiteLaxMode,
		})
		if ua := r.UserAgent(); ua != "" && !affBotUA.MatchString(ua) {
			ctx, cancel := context.WithTimeout(r.Context(), 300*time.Millisecond)
			// One click per visitor per link per 30 minutes keeps refreshes and
			// click-flooding out of the numbers.
			_, err := s.db.Exec(ctx, `
				INSERT INTO affiliate_clicks (tracking_id, target_path, ip_hash, referrer, user_agent)
				SELECT $1, $2, $3, $4, $5
				WHERE NOT EXISTS (SELECT 1 FROM affiliate_clicks
					WHERE tracking_id = $1 AND ip_hash = $3 AND created_at > now() - interval '30 minutes')`,
				tid, destKey, s.ipHash(clientIPForLimit(r)), truncate(r.Referer(), 500), truncate(ua, 500))
			cancel()
			if err != nil {
				log.Printf("affiliate click log: %v", err)
			}
		}
		u, _ := url.Parse(target)
		q := u.Query()
		q.Set("utm_source", "affiliate")
		q.Set("utm_medium", "partner")
		q.Set("utm_campaign", tid)
		u.RawQuery = q.Encode()
		target = u.String()
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, target, http.StatusFound)
}

// affDest turns ?dest= into a path on the marketing site. Accepts the short
// names above or any same-site path ("/blog/x", or a full www.fixoraerp.com
// URL pasted by a partner). Anything else, including other hosts, goes home.
func affDest(raw string) (key, path string) {
	if p, ok := affDestinations[raw]; ok {
		return raw, p
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || len(raw) > 500 {
		return "/", "/"
	}
	if u.Host != "" {
		h := strings.ToLower(u.Hostname())
		if h != "fixoraerp.com" && h != "www.fixoraerp.com" {
			return "/", "/"
		}
	} else if u.Scheme != "" || u.Opaque != "" {
		return "/", "/"
	}
	if !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") || strings.ContainsAny(u.Path, "\\\r\n") {
		return "/", "/"
	}
	if p, ok := affDestinations[u.Path]; ok && u.RawQuery == "" {
		return u.Path, p
	}
	path = u.EscapedPath()
	if u.RawQuery != "" {
		path += "?" + u.RawQuery
	}
	return u.Path, path
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// ------------------------------------------------------------------ partner portal

func (s *Server) affiliateLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "Invalid request body.")
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	// Same answer whether or not the email is an affiliate, so the form can't
	// be used to find out who is one.
	msg := "If that email belongs to an approved affiliate, a sign-in link is on its way. It works for 30 minutes. " +
		"Don't see it in a few minutes? Check your spam or junk folder, and add " + s.platformSender(r.Context()) + " to your contacts."
	var id int64
	var name string
	err := s.db.QueryRow(r.Context(), `SELECT id, name FROM affiliates WHERE email = $1 AND status = 'active'`, email).Scan(&id, &name)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": true, "message": msg})
		return
	}
	raw, hash, err := newSecretToken()
	if err != nil {
		writeErr(w, 500, "Could not create a sign-in link. Please try again.")
		return
	}
	if _, err := s.db.Exec(r.Context(), `INSERT INTO affiliate_tokens (token_hash, affiliate_id, kind, expires_at)
		VALUES ($1, $2, 'login', now() + interval '30 minutes')`, hash, id); err != nil {
		writeErr(w, 500, "Could not create a sign-in link. Please try again.")
		return
	}
	// The token travels in the URL fragment, which browsers never send to a
	// server or put in Referer headers.
	link := siteURL() + "/affiliates/dashboard#token=" + raw
	if _, err := s.enqueueEmail(r.Context(), emailEnqueue{
		Scope: "platform", To: email,
		Subject: "Your Fixora affiliate sign-in link",
		HTML: demoEmailShell("Affiliate dashboard sign-in", `<p>Hi `+html.EscapeString(name)+`,</p>
<p><a href="`+link+`" style="display:inline-block;background:#f97316;color:#fff;padding:10px 18px;border-radius:8px;text-decoration:none;font-weight:600">Open my affiliate dashboard</a></p>
<p style="color:#64748b;font-size:12px">This link works once and expires in 30 minutes. If you didn't ask for it, ignore this email.</p>`),
		Text: "Open your Fixora affiliate dashboard (link expires in 30 minutes): " + link,
		Kind: "affiliate_login_link", RelatedType: "affiliate", RelatedID: strconv.FormatInt(id, 10),
	}); err != nil {
		log.Printf("affiliate login email: %v", err)
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": msg})
}

func (s *Server) affiliateSession(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if err := readJSON(r, &in); err != nil || len(in.Token) != 64 {
		writeErr(w, 400, "This sign-in link is not valid. Request a new one.")
		return
	}
	var affID int64
	err := s.db.QueryRow(r.Context(), `
		UPDATE affiliate_tokens SET used_at = now()
		WHERE token_hash = $1 AND kind = 'login' AND used_at IS NULL AND expires_at > now()
		RETURNING affiliate_id`, sha256Hex(in.Token)).Scan(&affID)
	if err != nil {
		writeErr(w, 401, "This sign-in link has expired or was already used. Request a new one.")
		return
	}
	raw, hash, err := newSecretToken()
	if err != nil {
		writeErr(w, 500, "Could not sign you in. Please try again.")
		return
	}
	if _, err := s.db.Exec(r.Context(), `INSERT INTO affiliate_tokens (token_hash, affiliate_id, kind, expires_at)
		VALUES ($1, $2, 'session', now() + interval '30 days')`, hash, affID); err != nil {
		writeErr(w, 500, "Could not sign you in. Please try again.")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: affSessionCookie, Value: raw, Path: "/api/public/affiliates",
		MaxAge: 30 * 24 * 60 * 60, HttpOnly: true, Secure: secureCookie(r), SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) affiliateFromSession(r *http.Request) (int64, bool) {
	c, err := r.Cookie(affSessionCookie)
	if err != nil || len(c.Value) != 64 {
		return 0, false
	}
	var id int64
	err = s.db.QueryRow(r.Context(), `
		SELECT t.affiliate_id FROM affiliate_tokens t JOIN affiliates a ON a.id = t.affiliate_id
		WHERE t.token_hash = $1 AND t.kind = 'session' AND t.expires_at > now() AND a.status = 'active'`,
		sha256Hex(c.Value)).Scan(&id)
	return id, err == nil
}

func (s *Server) affiliateLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(affSessionCookie); err == nil {
		_, _ = s.db.Exec(r.Context(), `DELETE FROM affiliate_tokens WHERE token_hash = $1`, sha256Hex(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: affSessionCookie, Value: "", Path: "/api/public/affiliates", MaxAge: -1, HttpOnly: true, Secure: secureCookie(r), SameSite: http.SameSiteStrictMode})
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) affiliateMe(w http.ResponseWriter, r *http.Request) {
	id, ok := s.affiliateFromSession(r)
	if !ok {
		writeErr(w, 401, "Please sign in.")
		return
	}
	ctx := r.Context()
	var name, email, tid string
	var commission int
	if err := s.db.QueryRow(ctx, `SELECT name, email, tracking_id, commission_cents FROM affiliates WHERE id = $1`, id).
		Scan(&name, &email, &tid, &commission); err != nil {
		writeErr(w, 500, "Could not load your dashboard.")
		return
	}
	var clicks30, clicksAll, demos, signups, paying int
	var pending, approved, paid int
	_ = s.db.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM affiliate_clicks WHERE tracking_id = $1 AND created_at > now() - interval '30 days'),
		(SELECT count(*) FROM affiliate_clicks WHERE tracking_id = $1),
		(SELECT count(*) FROM demo_requests WHERE affiliate_tracking_id = $1),
		(SELECT count(*) FROM companies WHERE referred_by_tracking_id = $1),
		(SELECT count(*) FROM affiliate_conversions WHERE tracking_id = $1 AND status <> 'voided'),
		(SELECT coalesce(sum(commission_cents),0) FROM affiliate_conversions WHERE tracking_id = $1 AND status = 'pending'),
		(SELECT coalesce(sum(commission_cents),0) FROM affiliate_conversions WHERE tracking_id = $1 AND status = 'approved'),
		(SELECT coalesce(sum(commission_cents),0) FROM affiliate_conversions WHERE tracking_id = $1 AND status = 'paid')`, tid).
		Scan(&clicks30, &clicksAll, &demos, &signups, &paying, &pending, &approved, &paid)

	rows, err := s.db.Query(ctx, `SELECT created_at, commission_cents, status, mature_at, paid_at
		FROM affiliate_conversions WHERE tracking_id = $1 ORDER BY created_at DESC LIMIT 200`, tid)
	conv := []map[string]any{}
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var created, mature time.Time
			var paidAt *time.Time
			var c int
			var st string
			if rows.Scan(&created, &c, &st, &mature, &paidAt) == nil {
				conv = append(conv, map[string]any{"createdAt": created, "commission": centsToDollars(c), "status": st, "matureAt": mature, "paidAt": paidAt})
			}
		}
	}
	writeJSON(w, 200, map[string]any{
		"name": name, "email": email, "trackingId": tid, "commissionPerShop": centsToDollars(commission),
		"links": affiliateLinks(tid),
		"stats": map[string]any{
			"clicks30d": clicks30, "clicksAll": clicksAll, "demoRequests": demos, "signups": signups, "payingShops": paying,
			"pending": centsToDollars(pending), "approved": centsToDollars(approved), "paid": centsToDollars(paid),
		},
		"commissions": conv,
	})
}

// ------------------------------------------------------------------ Stripe

// affiliateInvoicePaid records the one-time commission when a referred shop's
// subscription invoice is paid for the first time (amount > 0, so the $0
// trial invoice doesn't count).
func (s *Server) affiliateInvoicePaid(ctx context.Context, raw []byte) error {
	var env struct {
		Data struct {
			Object struct {
				ID           string `json:"id"`
				Customer     any    `json:"customer"`
				AmountPaid   int    `json:"amount_paid"`
				Currency     string `json:"currency"`
				Subscription any    `json:"subscription"` // API versions before 2025-03-31
				Parent       struct {
					SubscriptionDetails struct {
						Subscription any `json:"subscription"`
					} `json:"subscription_details"`
				} `json:"parent"`
			} `json:"object"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return err
	}
	inv := env.Data.Object
	if inv.ID == "" || inv.AmountPaid <= 0 {
		return nil
	}
	subID := stripeID(inv.Subscription)
	if subID == "" {
		subID = stripeID(inv.Parent.SubscriptionDetails.Subscription)
	}
	if subID == "" {
		return nil // not a subscription invoice
	}
	// Only the shop's main plan subscription counts, not add-on subscriptions.
	var companyID, tid string
	err := s.db.QueryRow(ctx, `
		SELECT c.id::text, coalesce(c.referred_by_tracking_id, '')
		FROM subscriptions sub JOIN companies c ON c.id = sub.company_id
		WHERE sub.stripe_subscription_id = $1 LIMIT 1`, subID).Scan(&companyID, &tid)
	if errors.Is(err, pgx.ErrNoRows) || tid == "" {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO affiliate_conversions (tracking_id, company_id, invoice_id, stripe_customer, amount_cents, commission_cents, currency, mature_at)
		SELECT a.tracking_id, $2::uuid, $3, $4, $5, a.commission_cents, $6, now() + ($7 * interval '1 day')
		FROM affiliates a WHERE a.tracking_id = $1 AND a.status = 'active'
		ON CONFLICT DO NOTHING`,
		tid, companyID, inv.ID, stripeID(inv.Customer), inv.AmountPaid, strings.ToLower(defaultStr(inv.Currency, "usd")), affHoldDays)
	return err
}

// affiliateChargeRefunded voids a not-yet-paid commission when the referred
// shop's payment is refunded in full.
// ponytail: matched by Stripe customer + amount, because newer Stripe API
// versions dropped charge.invoice. Fine while there is one commission per shop.
func (s *Server) affiliateChargeRefunded(ctx context.Context, raw []byte) error {
	var env struct {
		Data struct {
			Object struct {
				Customer       any `json:"customer"`
				AmountRefunded int `json:"amount_refunded"`
			} `json:"object"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return err
	}
	cust := stripeID(env.Data.Object.Customer)
	if cust == "" {
		return nil
	}
	_, err := s.db.Exec(ctx, `
		UPDATE affiliate_conversions SET status = 'voided', note = 'Payment refunded', updated_at = now()
		WHERE stripe_customer = $1 AND status IN ('pending','approved') AND amount_cents <= $2`,
		cust, env.Data.Object.AmountRefunded)
	return err
}

func stripeID(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case map[string]any:
		if id, ok := t["id"].(string); ok {
			return id
		}
	}
	return ""
}

// startAffiliateMaturer approves commissions whose 30-day refund hold has
// passed. Runs at startup and then every 6 hours; the UPDATE is idempotent.
func (s *Server) startAffiliateMaturer() {
	go func() {
		for {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			if _, err := s.db.Exec(ctx, `UPDATE affiliate_conversions SET status = 'approved', updated_at = now()
				WHERE status = 'pending' AND mature_at <= now()`); err != nil {
				log.Printf("affiliate maturer: %v", err)
			}
			_, _ = s.db.Exec(ctx, `DELETE FROM affiliate_tokens WHERE expires_at < now() - interval '1 day'`)
			cancel()
			time.Sleep(6 * time.Hour)
		}
	}()
}

// ------------------------------------------------------------------ owner

func (s *Server) ownerListAffiliates(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(r.Context(), `
		SELECT a.id, a.name, a.email, a.company, a.website, a.promotion, a.tracking_id, a.commission_cents,
		       a.payout_method, a.payout_email, a.status, a.created_at, a.approved_at,
		       (SELECT count(*) FROM affiliate_clicks k WHERE k.tracking_id = a.tracking_id),
		       (SELECT count(*) FROM demo_requests d WHERE d.affiliate_tracking_id = a.tracking_id),
		       (SELECT count(*) FROM companies c WHERE c.referred_by_tracking_id = a.tracking_id),
		       (SELECT count(*) FROM affiliate_conversions v WHERE v.tracking_id = a.tracking_id AND v.status <> 'voided'),
		       (SELECT coalesce(sum(commission_cents),0) FROM affiliate_conversions v WHERE v.tracking_id = a.tracking_id AND v.status IN ('pending','approved')),
		       (SELECT coalesce(sum(commission_cents),0) FROM affiliate_conversions v WHERE v.tracking_id = a.tracking_id AND v.status = 'paid'),
		       (SELECT coalesce(json_agg(json_build_object(
		                 'id', c.id, 'name', c.name, 'status', c.status, 'signedUpAt', c.created_at,
		                 'commission', (SELECT v.status FROM affiliate_conversions v WHERE v.company_id = c.id))
		               ORDER BY c.created_at DESC), '[]')
		          FROM companies c WHERE c.referred_by_tracking_id = a.tracking_id),
		       (SELECT coalesce(json_agg(json_build_object(
		                 'name', d.name, 'email', d.email, 'shop', d.shop, 'topic', d.topic, 'createdAt', d.created_at)
		               ORDER BY d.created_at DESC), '[]')
		          FROM demo_requests d WHERE d.affiliate_tracking_id = a.tracking_id)
		FROM affiliates a
		ORDER BY (a.status = 'pending') DESC, a.created_at DESC
		LIMIT 1000`)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id int64
		var name, email, company, website, promo, tid, pm, pe, st string
		var commission, clicks, demos, signups, paying, owed, paid int
		var created time.Time
		var approved *time.Time
		var shops, demoList []byte
		if err := rows.Scan(&id, &name, &email, &company, &website, &promo, &tid, &commission, &pm, &pe, &st, &created, &approved,
			&clicks, &demos, &signups, &paying, &owed, &paid, &shops, &demoList); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		out = append(out, map[string]any{
			"id": id, "name": name, "email": email, "company": company, "website": website, "promotion": promo,
			"trackingId": tid, "commission": centsToDollars(commission), "payoutMethod": pm, "payoutEmail": pe,
			"status": st, "createdAt": created, "approvedAt": approved,
			"clicks": clicks, "demoRequests": demos, "signups": signups, "payingShops": paying,
			"owed": centsToDollars(owed), "paid": centsToDollars(paid), "links": affiliateLinks(tid),
			"shops": json.RawMessage(shops), "demos": json.RawMessage(demoList),
		})
	}
	writeJSON(w, 200, out)
}

func (s *Server) ownerUpdateAffiliate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "Bad id.")
		return
	}
	var in struct {
		Status     *string  `json:"status"`
		Commission *float64 `json:"commission"` // dollars, from the admin form
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "Invalid request body.")
		return
	}
	var prevStatus, name, email, tid string
	if err := s.db.QueryRow(r.Context(), `SELECT status, name, email, tracking_id FROM affiliates WHERE id = $1`, id).
		Scan(&prevStatus, &name, &email, &tid); err != nil {
		writeErr(w, 404, "Affiliate not found.")
		return
	}
	if in.Commission != nil {
		if *in.Commission < 0 || *in.Commission > 100000 {
			writeErr(w, 400, "Commission must be between $0 and $100,000.")
			return
		}
		cents := int(*in.Commission*100 + 0.5) // admin input → whole cents once; all math after this is integer
		if _, err := s.db.Exec(r.Context(), `UPDATE affiliates SET commission_cents = $1, updated_at = now() WHERE id = $2`, cents, id); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if in.Status != nil {
		st := *in.Status
		if st != "active" && st != "suspended" && st != "rejected" && st != "pending" {
			writeErr(w, 400, "Unknown status.")
			return
		}
		if _, err := s.db.Exec(r.Context(), `UPDATE affiliates SET status = $1,
			approved_at = CASE WHEN $1 = 'active' AND approved_at IS NULL THEN now() ELSE approved_at END,
			updated_at = now() WHERE id = $2`, st, id); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if st != "active" {
			_, _ = s.db.Exec(r.Context(), `DELETE FROM affiliate_tokens WHERE affiliate_id = $1`, id)
		}
		if st == "active" && prevStatus == "pending" {
			s.sendAffiliateApproved(r.Context(), id, name, email, tid)
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) sendAffiliateApproved(ctx context.Context, id int64, name, email, tid string) {
	links := affiliateLinks(tid)
	li := func(label, u string) string {
		return `<li style="margin:6px 0">` + label + `:<br><code style="font-size:12px">` + html.EscapeString(u) + `</code></li>`
	}
	body := `<p>Hi ` + html.EscapeString(name) + `,</p>
<p>Welcome to the Fixora affiliate program! Your application is approved. Share these links; anyone who signs up within 60 days of clicking one is credited to you.</p>
<ul style="padding-left:18px">` + li("Homepage", links["home"]) + li("Pricing", links["pricing"]) + li("Book a demo", links["demo"]) + li("Sign up", links["signup"]) + `</ul>
<p>Track your clicks, referred shops and commissions in your dashboard: <a href="` + siteURL() + `/affiliates/dashboard">` + siteURL() + `/affiliates/dashboard</a> (sign in with this email address).</p>` + safeSenderHTML(s.platformSender(ctx))
	idStr := strconv.FormatInt(id, 10)
	if _, err := s.enqueueEmail(ctx, emailEnqueue{
		Scope: "platform", To: email,
		Subject: "You're approved: your Fixora affiliate links",
		HTML:    demoEmailShell("Affiliate application approved", body),
		Text:    "You're approved for the Fixora affiliate program. Your link: " + links["home"] + "\nDashboard: " + siteURL() + "/affiliates/dashboard",
		Kind:    "affiliate_approved", RelatedType: "affiliate", RelatedID: idStr,
		DedupeKey: "affiliate_approved:" + idStr,
	}); err != nil {
		log.Printf("affiliate approved email: %v", err)
	}
}

func (s *Server) ownerListAffiliateConversions(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	rows, err := s.db.Query(r.Context(), `
		SELECT v.id, v.created_at, v.status, v.amount_cents, v.commission_cents, v.currency, v.mature_at, v.paid_at, v.note,
		       a.name, a.email, a.payout_method, a.payout_email, coalesce(c.name, '')
		FROM affiliate_conversions v
		JOIN affiliates a ON a.tracking_id = v.tracking_id
		LEFT JOIN companies c ON c.id = v.company_id
		WHERE ($1 = '' OR v.status = $1)
		ORDER BY v.created_at DESC LIMIT 1000`, status)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id int64
		var created, mature time.Time
		var paidAt *time.Time
		var st, cur, note, an, ae, pm, pe, shop string
		var amt, com int
		if err := rows.Scan(&id, &created, &st, &amt, &com, &cur, &mature, &paidAt, &note, &an, &ae, &pm, &pe, &shop); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		out = append(out, map[string]any{
			"id": id, "createdAt": created, "status": st, "amount": centsToDollars(amt), "commission": centsToDollars(com),
			"currency": strings.ToUpper(cur), "matureAt": mature, "paidAt": paidAt, "note": note,
			"affiliate": an, "affiliateEmail": ae, "payoutMethod": pm, "payoutEmail": pe, "shop": shop,
		})
	}
	writeJSON(w, 200, out)
}

func (s *Server) ownerUpdateAffiliateConversion(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "Bad id.")
		return
	}
	var in struct {
		Status string `json:"status"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "Invalid request body.")
		return
	}
	var q string
	switch in.Status {
	case "paid": // only after the refund hold has passed
		q = `UPDATE affiliate_conversions SET status = 'paid', paid_at = now(), updated_at = now() WHERE id = $1 AND status = 'approved'`
	case "voided":
		q = `UPDATE affiliate_conversions SET status = 'voided', note = 'Voided by admin', updated_at = now() WHERE id = $1 AND status IN ('pending','approved')`
	case "approved": // undo an accidental "paid"
		q = `UPDATE affiliate_conversions SET status = 'approved', paid_at = NULL, updated_at = now() WHERE id = $1 AND status = 'paid'`
	default:
		writeErr(w, 400, "Status must be paid, voided, or approved.")
		return
	}
	tag, err := s.db.Exec(r.Context(), q, id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if tag.RowsAffected() == 0 {
		writeErr(w, 409, "That commission can't be changed to "+in.Status+" from its current status.")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

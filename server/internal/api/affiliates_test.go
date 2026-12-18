package api

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAffiliateHelpers(t *testing.T) {
	// Self-referral: same email, same company domain; public mailboxes don't count.
	cases := []struct {
		aff    string
		emails []string
		want   bool
	}{
		{"pat@shopco.com", []string{"PAT@shopco.com"}, true},
		{"pat@shopco.com", []string{"owner@shopco.com"}, true},
		{"pat@gmail.com", []string{"someone@gmail.com"}, false},
		{"pat@gmail.com", []string{"pat@gmail.com"}, true},
		{"pat@shopco.com", []string{"", "owner@other.com"}, false},
	}
	for _, c := range cases {
		if got := isSelfReferral(c.aff, c.emails...); got != c.want {
			t.Errorf("isSelfReferral(%q, %v) = %v, want %v", c.aff, c.emails, got, c.want)
		}
	}

	id, err := newTrackingID()
	if err != nil || !strings.HasPrefix(id, "fx_") || len(id) != 13 {
		t.Fatalf("tracking id %q err %v", id, err)
	}

	r := httptest.NewRequest("GET", "https://www.fixoraerp.com/r/fx_1", nil)
	if d := cookieDomain(r); d != ".fixoraerp.com" {
		t.Errorf("cookie domain = %q", d)
	}
	r = httptest.NewRequest("GET", "http://localhost:8090/r/fx_1", nil)
	if d := cookieDomain(r); d != "" {
		t.Errorf("localhost cookie domain = %q", d)
	}
	r = httptest.NewRequest("GET", "https://evilfixoraerp.com/r/fx_1", nil)
	if d := cookieDomain(r); d != "" {
		t.Errorf("lookalike domain got cookie domain %q", d)
	}

	// Destinations: short names, same-site paths, pasted site URLs. Never another host.
	dests := map[string]string{
		"":                                    "/",
		"/demo":                               "/contact?topic=demo",
		"/pricing":                            "/pricing",
		"/blog/x-y?ref=1":                     "/blog/x-y?ref=1",
		"https://www.fixoraerp.com/features":  "/features",
		"https://fixoraerp.com/blog/a":        "/blog/a",
		"https://evil.com/x":                  "/",
		"//evil.com":                          "/",
		"/\\evil.com":                         "/",
		"evil.com":                            "/",
		"javascript:alert(1)":                 "/",
		"https://www.fixoraerp.com.evil.com/": "/",
	}
	for in, want := range dests {
		if _, got := affDest(in); got != want {
			t.Errorf("affDest(%q) = %q, want %q", in, got, want)
		}
	}

	l := &ipLimiter{m: map[string]*loginBucket{}}
	for i := 1; i <= 6; i++ {
		if ok := l.hit("1.2.3.4", time.Hour, 5); ok != (i <= 5) {
			t.Errorf("limiter hit %d = %v", i, ok)
		}
	}
	if !l.hit("5.6.7.8", time.Hour, 5) {
		t.Error("limiter shared across IPs")
	}

	if centsToDollars(10000) != "100.00" || centsToDollars(5) != "0.05" {
		t.Error("centsToDollars")
	}
	if stripeID(map[string]any{"id": "sub_1"}) != "sub_1" || stripeID("cus_1") != "cus_1" || stripeID(nil) != "" {
		t.Error("stripeID")
	}
}

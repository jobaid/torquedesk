package api

import (
	"net/http/httptest"
	"testing"
)

func TestClientIPIgnoresForgedForwardedFor(t *testing.T) {
	cases := []struct {
		name, realIP, xff, remote, want string
	}{
		{"nginx real ip wins over forged xff", "203.0.113.9", "1.2.3.4, 203.0.113.9", "172.18.0.1:5000", "203.0.113.9"},
		{"no real ip: last xff entry (added by proxy)", "", "1.2.3.4, 203.0.113.9", "172.18.0.1:5000", "203.0.113.9"},
		{"direct connection", "", "", "198.51.100.7:4242", "198.51.100.7"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("POST", "/api/auth/login", nil)
		r.RemoteAddr = c.remote
		if c.realIP != "" {
			r.Header.Set("X-Real-IP", c.realIP)
		}
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := clientIPForLimit(r); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
		if got := clientIP(r); got != c.want {
			t.Errorf("%s (clientIP): got %q, want %q", c.name, got, c.want)
		}
	}
}

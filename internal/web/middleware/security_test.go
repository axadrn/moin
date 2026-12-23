package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSecurityRejectsBadHostAndUnauthenticated(t *testing.T) {
	sec := NewSecurity("127.0.0.1:4321", "boot-123", "sess-456", "csrf-789")
	h := sec.Protect(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "http://evil.example:4321/?token=boot-123", nil)
	req.Host = "evil.example:4321"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("bad host got %d, want 403", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321/", nil)
	req.Host = "127.0.0.1:4321"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing cookie got %d, want 403", rec.Code)
	}
}

func TestSecurityBootTokenOneTimeAndHeaders(t *testing.T) {
	sec := NewSecurity("127.0.0.1:4321", "boot-123", "sess-456", "csrf-789")
	h := sec.Protect(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321/?token=boot-123", nil)
	req.Host = "127.0.0.1:4321"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("first boot token got %d, want 303", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "/" {
		t.Fatalf("redirect location = %q, want /", got)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != CookieName || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("unexpected cookies: %+v", cookies)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self' 'nonce-") {
		t.Fatalf("missing CSP nonce: %q", csp)
	}
	for name, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "no-referrer",
		"Cache-Control":          "no-store",
	} {
		if got := rec.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}

	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321/?token=boot-123", nil)
	req.Host = "127.0.0.1:4321"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("replayed boot token got %d, want 403", rec.Code)
	}
}

func TestSecurityPOSTCSRFAndOrigin(t *testing.T) {
	sec := NewSecurity("127.0.0.1:4321", "boot-123", "sess-456", "csrf-789")
	h := sec.Protect(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	cookie := &http.Cookie{Name: CookieName, Value: "sess-456"}

	cases := []struct {
		name   string
		origin string
		fetch  string
		csrf   string
		want   int
	}{
		{"missing csrf", "http://127.0.0.1:4321", "same-origin", "", http.StatusForbidden},
		{"wrong csrf", "http://127.0.0.1:4321", "same-origin", "wrong", http.StatusForbidden},
		{"bad origin", "http://evil.example", "same-origin", "csrf-789", http.StatusForbidden},
		{"cross site fetch", "http://127.0.0.1:4321", "cross-site", "csrf-789", http.StatusForbidden},
		{"valid post", "http://127.0.0.1:4321", "same-origin", "csrf-789", http.StatusOK},
		{"valid without origin", "", "", "csrf-789", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4321/api/run", nil)
			req.Host = "127.0.0.1:4321"
			req.AddCookie(cookie)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.fetch != "" {
				req.Header.Set("Sec-Fetch-Site", tc.fetch)
			}
			if tc.csrf != "" {
				req.Header.Set(CSRFHeader, tc.csrf)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("got %d, want %d", rec.Code, tc.want)
			}
		})
	}
}

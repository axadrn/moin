package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/a-h/templ"
)

func TestSecurityBlocksDNSRebindingHosts(t *testing.T) {
	sec := NewSecurity("127.0.0.1:4321", "boot-token-1", "session-token-1", "csrf-token-1")
	reached := false
	handler := sec.Protect(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	}))

	badHosts := []struct {
		name string
		host string
	}{
		{"evil root domain", "evil.com"},
		{"evil domain with port", "evil.com:4321"},
		{"evil domain", "evil.example.com"},
		{"ip prefix subdomain", "127.0.0.1.evil.com"},
		{"localhost wrong port", "localhost:9999"},
		{"localhost same port", "localhost:4321"},
		{"loopback wrong port", "127.0.0.1:9999"},
		{"loopback missing port", "127.0.0.1"},
		{"ipv6 loopback", "[::1]:4321"},
		{"missing host", ""},
	}

	cookie := &http.Cookie{Name: CookieName, Value: "session-token-1"}

	for _, tc := range badHosts {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321/", nil)
			req.Host = tc.host
			req.AddCookie(cookie)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("host %q with cookie got %d, want 403", tc.host, rec.Code)
			}

			bootReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321/?token=boot-token-1", nil)
			bootReq.Host = tc.host
			bootRec := httptest.NewRecorder()
			handler.ServeHTTP(bootRec, bootReq)
			if bootRec.Code != http.StatusForbidden {
				t.Fatalf("host %q with boot token got %d, want 403", tc.host, bootRec.Code)
			}
		})
	}

	if reached {
		t.Fatal("protected handler was invoked for a rejected Host header")
	}
}

func TestSecurityBlocksBootTokenReplay(t *testing.T) {
	sec := NewSecurity("127.0.0.1:4321", "boot-token-once", "session-token-2", "csrf-token-2")
	reached := false
	handler := sec.Protect(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	}))

	wrongReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321/?token=wrong-token", nil)
	wrongReq.Host = "127.0.0.1:4321"
	wrongRec := httptest.NewRecorder()
	handler.ServeHTTP(wrongRec, wrongReq)
	if wrongRec.Code != http.StatusForbidden {
		t.Fatalf("wrong boot token got %d, want 403", wrongRec.Code)
	}
	if len(wrongRec.Result().Cookies()) != 0 {
		t.Fatalf("wrong boot token set unexpected cookies: %+v", wrongRec.Result().Cookies())
	}

	firstReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321/?token=boot-token-once", nil)
	firstReq.Host = "127.0.0.1:4321"
	firstRec := httptest.NewRecorder()
	handler.ServeHTTP(firstRec, firstReq)
	if firstRec.Code != http.StatusSeeOther {
		t.Fatalf("first boot token got %d, want 303", firstRec.Code)
	}
	if got := firstRec.Header().Get("Location"); got != "/" {
		t.Fatalf("redirect Location = %q, want /", got)
	}
	cookies := firstRec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("got %d cookies, want 1", len(cookies))
	}
	gotCookie := cookies[0]
	if gotCookie.Name != CookieName || gotCookie.Value != "session-token-2" || gotCookie.Path != "/" {
		t.Fatalf("unexpected cookie attributes: %+v", gotCookie)
	}
	if !gotCookie.HttpOnly || gotCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie missing HttpOnly or SameSite=Strict: HttpOnly=%v SameSite=%v", gotCookie.HttpOnly, gotCookie.SameSite)
	}

	replayReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321/?token=boot-token-once", nil)
	replayReq.Host = "127.0.0.1:4321"
	replayRec := httptest.NewRecorder()
	handler.ServeHTTP(replayRec, replayReq)
	if replayRec.Code != http.StatusForbidden {
		t.Fatalf("replayed boot token got %d, want 403", replayRec.Code)
	}
	if len(replayRec.Result().Cookies()) != 0 {
		t.Fatalf("replayed boot token set unexpected cookies: %+v", replayRec.Result().Cookies())
	}

	if reached {
		t.Fatal("boot token requests must not invoke protected handler directly")
	}
}

func TestSecurityBlocksCrossOriginAndMissingCSRF(t *testing.T) {
	sec := NewSecurity("127.0.0.1:4321", "boot-token-3", "session-token-3", "csrf-token-3")
	reached := false
	handler := sec.Protect(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	}))
	cookie := &http.Cookie{Name: CookieName, Value: "session-token-3"}

	blocked := []struct {
		name   string
		method string
		origin string
		fetch  string
		csrf   string
	}{
		{"post missing csrf", http.MethodPost, "http://127.0.0.1:4321", "same-origin", ""},
		{"post wrong csrf", http.MethodPost, "http://127.0.0.1:4321", "same-origin", "wrong-csrf"},
		{"post evil.com origin", http.MethodPost, "http://evil.com", "same-origin", "csrf-token-3"},
		{"post wrong origin", http.MethodPost, "http://evil.example.com", "same-origin", "csrf-token-3"},
		{"post wrong origin scheme", http.MethodPost, "https://127.0.0.1:4321", "same-origin", "csrf-token-3"},
		{"post wrong origin port", http.MethodPost, "http://127.0.0.1:9999", "same-origin", "csrf-token-3"},
		{"post null origin", http.MethodPost, "null", "same-origin", "csrf-token-3"},
		{"post cross-site fetch", http.MethodPost, "http://127.0.0.1:4321", "cross-site", "csrf-token-3"},
		{"post same-site fetch", http.MethodPost, "http://127.0.0.1:4321", "same-site", "csrf-token-3"},
		{"post none fetch", http.MethodPost, "http://127.0.0.1:4321", "none", "csrf-token-3"},
		{"get cross-origin", http.MethodGet, "http://evil.com", "", ""},
		{"put missing csrf", http.MethodPut, "http://127.0.0.1:4321", "same-origin", ""},
		{"delete cross-site", http.MethodDelete, "http://127.0.0.1:4321", "cross-site", "csrf-token-3"},
	}

	for _, tc := range blocked {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "http://127.0.0.1:4321/api/run", nil)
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
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("got %d, want 403", rec.Code)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Fatalf("unexpected Access-Control-Allow-Origin header: %q", got)
			}
		})
	}

	if reached {
		t.Fatal("protected handler was invoked for a blocked cross-origin or unverified request")
	}

	preflight := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1:4321/api/run", nil)
	preflight.Host = "127.0.0.1:4321"
	preflight.Header.Set("Origin", "http://evil.example.com")
	preflight.AddCookie(cookie)
	preflightRec := httptest.NewRecorder()
	handler.ServeHTTP(preflightRec, preflight)
	if preflightRec.Code != http.StatusForbidden {
		t.Fatalf("OPTIONS got %d, want 403", preflightRec.Code)
	}
	if got := preflightRec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("OPTIONS emitted Access-Control-Allow-Origin: %q", got)
	}

	dupOrigin := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4321/api/run", nil)
	dupOrigin.Host = "127.0.0.1:4321"
	dupOrigin.Header.Add("Origin", "http://127.0.0.1:4321")
	dupOrigin.Header.Add("Origin", "http://evil.com")
	dupOrigin.Header.Set("Sec-Fetch-Site", "same-origin")
	dupOrigin.Header.Set(CSRFHeader, "csrf-token-3")
	dupOrigin.AddCookie(cookie)
	dupOriginRec := httptest.NewRecorder()
	handler.ServeHTTP(dupOriginRec, dupOrigin)
	if dupOriginRec.Code != http.StatusForbidden {
		t.Fatalf("duplicate Origin got %d, want 403", dupOriginRec.Code)
	}

	dupCSRF := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4321/api/run", nil)
	dupCSRF.Host = "127.0.0.1:4321"
	dupCSRF.Header.Set("Origin", "http://127.0.0.1:4321")
	dupCSRF.Header.Set("Sec-Fetch-Site", "same-origin")
	dupCSRF.Header.Add(CSRFHeader, "csrf-token-3")
	dupCSRF.Header.Add(CSRFHeader, "extra")
	dupCSRF.AddCookie(cookie)
	dupCSRFRec := httptest.NewRecorder()
	handler.ServeHTTP(dupCSRFRec, dupCSRF)
	if dupCSRFRec.Code != http.StatusForbidden {
		t.Fatalf("duplicate CSRF header got %d, want 403", dupCSRFRec.Code)
	}

	validPost := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4321/api/run", nil)
	validPost.Host = "127.0.0.1:4321"
	validPost.Header.Set("Origin", "http://127.0.0.1:4321")
	validPost.Header.Set("Sec-Fetch-Site", "same-origin")
	validPost.Header.Set(CSRFHeader, "csrf-token-3")
	validPost.AddCookie(cookie)
	validRec := httptest.NewRecorder()
	handler.ServeHTTP(validRec, validPost)
	if validRec.Code != http.StatusOK {
		t.Fatalf("valid POST got %d, want 200", validRec.Code)
	}
	if got := validRec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("valid POST emitted Access-Control-Allow-Origin: %q", got)
	}
}

func TestSecurityEmitsUniqueCSPNoncePerRequest(t *testing.T) {
	sec := NewSecurity("127.0.0.1:4321", "boot-token-4", "session-token-4", "csrf-token-4")
	var ctxNonces []string
	handler := sec.Protect(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctxNonces = append(ctxNonces, templ.GetNonce(r.Context()))
		w.WriteHeader(http.StatusOK)
	}))
	cookie := &http.Cookie{Name: CookieName, Value: "session-token-4"}

	firstNonce := requestCSPNonce(t, handler, cookie)
	secondNonce := requestCSPNonce(t, handler, cookie)

	if len(firstNonce) < 16 || len(secondNonce) < 16 {
		t.Fatalf("CSP nonces too short: %q, %q", firstNonce, secondNonce)
	}
	if firstNonce == secondNonce {
		t.Fatalf("two requests received identical CSP nonce %q", firstNonce)
	}
	if len(ctxNonces) != 2 || ctxNonces[0] != firstNonce || ctxNonces[1] != secondNonce {
		t.Fatalf("context nonces %v did not match CSP header nonces [%q %q]", ctxNonces, firstNonce, secondNonce)
	}
}

func requestCSPNonce(t *testing.T, handler http.Handler, cookie *http.Cookie) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321/", nil)
	req.Host = "127.0.0.1:4321"
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / got %d, want 200", rec.Code)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	return extractCSPNonce(t, csp)
}

func extractCSPNonce(t *testing.T, csp string) string {
	t.Helper()
	const prefix = "script-src 'self' 'nonce-"
	_, rest, ok := strings.Cut(csp, prefix)
	if !ok {
		t.Fatalf("Content-Security-Policy missing script nonce: %q", csp)
	}
	nonce, _, ok := strings.Cut(rest, "'")
	if !ok || nonce == "" {
		t.Fatalf("Content-Security-Policy malformed nonce: %q", csp)
	}
	return nonce
}

func TestSecurityBlocksMissingAndBadSessionCookie(t *testing.T) {
	sec := NewSecurity("127.0.0.1:4321", "boot-token-5", "session-token-5", "csrf-token-5")
	reached := false
	handler := sec.Protect(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	}))

	cases := []struct {
		name    string
		method  string
		path    string
		cookies []*http.Cookie
		csrf    string
	}{
		{"get missing cookie", http.MethodGet, "/", nil, ""},
		{"get empty cookie", http.MethodGet, "/", []*http.Cookie{{Name: CookieName, Value: ""}}, ""},
		{"get wrong cookie", http.MethodGet, "/", []*http.Cookie{{Name: CookieName, Value: "wrong"}}, ""},
		{"get duplicate cookies", http.MethodGet, "/", []*http.Cookie{{Name: CookieName, Value: "session-token-5"}, {Name: CookieName, Value: "other"}}, ""},
		{"post missing cookie with valid csrf", http.MethodPost, "/api/run", nil, "csrf-token-5"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "http://127.0.0.1:4321"+tc.path, nil)
			req.Host = "127.0.0.1:4321"
			if tc.csrf != "" {
				req.Header.Set("Origin", "http://127.0.0.1:4321")
				req.Header.Set("Sec-Fetch-Site", "same-origin")
				req.Header.Set(CSRFHeader, tc.csrf)
			}
			for _, c := range tc.cookies {
				req.AddCookie(c)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("got %d, want 403", rec.Code)
			}
		})
	}

	if reached {
		t.Fatal("protected handler was invoked without a valid session cookie")
	}
}

func TestSecurityFailsClosedOnNonLoopbackOrEmptyConfig(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	for _, host := range []string{"", "0.0.0.0:4321", "evil.com:4321", "127.0.0.1"} {
		sec := NewSecurity(host, "boot", "sess", "csrf")
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321/", nil)
		req.Host = host
		req.AddCookie(&http.Cookie{Name: CookieName, Value: "sess"})
		rec := httptest.NewRecorder()
		sec.Protect(okHandler).ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("non-loopback host %q got %d, want 403", host, rec.Code)
		}
	}

	emptyBoot := NewSecurity("127.0.0.1:4321", "", "sess", "csrf")
	bootReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321/?token=", nil)
	bootReq.Host = "127.0.0.1:4321"
	bootRec := httptest.NewRecorder()
	emptyBoot.Protect(okHandler).ServeHTTP(bootRec, bootReq)
	if bootRec.Code != http.StatusForbidden {
		t.Fatalf("empty boot token got %d, want 403", bootRec.Code)
	}

	emptySess := NewSecurity("127.0.0.1:4321", "boot", "", "csrf")
	sessReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321/", nil)
	sessReq.Host = "127.0.0.1:4321"
	sessReq.AddCookie(&http.Cookie{Name: CookieName, Value: ""})
	sessRec := httptest.NewRecorder()
	emptySess.Protect(okHandler).ServeHTTP(sessRec, sessReq)
	if sessRec.Code != http.StatusForbidden {
		t.Fatalf("empty session token got %d, want 403", sessRec.Code)
	}

	emptyCSRF := NewSecurity("127.0.0.1:4321", "boot", "sess", "")
	csrfReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4321/api/run", nil)
	csrfReq.Host = "127.0.0.1:4321"
	csrfReq.AddCookie(&http.Cookie{Name: CookieName, Value: "sess"})
	csrfReq.Header.Set(CSRFHeader, "")
	csrfRec := httptest.NewRecorder()
	emptyCSRF.Protect(okHandler).ServeHTTP(csrfRec, csrfReq)
	if csrfRec.Code != http.StatusForbidden {
		t.Fatalf("empty csrf token got %d, want 403", csrfRec.Code)
	}
}

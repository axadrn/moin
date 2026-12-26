package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPolicyRunsOnlyThePagesScripts(t *testing.T) {
	policy := contentSecurityPolicy("abc")
	for _, want := range []string{"script-src 'self' 'nonce-abc'", "connect-src 'self'", "frame-ancestors 'none'", "form-action 'self'"} {
		if !strings.Contains(policy, want) {
			t.Errorf("policy misses %q: %s", want, policy)
		}
	}
	if strings.Contains(policy, "stripe.com") {
		t.Errorf("policy still allows external Stripe form-action: %s", policy)
	}
}

func TestSecurityHeadersSetsHSTSOverHTTPS(t *testing.T) {
	const wantHSTS = "max-age=31536000; includeSubDomains"
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := SecurityHeaders()(ok)

	cases := []struct {
		name   string
		target string
		proto  string
		want   string
	}{
		{"direct https", "https://cloud.example.com/", "", wantHSTS},
		{"proxied https", "http://127.0.0.1:8090/", "https", wantHSTS},
		{"proxied https list", "http://127.0.0.1:8090/", "HTTPS, http", wantHSTS},
		{"plain http", "http://127.0.0.1:8090/", "", ""},
		{"proxied http", "http://127.0.0.1:8090/", "http", ""},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.target, nil)
		if tc.proto != "" {
			req.Header.Set("X-Forwarded-Proto", tc.proto)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if got := rec.Header().Get("Strict-Transport-Security"); got != tc.want {
			t.Errorf("%s: Strict-Transport-Security = %q, want %q", tc.name, got, tc.want)
		}
	}
}

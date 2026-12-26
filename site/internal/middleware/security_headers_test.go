package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/axadrn/moin/site/internal/config"
)

func TestPolicyRunsOnlyThePagesScripts(t *testing.T) {
	policy := contentSecurityPolicy(&config.Config{RenderConfig: config.RenderConfig{UmamiHost: "umami.example.com"}}, "abc")
	for _, want := range []string{"script-src 'self' 'nonce-abc' https://umami.example.com", "connect-src 'self' https://umami.example.com", "frame-ancestors 'none'",
		"form-action 'self'"} {
		if !strings.Contains(policy, want) {
			t.Errorf("policy misses %q: %s", want, policy)
		}
	}
}

func TestSecurityHeadersSetsHSTSOutsideDevelopment(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	prodRec := httptest.NewRecorder()
	SecurityHeaders(&config.Config{RenderConfig: config.RenderConfig{Development: false}})(ok).ServeHTTP(prodRec, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := prodRec.Header().Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Errorf("production Strict-Transport-Security = %q, want %q", got, "max-age=31536000")
	}

	devRec := httptest.NewRecorder()
	SecurityHeaders(&config.Config{RenderConfig: config.RenderConfig{Development: true}})(ok).ServeHTTP(devRec, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := devRec.Header().Get("Strict-Transport-Security"); got != "" {
		t.Errorf("development Strict-Transport-Security = %q, want empty", got)
	}
}

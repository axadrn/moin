package middleware

import (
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

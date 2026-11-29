package build

import "testing"

// Getenv reads the variable with the product's name in front.
func TestGetenv(t *testing.T) {
	t.Setenv("MOIN_URL", "https://example.com")
	if got := Getenv("URL"); got != "https://example.com" {
		t.Errorf("Getenv = %q, want https://example.com", got)
	}
}

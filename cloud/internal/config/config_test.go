package config

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestMissing(t *testing.T) {
	for _, key := range Needed {
		t.Setenv(key, "set")
	}
	if missing := Missing(); len(missing) != 0 {
		t.Errorf("Missing() = %v, want none", missing)
	}
	t.Setenv("STRIPE_PRODUCT_ID_PRO", " ")
	if missing := Missing(); !slices.Equal(missing, []string{"STRIPE_PRODUCT_ID_PRO"}) {
		t.Errorf("Missing() = %v, want STRIPE_PRODUCT_ID_PRO", missing)
	}
}

// The .env.example of moin.run's server names every setting it needs.
func TestEnvExampleNamesTheNeededSettings(t *testing.T) {
	example, err := os.ReadFile("../../deploy/.env.example")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for line := range strings.Lines(string(example)) {
		if name, _, ok := strings.Cut(strings.TrimSpace(line), "="); ok && !strings.HasPrefix(name, "#") {
			names[name] = true
		}
	}
	for _, name := range Needed {
		if !names[name] {
			t.Errorf("cloud/deploy/.env.example has no line %s=", name)
		}
	}
}

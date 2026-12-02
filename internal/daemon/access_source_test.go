package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRefuseIncludes refuses include, and extends of another file, in any
// document of a compose file.
func TestRefuseIncludes(t *testing.T) {
	for _, test := range []struct {
		name, compose, want string
	}{
		{"plain", "services:\n  web:\n    image: nginx\n", ""},
		{"extends in the file", "services:\n  base:\n    image: nginx\n  web:\n    extends: base\n", ""},
		{"extends a service of the file", "services:\n  base:\n    image: nginx\n  web:\n    extends: {service: base}\n", ""},
		{"include", "include: [db.yml]\nservices: {}\n", "include is not allowed"},
		{"include long", "include:\n  - path: /opt/other/compose.yml\n", "include is not allowed"},
		{"extends another file", "services:\n  web:\n    extends:\n      file: /var/lib/moin/apps/shop/releases/1/compose.json\n      service: web\n", "extends another file"},
		{"second document", "services:\n  web:\n    image: nginx\n---\ninclude: [/etc/x.yml]\n", "include is not allowed"},
		{"label file", "services:\n  web:\n    image: nginx\n    label_file: /etc/shadow\n", "label_file"},
		{"through an anchor", "x-base: &base\n  file: /etc/x.yml\n  service: web\nservices:\n  web:\n    extends: *base\n", "extends another file"},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "compose.yml")
			if err := os.WriteFile(file, []byte(test.compose), 0o644); err != nil {
				t.Fatal(err)
			}
			err := refuseIncludes(file)
			if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
				t.Fatalf("err = %v, want %q", err, test.want)
			}
		})
	}
}

// An env file that must be there and is not in the commit is an error
// that says how to send its values and name them. One that may be missing
// is fine.
func TestMissingEnvFile(t *testing.T) {
	src := t.TempDir()
	envFile := filepath.Join(src, ".env")
	config := func(required bool) map[string]any {
		return map[string]any{"services": map[string]any{"web": map[string]any{
			"env_file": []any{map[string]any{"path": envFile, "required": required}},
		}}}
	}
	err := checkSourceFiles("shop", src, config(true))
	if err == nil || !strings.Contains(err.Error(), "moin env set --file .env --app shop --server ") || !strings.Contains(err.Error(), "API_KEY: ${API_KEY}") {
		t.Errorf("missing: %v", err)
	}
	if err := checkSourceFiles("shop", src, config(false)); err != nil {
		t.Errorf("optional: %v", err)
	}
	os.WriteFile(envFile, []byte("A=1\n"), 0o600)
	if err := checkSourceFiles("shop", src, config(true)); err != nil {
		t.Errorf("there: %v", err)
	}
}

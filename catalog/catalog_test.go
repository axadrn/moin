package catalog

import (
	"encoding/hex"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestTheBinaryHoldsTheCatalog(t *testing.T) {
	folders, err := fs.ReadDir(Files, ".")
	if err != nil || len(folders) < 8 {
		t.Fatalf("%d folders, %v", len(folders), err)
	}
	for _, folder := range folders {
		if _, ok := Compose(folder.Name()); !ok {
			t.Errorf("%s has no compose.yml", folder.Name())
		}
		if _, err := fs.Stat(Files, folder.Name()+"/app.md"); err != nil {
			t.Error(err)
		}
	}
}

func TestEnvValuesAreDefaults(t *testing.T) {
	folders, _ := fs.ReadDir(Files, ".")
	for _, folder := range folders {
		body, _ := Compose(folder.Name())
		var compose struct {
			Services map[string]struct {
				Environment any
			}
		}
		if err := yaml.Unmarshal(body, &compose); err != nil {
			t.Fatalf("%s: %v", folder.Name(), err)
		}
		for name, service := range compose.Services {
			environment := map[string]any{}
			switch values := service.Environment.(type) {
			case map[string]any:
				environment = values
			case []any:
				for _, item := range values {
					if key, value, ok := strings.Cut(item.(string), "="); ok {
						environment[key] = value
					}
				}
			}
			for key, value := range environment {
				if value == nil || key == "PORT" {
					continue
				}
				if text, ok := value.(string); !ok || !strings.Contains(text, "${") {
					t.Errorf("%s: service %s sets %s to %v: write ${%s:-%v}", folder.Name(), name, key, value, key, value)
				}
			}
		}
	}
}

func TestSecrets(t *testing.T) {
	compose := []byte("image: a:${VERSION}\nA: ${DB_PASSWORD}\nB: ${APP_SECRET}\nC: ${DB_PASSWORD}\nD: ${OPTIONAL:-x}\nE: $PLAIN\nF: ${APP_URL}\n")
	if got := Secrets(compose); !slices.Equal(got, []string{"APP_SECRET", "DB_PASSWORD"}) {
		t.Errorf("Secrets = %v", got)
	}
}

func TestNewSecret(t *testing.T) {
	if got := NewSecret("APP_SECRET"); len(got) != 43 {
		t.Errorf("APP_SECRET = %d chars", len(got))
	}
	for name, size := range map[string]int{"SECRET_KEY_HEX": 64, "ENCRYPTION_KEY_HEX16": 32} {
		got := NewSecret(name)
		if _, err := hex.DecodeString(got); err != nil || len(got) != size {
			t.Errorf("%s = %q (%d chars), want %d hex digits", name, got, len(got), size)
		}
	}
	if NewSecret("A_HEX") == NewSecret("A_HEX") {
		t.Error("two secrets are the same")
	}
}

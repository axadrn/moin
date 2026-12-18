package daemon

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/catalog"
	"github.com/axadrn/moin/protocol"
	"gopkg.in/yaml.v3"
)

func TestCatalogDatabases(t *testing.T) {
	folders, _ := fs.ReadDir(catalog.Files, ".")
	for _, folder := range folders {
		app := folder.Name()
		body, _ := catalog.Compose(app)
		var compose struct {
			Services map[string]struct{ Image string }
		}
		if err := yaml.Unmarshal(body, &compose); err != nil {
			t.Fatalf("%s: %v", app, err)
		}
		config := composeConfig{Services: map[string]composeService{}}
		for name, service := range compose.Services {
			config.Services[name] = composeService{Image: service.Image}
		}
		composeJSON := filepath.Join(t.TempDir(), "compose.json")
		body, _ = json.Marshal(config)
		os.WriteFile(composeJSON, body, 0o600)
		found, _, _, err := newApps(t.TempDir()).scanDatabases(context.Background(), composeJSON)
		if err != nil {
			t.Fatalf("%s: %v", app, err)
		}
		kinds := []string{}
		for _, database := range found {
			kinds = append(kinds, database.Kind)
		}
		md, _ := fs.ReadFile(catalog.Files, app+"/app.md")
		_, line, _ := strings.Cut(string(md), "\ndatabase: ")
		line, _, _ = strings.Cut(line, "\n")
		switch line {
		case "", "sqlite":
			if len(kinds) > 0 {
				t.Errorf("%s: app.md says database: %q, but its compose file runs %v", app, line, kinds)
			}
		default:
			kind := line
			if line == "mongodb" {
				kind = protocol.DatabaseMongo
			}
			if !slices.Contains(kinds, kind) {
				t.Errorf("%s: app.md says database: %s, but moin finds %v in its compose file", app, line, kinds)
			}
		}
	}
}

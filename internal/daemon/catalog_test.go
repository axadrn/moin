package daemon

import (
	"context"
	"encoding/json"
	"io"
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

// TestCatalogSource: a catalog deploy takes its compose file from the
// catalog built into the daemon, and nothing for a name it does not have.
func TestCatalogSource(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src")
	if err := catalogSource("umami", src); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(src, "compose.yml"))
	if err != nil || !strings.Contains(string(body), "umami") {
		t.Fatalf("compose.yml = %q, %v", body, err)
	}
	for _, name := range []string{"no-such-app", "../etc", "Umami", ""} {
		if err := catalogSource(name, filepath.Join(t.TempDir(), "src")); err == nil {
			t.Errorf("took %q", name)
		}
	}
}

// TestCatalogAddress: a catalog app knows its address from the first
// start: its first domain, else its instant address. An address that is
// still the instant address follows the first domain; one you set stays.
func TestCatalogAddress(t *testing.T) {
	a := newApps(t.TempDir())
	instant := &protocol.Domains{Instant: "sslip.io", InstantIP: "203.0.113.7"}
	if err := a.catalogEnv("umami", instant); err != nil {
		t.Fatal(err)
	}
	env, _ := a.env("umami")
	if env["APP_URL"] != "https://umami.203-0-113-7.sslip.io" || env["APP_DOMAIN"] != "umami.203-0-113-7.sslip.io" || env["VERSION"] != "latest" {
		t.Fatalf("instant: %v", env)
	}
	// moin deploy --catalog umami --domain, or moin domains add.
	if err := a.addDomainLine("umami", "Stats.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := a.addDomainLine("umami", "stats.example.com"); err != nil {
		t.Fatalf("the same domain again: %v", err)
	}
	routing := a.routing("umami")
	routing.InstantIP = "203.0.113.7"
	if err := a.catalogEnv("umami", routing); err != nil {
		t.Fatal(err)
	}
	env, _ = a.env("umami")
	if env["APP_URL"] != "https://stats.example.com" || env["APP_DOMAIN"] != "stats.example.com" {
		t.Fatalf("domain: %v", env)
	}
	a.setEnv(protocol.EnvSet{App: "umami", Set: map[string]string{"APP_URL": "https://mine.example.com"}})
	writeState(a.appFile("umami"), App{Domains: []Domain{{Domain: "other.example.com"}}})
	a.catalogEnv("umami", a.routing("umami"))
	env, _ = a.env("umami")
	if env["APP_URL"] != "https://mine.example.com" || env["APP_DOMAIN"] != "stats.example.com" {
		t.Fatalf("set by hand: %v", env)
	}
	// Another app has it already.
	os.MkdirAll(a.appDir("blog"), 0o700)
	if err := a.addDomainLine("blog", "other.example.com"); err == nil || !strings.Contains(err.Error(), "umami") {
		t.Errorf("a domain of another app: %v", err)
	}
}

// TestUpdateApp: moin update --app <app> --server <server> is for a catalog app, with a version
// that can be an image tag.
func TestUpdateApp(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	os.MkdirAll(a.releaseDir("shop", 1), 0o700)
	writeState(a.appFile("shop"), App{Current: 1})
	if _, err := UpdateAppHere(context.Background(), dir, "shop", "", io.Discard); err == nil || !strings.Contains(err.Error(), "not an app of the catalog") {
		t.Errorf("your own app: %v", err)
	}
	writeRelease(t, a.releaseDir("shop", 1), releaseJSON{Deploy: &DeployRecord{Number: 1, Catalog: "umami"}})
	for _, version := range []string{"2.15 ; rm", "-x", "a\nb"} {
		if _, err := UpdateAppHere(context.Background(), dir, "shop", version, io.Discard); err == nil || !strings.Contains(err.Error(), "not a version") {
			t.Errorf("%q: %v", version, err)
		}
	}
	env, _ := a.env("shop")
	if env["VERSION"] != "" {
		t.Errorf("a wrong version was set: %v", env)
	}
}

// TestCatalogDatabases: the database an app.md names is one moin finds in
// its compose file and backs up. An app with SQLite or no database line
// runs no database service. A database inside the app's own container
// gets no copies, so the catalog page must not promise one.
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

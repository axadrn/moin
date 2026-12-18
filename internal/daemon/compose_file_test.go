package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/axadrn/moin/protocol"
)

func composeRelease(t *testing.T, a *apps, config map[string]any, detected protocol.Detected, start protocol.DeployStart, running map[string]string) (string, error) {
	t.Helper()
	app := "my-app"
	start.App, start.Number = app, 2
	release := &release{start: start, dir: a.releaseDir(app, 2), composeJSON: filepath.Join(a.releaseDir(app, 2), "compose.json"),
		config: config, running: running, envFile: a.envFile(app), env: map[string]string{"DB_PASSWORD": "s3cret-value"}}
	if err := os.MkdirAll(release.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile(app), App{Project: app}); err != nil {
		t.Fatal(err)
	}
	routed, err := route(app, detected, start.Domains)
	if err != nil {
		t.Fatal(err)
	}
	release.detected = routed
	if err := finish(release); err != nil {
		t.Fatal(err)
	}
	pinned, err := readJSON(release.composeJSON)
	if err != nil {
		t.Fatal(err)
	}
	pinNames(pinned, app, app, func(volume string) string { return "moin-0123abcd-" + volume })
	saveJSON(release.composeJSON, pinned)
	saveJSON(filepath.Join(release.dir, "base.json"), release.config)
	writeRelease(t, release.dir, releaseJSON{Detected: release.detected})
	return a.composeFile(app, 2)
}

func TestComposeFileHoldsNoSecret(t *testing.T) {
	for _, test := range []struct {
		name, url string
		held      string
	}{
		{"names", "postgres://u:${DB_PASSWORD}@db/x", ""},
		{"value", "postgres://u:s3cret$value@db/x", "the value of DB_PASSWORD"},
		{"value as compose writes it", "postgres://u:s3cret$$value@db/x", "the value of DB_PASSWORD"},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := newApps(t.TempDir())
			env := map[string]string{"DB_PASSWORD": "s3cret$value", "VERSION": "2026.10.3", "DOMAIN": "my-app.example.com", "DEBUG": "true"}
			if _, err := a.setEnv(protocol.EnvSet{App: "my-app", Set: env}); err != nil {
				t.Fatal(err)
			}
			config := map[string]any{"services": map[string]any{"web": map[string]any{
				"image":       "ghcr.io/me/my-app:2026.10.3",
				"environment": map[string]any{"DATABASE_URL": test.url, "LOG": "true"},
			}}}
			start := protocol.DeployStart{Domains: &protocol.Domains{Domains: []string{"my-app.example.com"}}}
			text, err := composeRelease(t, a, config, protocol.Detected{Kind: "compose", Service: "web", Port: 8080}, start, nil)
			if test.held == "" {
				if err != nil || !strings.Contains(text, "${DB_PASSWORD}") {
					t.Fatalf("not made: %v\n%s", err, text)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "it holds "+test.held+", so it stays on the server") || text != "" {
				t.Fatalf("made: %v\n%s", err, text)
			}
		})
	}
}

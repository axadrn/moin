package daemon

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestUninstallKeepsTheApps(t *testing.T) {
	dir := t.TempDir()
	for _, file := range []string{"daemon.json", "server.json", "backup-targets.json", "apps/shop/volumes/data/app.db", "traefik/acme.json", "routes/shop.yml"} {
		path := filepath.Join(dir, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	kept, err := Uninstall(context.Background(), dir, false, func(string, ...any) {})
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	var left []string
	for _, entry := range entries {
		left = append(left, entry.Name())
	}
	if !slices.Equal(left, []string{"apps", "routes", "traefik"}) {
		t.Errorf("left %v, want apps, routes and traefik", left)
	}
	if len(kept) == 0 || !strings.Contains(kept[0], "shop") {
		t.Errorf("kept %v, want the app shop first", kept)
	}
}

// What an app follows goes with moin, with its deploy key: a moin
// installed again later deploys no push by itself.
func TestUninstallStopsFollowing(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{Current: 3, Follow: &Follow{Repo: "git@example.com:ada/shop.git", Branch: "main"}}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(a.deployKey("shop"), []byte("key"), 0o600)
	os.WriteFile(a.knownHosts("shop"), []byte("example.com ssh-ed25519 AAAA\n"), 0o600)
	// An app that follows nothing gets no app.json from it.
	os.MkdirAll(a.appDir("blog"), 0o700)
	if _, err := Uninstall(context.Background(), dir, false, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	if state, _ := a.load("shop"); state.Follow != nil || state.Current != 3 {
		t.Errorf("shop after the uninstall: %+v", state)
	}
	if exists(a.deployKey("shop")) || exists(a.knownHosts("shop")) || exists(a.appFile("blog")) {
		t.Error("the deploy key or its host key stayed, or blog got an app.json")
	}
}

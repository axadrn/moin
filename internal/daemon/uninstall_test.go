package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestUninstallKeepsTheApps(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	if err := os.WriteFile(config, []byte("name: my-server\nsecurity: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A fake nft and systemctl: the real firewall and sshd stay alone.
	fakeFirewall(t)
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
	// A moin installed again starts with nothing closed.
	if body, _ := os.ReadFile(config); strings.Contains(string(body), "security") {
		t.Errorf("the config still says what was closed:\n%s", body)
	}
}

// Without --apps, port 22 opens wherever moin's firewall is.
func TestUninstallOpensSSHBehindTheFirewall(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	// The fake nft says moin's table is loaded.
	bin := fakeFirewall(t)
	if _, err := Uninstall(context.Background(), t.TempDir(), false, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	if log := readFile(filepath.Join(bin, "log")); !strings.Contains(log, "nft delete table inet "+firewallTable) {
		t.Fatalf("the firewall stays:\n%s", log)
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

// Without --apps the config forgets what was closed, but keeps the
// tunnel, which still carries the web: a moin installed again keeps the
// proxy behind it, off ports 80 and 443.
func TestUninstallKeepsTheTunnel(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	if err := os.WriteFile(config, []byte("name: my-server\nsecurity:\n  ssh_on_tailscale: true\n  firewall: true\n  tunnel_token: token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeFirewall(t)
	dir := t.TempDir()
	if _, err := Uninstall(context.Background(), dir, false, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	if got, set, err := loadSecurity(dir); err != nil || !set || got != (SecurityConfig{TunnelToken: "token"}) {
		t.Fatalf("security = %+v, %v, %v", got, set, err)
	}
	if mode := newApps(dir).proxyMode(); mode != "tunnel" {
		t.Fatalf("the proxy of a moin installed again: %q", mode)
	}
}

// With --apps but without nft, moin's firewall can't come down: the
// uninstall stops before it deletes anything, so moin unlock stays.
func TestUninstallWithAppsKeepsMoinWithoutNft(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	os.WriteFile(config, []byte("security:\n  ssh_on_tailscale: true\n"), 0o600)
	bin := fakeFirewall(t)
	os.Remove(filepath.Join(bin, "nft"))
	t.Setenv("PATH", bin)
	os.WriteFile(firewallFile, []byte("table inet moin {\n}\n"), 0o600)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "apps", "shop"), 0o700)
	if _, err := Uninstall(context.Background(), dir, true, func(string, ...any) {}); !errors.Is(err, errNoNft) {
		t.Fatalf("err = %v, want errNoNft", err)
	}
	if !exists(config) || !exists(filepath.Join(dir, "apps", "shop")) {
		t.Fatal("it deleted something")
	}
}

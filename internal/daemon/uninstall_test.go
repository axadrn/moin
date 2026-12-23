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
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	if err := os.WriteFile(config, []byte("name: my-server\nsecurity: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeFirewall(t)
	dir := t.TempDir()
	for _, file := range []string{"state.db", "apps/shop/volumes/data/app.db", "traefik/acme.json", "routes/shop.yml"} {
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
	if body, _ := os.ReadFile(config); strings.Contains(string(body), "security") {
		t.Errorf("the config still says what was closed:\n%s", body)
	}
}

func TestUninstallOpensSSHBehindTheFirewall(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	bin := fakeFirewall(t)
	if _, err := Uninstall(context.Background(), t.TempDir(), false, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	if log := readFile(filepath.Join(bin, "log")); !strings.Contains(log, "nft delete table inet "+firewallTable) {
		t.Fatalf("the firewall stays:\n%s", log)
	}
}

func TestUninstallWithAppsStopsGuardAndRemovesConfigDir(t *testing.T) {
	etcDir := filepath.Join(t.TempDir(), "moin")
	if err := os.MkdirAll(etcDir, 0o700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(etcDir, "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	if err := os.WriteFile(config, []byte("name: my-server\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := fakeFirewall(t)
	firewallFile = filepath.Join(etcDir, "firewall.nft")
	if _, err := Uninstall(context.Background(), t.TempDir(), true, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	if log := readFile(filepath.Join(bin, "log")); !strings.Contains(log, "systemctl stop "+guardUnit+".timer") {
		t.Fatalf("guard timer was not stopped:\n%s", log)
	}
	if _, err := os.Stat(firewallFile + ".lock"); !os.IsNotExist(err) {
		t.Fatalf("firewall lock still exists: %v", err)
	}
	if _, err := os.Stat(etcDir); !os.IsNotExist(err) {
		t.Fatalf("config dir %s was not removed: %v", etcDir, err)
	}
}

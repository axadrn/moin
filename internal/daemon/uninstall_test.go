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
}

// Without --apps, port 22 opens wherever moin's firewall is.
func TestUninstallOpensSSHBehindTheFirewall(t *testing.T) {
	// The fake nft says moin's table is loaded.
	bin := fakeFirewall(t)
	if _, err := Uninstall(context.Background(), t.TempDir(), false, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	if log := readFile(filepath.Join(bin, "log")); !strings.Contains(log, "nft delete table inet "+firewallTable) {
		t.Fatalf("the firewall stays:\n%s", log)
	}
}

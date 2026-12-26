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

func TestUninstallStopsBeforeRemoveAllWhenAppsUnreadable(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	fakeFirewall(t)
	dir := t.TempDir()
	appsFile := filepath.Join(dir, "apps")
	if err := os.WriteFile(appsFile, []byte("not-a-dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dir, "keep.txt")
	if err := os.WriteFile(keep, []byte("stay"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Uninstall(context.Background(), dir, true, func(string, ...any) {}); err == nil {
		t.Fatal("Uninstall succeeded when apps dir could not be read")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("Uninstall removed %s despite ReadDir failure: %v", keep, err)
	}
}

func TestUninstallReturnsVolumeDeleteError(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	fakeCommand(t, "docker", `case "$1 $2" in
"compose -p") exit 0 ;;
"volume ls") echo "shop_data" ;;
"volume rm") echo "volume in use" >&2; exit 1 ;;
esac
`)
	err := removeAppAndVolumes(context.Background(), a, "shop", func(string, ...any) {})
	if err == nil || !strings.Contains(err.Error(), "volume in use") {
		t.Fatalf("removeAppAndVolumes err = %v, want volume delete error", err)
	}
}

func TestUninstallRemovesDeployKeyWhenPreviewsActive(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	if err := os.WriteFile(config, []byte("name: my-server\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeFirewall(t)
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{
		Follow:  &Follow{Repo: "https://github.com/acme/shop", Branch: "main"},
		Preview: &Preview{Repo: "https://github.com/acme/shop", Domain: "preview.example.com", Base: "main"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{a.deployKey("shop"), a.knownHosts("shop")} {
		if err := os.WriteFile(file, []byte("secret-key"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Uninstall(context.Background(), dir, false, func(string, ...any) {}); err != nil {
		t.Fatalf("Uninstall = %v", err)
	}
	for _, file := range []string{a.deployKey("shop"), a.knownHosts("shop")} {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatalf("%s still exists after uninstall: %v", file, err)
		}
	}
	state, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if state.Follow != nil {
		t.Fatalf("state.Follow = %+v, want nil", state.Follow)
	}
}

package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/axadrn/moin/protocol"
)

func liveApp(t *testing.T, a *apps, app string) {
	t.Helper()
	dir := a.releaseDir(app, 1)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	saveJSON(filepath.Join(dir, "compose.json"), map[string]any{"services": map[string]any{"web": map[string]any{"image": app + ":1"}}})
	writeRelease(t, dir, releaseJSON{Detected: protocol.Detected{Service: "web", Port: 8080, Domains: []string{app + ".example.com"}}})
	if err := writeState(a.appFile(app), App{Current: 1, Project: app}); err != nil {
		t.Fatal(err)
	}
}

func inTunnelMode(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("changes the firewall")
	}
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	if err := os.WriteFile(config, []byte("security:\n  tunnel_token: token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, unit := firewallFile, firewallUnitFile
	firewallFile, firewallUnitFile = filepath.Join(t.TempDir(), "firewall.nft"), filepath.Join(t.TempDir(), "moin-firewall.service")
	t.Cleanup(func() { firewallFile, firewallUnitFile = file, unit })
}

func proxyOff(t *testing.T) {
	t.Helper()
	fakeCommand(t, "docker", `case "$*" in
version*) echo 29.1.2 ;;
"network inspect -f"*) echo 172.18.0.0/16 ;;
esac
`)
	inTunnelMode(t)
}

func TestEnsureProxyWaitsForTheAppsLock(t *testing.T) {
	a := newApps(t.TempDir())
	proxyOff(t)
	liveApp(t, a, "shop")
	unlock := a.lock("shop")
	done := make(chan error)
	go func() { done <- a.ensureProxy(t.Context(), "", t.Logf) }()
	time.Sleep(100 * time.Millisecond)
	if exists(a.routesFile("shop")) {
		t.Fatal("the routes were written while another held the app's lock")
	}
	unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !exists(a.routesFile("shop")) {
		t.Fatal("no routes after the lock was free")
	}
}

func TestEnsureProxyInsideADeploy(t *testing.T) {
	a := newApps(t.TempDir())
	proxyOff(t)
	for _, app := range []string{"blog", "shop", "wiki"} {
		liveApp(t, a, app)
	}
	deploy := a.lock("blog")
	defer deploy()
	other := a.lock("wiki")
	defer other()
	done := make(chan error)
	go func() { done <- a.ensureProxy(t.Context(), "blog", t.Logf) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the proxy waits for a lock inside a deploy")
	}
	if !exists(a.routesFile("blog")) || !exists(a.routesFile("shop")) {
		t.Error("the routes of the deploy's app or of a free app are missing")
	}
	if exists(a.routesFile("wiki")) {
		t.Error("the routes of an app another holds were written")
	}
	unlock, ok := tryFileLock(a.lockFile("shop"))
	if !ok {
		t.Fatal("the proxy kept the lock of shop")
	}
	unlock()
}

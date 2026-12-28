package daemon

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/axadrn/moin/protocol"
)

func liveApp(t *testing.T, a *apps, app string) {
	t.Helper()
	dir := a.deployDir(app, 1)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	saveJSON(filepath.Join(dir, "compose.json"), map[string]any{"services": map[string]any{"web": map[string]any{"image": app + ":1"}}})
	writeDeploy(t, dir, deployJSON{Detected: protocol.Detected{Service: "web", Port: 8080, Domains: []string{app + ".example.com"}}})
	if err := writeState(a.appFile(app), App{Current: 1}); err != nil {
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

func waitAppLockContended(t *testing.T, a *apps, app string, done <-chan error) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		if appLockHeld(a, app) {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("completed while lock was held (err=%v)", err)
		case <-tick.C:
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s lock contention", app)
		}
	}
}

func appLockHeld(a *apps, app string) bool {
	a.mu.Lock()
	lock := a.locks[app]
	a.mu.Unlock()
	if lock == nil {
		return false
	}
	if !lock.TryLock() {
		return true
	}
	lock.Unlock()
	return false
}

func TestEnsureProxyWaitsForTheAppsLock(t *testing.T) {
	a := newApps(t.TempDir())
	proxyOff(t)
	liveApp(t, a, "shop")
	unlock, err := fileLock(a.lockFile("shop"))
	if err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			unlock()
		}
	}
	done := make(chan error, 1)
	var finished bool
	defer func() {
		release()
		if !finished {
			select {
			case <-done:
			case <-time.After(time.Second):
			}
		}
	}()

	go func() { done <- a.ensureProxy(t.Context(), "", t.Logf) }()
	waitAppLockContended(t, a, "shop", done)

	if exists(a.routesFile("shop")) {
		t.Fatal("the routes were written while another held the app's lock")
	}
	release()

	select {
	case err := <-done:
		finished = true
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ensureProxy did not finish after lock release")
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
	deploy, err := a.lockApp("blog")
	if err != nil {
		t.Fatal(err)
	}
	defer deploy()
	other, err := a.lockApp("wiki")
	if err != nil {
		t.Fatal(err)
	}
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

func TestEnsureProxyKeepsOldProxyWhenPullFails(t *testing.T) {
	a := newApps(t.TempDir())
	inTunnelMode(t)
	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
case "$*" in
version*) echo 29.1.2 ;;
"network inspect -f"*) echo 172.18.0.0/16 ;;
"inspect -f"*) echo "true traefik:v3.5 tunnel oldsetup" ;;
"image inspect"*) exit 1 ;;
"pull "*) echo "registry unreachable" >&2; exit 1 ;;
"rm "*) touch "$dir/removed" ;;
esac
`)
	err := a.ensureProxy(t.Context(), "", t.Logf)
	if err == nil || !strings.Contains(err.Error(), "registry unreachable") {
		t.Fatalf("ensureProxy err = %v, want pull error", err)
	}
	if _, statErr := os.Stat(filepath.Join(bin, "removed")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("old proxy was removed even though docker pull failed")
	}
}

func TestEnsureProxyKeepsOldProxyWhenDirectPortBusy(t *testing.T) {
	a := newApps(t.TempDir())
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	if err := os.WriteFile(config, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	previousPorts := proxyPorts
	proxyPorts = []string{port}
	t.Cleanup(func() { proxyPorts = previousPorts })

	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
case "$*" in
version*) echo 29.1.2 ;;
"network inspect -f"*) echo 172.18.0.0/16 ;;
"inspect -f"*) echo "true `+proxyImage+` tunnel oldsetup" ;;
"image inspect"*) exit 0 ;;
"rm "*) touch "$dir/removed" ;;
esac
`)
	err = a.ensureProxy(t.Context(), "", t.Logf)
	if err == nil || !strings.Contains(err.Error(), "is taken by another program") {
		t.Fatalf("ensureProxy err = %v, want busy port error", err)
	}
	if _, statErr := os.Stat(filepath.Join(bin, "removed")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("old tunnel proxy was removed even though direct port was busy")
	}
}

func TestRoutesNoCollisionBetweenAppAndHyphenatedApp(t *testing.T) {
	fooDetected := protocol.Detected{
		Service:        "web",
		Port:           8080,
		Domains:        []string{"foo.example.com", "www.foo.example.com"},
		Instant:        "foo.1.2.3.4.sslip.io",
		ServiceDomains: map[string][]string{"api": {"api.foo.example.com"}},
	}
	fooServices := map[string]any{
		"web": map[string]any{"image": "foo:1"},
		"api": map[string]any{"image": "api:1", "ports": []any{"9090:9090"}},
	}
	fooTunnelDetected := protocol.Detected{
		Service: "web",
		Port:    8080,
		Domains: []string{"ft.example.com", "www.ft.example.com"},
		Instant: "foo-tunnel.1.2.3.4.sslip.io",
	}
	fooInstantDetected := protocol.Detected{
		Service: "web",
		Port:    8080,
		Domains: []string{"fi.example.com"},
	}

	type parsedHTTP struct {
		HTTP struct {
			Routers           map[string]any `yaml:"routers"`
			Middlewares       map[string]any `yaml:"middlewares"`
			Services          map[string]any `yaml:"services"`
			ServersTransports map[string]any `yaml:"serversTransports"`
		} `yaml:"http"`
	}
	parse := func(app string, detected protocol.Detected, services map[string]any) parsedHTTP {
		t.Helper()
		raw, err := routesYAML(appRoutes(app, detected, services, []string{"ada:hash"}, nil))
		if err != nil {
			t.Fatal(err)
		}
		var doc parsedHTTP
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		return doc
	}

	foo := parse("foo", fooDetected, fooServices)
	fooTunnel := parse("foo-tunnel", fooTunnelDetected, map[string]any{"web": map[string]any{"image": "ft:1"}})
	fooInstant := parse("foo-instant", fooInstantDetected, map[string]any{"web": map[string]any{"image": "fi:1"}})

	for _, wantRouter := range []string{"foo", "foo_tunnel", "foo_instant", "foo_svc_api", "foo_svc_api_tunnel"} {
		if _, ok := foo.HTTP.Routers[wantRouter]; !ok {
			t.Errorf("foo missing router %q in %v", wantRouter, foo.HTTP.Routers)
		}
	}
	for _, wantMW := range []string{"foo_auth", "foo_www", "foo_https"} {
		if _, ok := foo.HTTP.Middlewares[wantMW]; !ok {
			t.Errorf("foo missing middleware %q in %v", wantMW, foo.HTTP.Middlewares)
		}
	}
	for _, wantTransport := range []string{"foo_swap", "foo_svc_api_swap"} {
		transport, ok := foo.HTTP.ServersTransports[wantTransport].(map[string]any)
		if !ok {
			t.Errorf("foo missing serversTransport %q in %v", wantTransport, foo.HTTP.ServersTransports)
			continue
		}
		timeouts, _ := transport["forwardingTimeouts"].(map[string]any)
		if timeouts["idleConnTimeout"] != "1s" {
			t.Errorf("serversTransport %q idleConnTimeout = %v, want 1s", wantTransport, timeouts["idleConnTimeout"])
		}
	}
	fooService, _ := foo.HTTP.Services["foo"].(map[string]any)
	fooLB, _ := fooService["loadBalancer"].(map[string]any)
	if fooLB["serversTransport"] != "foo_swap@file" {
		t.Errorf("foo loadBalancer.serversTransport = %v, want foo_swap@file", fooLB["serversTransport"])
	}

	seenRouters := map[string]string{}
	seenMiddlewares := map[string]string{}
	seenServices := map[string]string{}
	seenTransports := map[string]string{}
	for app, doc := range map[string]parsedHTTP{"foo": foo, "foo-tunnel": fooTunnel, "foo-instant": fooInstant} {
		for name := range doc.HTTP.Routers {
			if other, dup := seenRouters[name]; dup {
				t.Errorf("router %q collides between %s and %s", name, other, app)
			}
			seenRouters[name] = app
		}
		for name := range doc.HTTP.Middlewares {
			if other, dup := seenMiddlewares[name]; dup {
				t.Errorf("middleware %q collides between %s and %s", name, other, app)
			}
			seenMiddlewares[name] = app
		}
		for name := range doc.HTTP.Services {
			if other, dup := seenServices[name]; dup {
				t.Errorf("service %q collides between %s and %s", name, other, app)
			}
			seenServices[name] = app
		}
		for name := range doc.HTTP.ServersTransports {
			if other, dup := seenTransports[name]; dup {
				t.Errorf("serversTransport %q collides between %s and %s", name, other, app)
			}
			seenTransports[name] = app
		}
	}
}

func TestEnsureProxySerializesSetupAndSkipsRedundantRecreate(t *testing.T) {
	a := newApps(t.TempDir())
	inTunnelMode(t)
	liveApp(t, a, "shop")

	network := "name=" + proxyNetwork + ",gw-priority=1"
	mounts := []string{"-v", a.proxyDir() + ":/data", "-v", a.routesDir() + ":/routes:ro"}
	flags := proxyFlags("tunnel", "172.18.0.0/16")
	setup := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(append(append([]string{network}, mounts...), flags...), "\n"))))[:12]
	want := "true " + proxyImage + " tunnel " + setup

	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
case "$*" in
version*) echo 29.1.2 ;;
"network inspect -f"*) echo 172.18.0.0/16 ;;
"inspect -f"*)
	if [ -f "$dir/ready" ]; then
		echo "`+want+`"
		exit 0
	fi
	exit 1
	;;
"rm "*|"run "*)
	printf '%s\n' "$*" >> "$dir/ops.log"
	;;
esac
`)

	unlock, err := fileLock(a.proxySetupLockFile())
	if err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			unlock()
		}
	}
	done := make(chan error, 1)
	var finished bool
	defer func() {
		release()
		if !finished {
			select {
			case <-done:
			case <-time.After(time.Second):
			}
		}
	}()

	go func() { done <- a.ensureProxy(t.Context(), "", t.Logf) }()

	deadline := time.Now().Add(5 * time.Second)
	for !exists(a.routesFile("shop")) {
		select {
		case err := <-done:
			t.Fatalf("ensureProxy finished while setup lock was held: %v", err)
		case <-time.After(5 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for ensureProxy to reach setup lock")
		}
	}
	if exists(filepath.Join(bin, "ops.log")) {
		t.Fatal("ensureProxy ran docker rm/run before acquiring setup lock")
	}
	if err := os.WriteFile(filepath.Join(bin, "ready"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	release()

	select {
	case err := <-done:
		finished = true
		if err != nil {
			t.Fatalf("ensureProxy: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ensureProxy did not finish after setup lock release")
	}
	if ops, err := os.ReadFile(filepath.Join(bin, "ops.log")); err == nil && len(ops) > 0 {
		t.Fatalf("ensureProxy recreated already-matching proxy after lock release: %q", ops)
	}
}

func TestBuildRoutesMarkerHasNoCertResolver(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "shop")
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	if err := os.WriteFile(config, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	raw, marker, err := a.buildRoutes("shop")
	if err != nil {
		t.Fatal(err)
	}
	if len(marker) != 16 {
		t.Fatalf("marker = %q, want 16 hex chars", marker)
	}
	if strings.Contains(strings.ToLower(string(raw)), "certresolver") {
		t.Fatalf("direct marker route must never set certResolver:\n%s", raw)
	}

	var doc struct {
		HTTP struct {
			Routers  map[string]map[string]any `yaml:"routers"`
			Services map[string]map[string]any `yaml:"services"`
		} `yaml:"http"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	markerRouter, ok := doc.HTTP.Routers["shop_marker"]
	if !ok {
		t.Fatalf("missing shop_marker router in %v", doc.HTTP.Routers)
	}
	wantRule := "Host(`moin.invalid`) && Path(`/.moin-route/" + marker + "`)"
	if markerRouter["rule"] != wantRule {
		t.Fatalf("marker rule = %v, want %q", markerRouter["rule"], wantRule)
	}
	eps, _ := markerRouter["entryPoints"].([]any)
	if len(eps) != 1 || eps[0] != "websecure" {
		t.Fatalf("direct marker entryPoints = %v, want [websecure]", eps)
	}
	tlsField, hasTLS := markerRouter["tls"]
	if !hasTLS {
		t.Fatal("direct marker router missing tls: {}")
	}
	if tlsMap, ok := tlsField.(map[string]any); !ok || len(tlsMap) != 0 {
		t.Fatalf("direct marker tls = %#v, want empty map", tlsField)
	}
	markerSvc, ok := doc.HTTP.Services["shop_marker_svc"]
	if !ok {
		t.Fatalf("missing shop_marker_svc in %v", doc.HTTP.Services)
	}
	lb, _ := markerSvc["loadBalancer"].(map[string]any)
	servers, _ := lb["servers"].([]any)
	if len(servers) != 0 {
		t.Fatalf("marker service servers = %v, want empty", servers)
	}

	if err := os.WriteFile(config, []byte("security:\n  tunnel_token: token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tunnelRaw, tunnelMarker, err := a.buildRoutes("shop")
	if err != nil {
		t.Fatal(err)
	}
	if tunnelMarker != marker {
		t.Fatalf("tunnel marker = %q, want same base marker %q", tunnelMarker, marker)
	}
	doc.HTTP.Routers = nil
	if err := yaml.Unmarshal(tunnelRaw, &doc); err != nil {
		t.Fatal(err)
	}
	tunnelRouter := doc.HTTP.Routers["shop_marker"]
	eps, _ = tunnelRouter["entryPoints"].([]any)
	if len(eps) != 1 || eps[0] != tunnelEntrypoint {
		t.Fatalf("tunnel marker entryPoints = %v, want [%s]", eps, tunnelEntrypoint)
	}
	if _, hasTLS := tunnelRouter["tls"]; hasTLS {
		t.Fatalf("tunnel marker router should not set tls: %v", tunnelRouter)
	}

	if err := a.change("shop", func(state *App) error {
		state.Containers = map[string][]string{"web": {"shop-web-2"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, nextMarker, err := a.buildRoutes("shop")
	if err != nil {
		t.Fatal(err)
	}
	if nextMarker == marker {
		t.Fatalf("marker did not change after container switch: %q", nextMarker)
	}
}

func TestWriteRoutesNoOpWhenUnchanged(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "shop")
	if err := a.writeRoutes("shop"); err != nil {
		t.Fatal(err)
	}
	file := a.routesFile("shop")
	oldTime := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(file, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	if err := a.writeRoutes("shop"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(oldTime) {
		t.Fatalf("writeRoutes rewrote unchanged file: mtime = %v, want %v", info.ModTime(), oldTime)
	}

	if err := a.change("shop", func(state *App) error {
		state.Containers = map[string][]string{"web": {"shop-web-2"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.writeRoutes("shop"); err != nil {
		t.Fatal(err)
	}
	info, err = os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().After(oldTime) {
		t.Fatalf("writeRoutes did not rewrite changed file: mtime = %v", info.ModTime())
	}
}

func TestProxyImagePinnedPatch(t *testing.T) {
	_, tag, ok := strings.Cut(proxyImage, ":v")
	if !ok {
		t.Fatalf("proxyImage = %q, want :vX.Y.Z tag", proxyImage)
	}
	parts := strings.Split(tag, ".")
	if len(parts) != 3 {
		t.Fatalf("proxyImage = %q, want pinned patch version vX.Y.Z", proxyImage)
	}
	for _, part := range parts {
		if _, err := strconv.Atoi(part); err != nil {
			t.Fatalf("proxyImage = %q, invalid version segment %q", proxyImage, part)
		}
	}
}

func TestRoutesWWWRedirectFollowsDomainOrder(t *testing.T) {
	toApex, toWWW := wwwRedirects([]string{"example.com", "www.example.com"})
	if len(toApex) != 1 || toApex[0] != `example\.com` || len(toWWW) != 0 {
		t.Fatalf("apex-first got toApex=%v toWWW=%v", toApex, toWWW)
	}
	toApex, toWWW = wwwRedirects([]string{"www.example.com", "example.com"})
	if len(toWWW) != 1 || toWWW[0] != `example\.com` || len(toApex) != 0 {
		t.Fatalf("www-first got toApex=%v toWWW=%v", toApex, toWWW)
	}
	raw, err := routesYAML(appRoutes("shop", protocol.Detected{
		Service: "web",
		Port:    8080,
		Domains: []string{"www.example.com", "example.com"},
	}, map[string]any{"web": map[string]any{"image": "shop:1"}}, nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "shop_apex") || !strings.Contains(string(raw), "https://www.${1}${3}") {
		t.Fatalf("expected apex->www redirect middleware in routes YAML:\n%s", string(raw))
	}
}

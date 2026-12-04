package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/protocol"
)

func TestProxyNetworks(t *testing.T) {
	config := map[string]any{"services": map[string]any{
		"web":    map[string]any{"image": "web"},
		"api":    map[string]any{"image": "api", "networks": map[string]any{"default": nil, "back": nil}},
		"admin":  map[string]any{"image": "admin", "networks": map[string]any{"front": nil, "back": nil}},
		"worker": map[string]any{"image": "worker", "networks": map[string]any{"jobs": nil}},
	}}
	for _, test := range []struct {
		name     string
		detected protocol.Detected
		want     string
	}{
		{"no address", protocol.Detected{Service: "web"}, "[]"},
		{"the main service", protocol.Detected{Service: "web", Domains: []string{"example.com"}}, "[default]"},
		{"an instant address", protocol.Detected{Service: "web", Instant: "web.203-0-113-7.sslip.io"}, "[default]"},
		{"two services on default", protocol.Detected{Service: "web", Domains: []string{"example.com"}, ServiceDomains: map[string][]string{"api": {"api.example.com"}}}, "[default]"},
		{"a service off default", protocol.Detected{Service: "web", Domains: []string{"example.com"}, ServiceDomains: map[string][]string{"admin": {"admin.example.com"}}}, "[default back]"},
		{"a service without domains", protocol.Detected{Service: "web", ServiceDomains: map[string][]string{"worker": nil}}, "[]"},
	} {
		if got := fmt.Sprint(proxyNetworks(config, test.detected)); got != test.want {
			t.Errorf("%s: the proxy joins %s, want %s", test.name, got, test.want)
		}
	}
}

// fakeNetworkDocker answers the docker commands of the proxy's networks with
// answers, by the start of their arguments, and writes down every call.
func fakeNetworkDocker(t *testing.T, answers map[string]string) string {
	t.Helper()
	calls := filepath.Join(t.TempDir(), "calls")
	script := "echo \"$*\" >> " + calls + "\ncase \"$*\" in\n"
	for prefix, answer := range answers {
		script += fmt.Sprintf("%q*) printf '%%s\\n' %s ;;\n", prefix, answer)
	}
	fakeCommand(t, "docker", script+"esac\n")
	return calls
}

func readCalls(t *testing.T, calls string) []string {
	t.Helper()
	body, _ := os.ReadFile(calls)
	return strings.Split(strings.TrimSpace(string(body)), "\n")
}

// TestConnectProxy: the proxy joins the network of every routed service,
// leaves the networks of apps it no longer routes to, and stays on its own.
func TestConnectProxy(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "blog")
	liveApp(t, a, "shop")
	// api routes to a service on a network of its own.
	liveApp(t, a, "api")
	saveJSON(filepath.Join(a.releaseDir("api", 1), "compose.json"), map[string]any{
		"services": map[string]any{"web": map[string]any{"image": "api:1", "networks": map[string]any{"front": nil}}},
		"networks": map[string]any{"front": map[string]any{"name": "api_front"}},
	})
	calls := fakeNetworkDocker(t, map[string]string{
		"inspect -f":          "'" + proxyNetwork + " shop_default gone_default'",
		"network ls --format": proxyNetwork + " shop_default blog_default api_default api_front gone_default other",
	})
	if err := a.connectProxy(t.Context()); err != nil {
		t.Fatal(err)
	}
	changes := []string{}
	for _, call := range readCalls(t, calls) {
		if strings.HasPrefix(call, "network connect") || strings.HasPrefix(call, "network disconnect") {
			changes = append(changes, call)
		}
	}
	want := []string{
		"network disconnect gone_default " + proxyName,
		"network connect blog_default " + proxyName,
		"network connect api_front " + proxyName,
	}
	if strings.Join(changes, "\n") != strings.Join(want, "\n") {
		t.Errorf("changes:\n%s\nwant:\n%s", strings.Join(changes, "\n"), strings.Join(want, "\n"))
	}

	// Without a proxy there is nothing to connect.
	calls = fakeNetworkDocker(t, map[string]string{"inspect": "x; exit 1"})
	if err := a.connectProxy(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := readCalls(t, calls); len(got) != 1 {
		t.Errorf("calls without a proxy: %v", got)
	}
}

// TestRemoveDisconnectsTheProxyFirst: Docker removes no network a container
// is still on, so the proxy leaves the app's networks before compose down.
func TestRemoveDisconnectsTheProxyFirst(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "shop")
	calls := fakeNetworkDocker(t, map[string]string{
		"network ls --filter label=com.docker.compose.project=shop": "shop_default shop_back",
	})
	if err := a.remove(t.Context(), "shop"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"network ls --filter label=com.docker.compose.project=shop --format {{.Name}}",
		"network disconnect shop_default " + proxyName,
		"network disconnect shop_back " + proxyName,
		"compose -p shop down --rmi all --remove-orphans",
		"network ls --filter label=" + labelNetwork + " --format {{.Name}}",
	}
	if got := readCalls(t, calls); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestLeaveProxyNetwork moves an app an older moin put on the proxy's
// network off it: its compose file leaves it, the proxy joins the app's
// network, and only then the app's container leaves the proxy's.
func TestLeaveProxyNetwork(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "shop")
	file := filepath.Join(a.releaseDir("shop", 1), "compose.json")
	saveJSON(file, map[string]any{
		"services": map[string]any{"web": map[string]any{"image": "shop:1", "networks": map[string]any{"default": nil, proxyNetwork: nil}}},
		"networks": map[string]any{"default": map[string]any{"name": "shop_default"}, proxyNetwork: map[string]any{"name": proxyNetwork, "external": true}},
	})
	calls := fakeNetworkDocker(t, map[string]string{
		"inspect -f":          proxyNetwork,
		"network ls --format": proxyNetwork + " shop_default",
		"network inspect -f {{range .Containers}}": proxyName + " " + tunnelName + " shop-web-1",
	})
	if err := a.leaveProxyNetwork(t.Context()); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(file)
	if strings.Contains(string(body), proxyNetwork) || !strings.Contains(string(body), "shop_default") {
		t.Errorf("compose.json: %s", body)
	}
	changes := []string{}
	for _, call := range readCalls(t, calls) {
		if strings.HasPrefix(call, "network connect") || strings.HasPrefix(call, "network disconnect") {
			changes = append(changes, call)
		}
	}
	want := []string{
		"network connect shop_default " + proxyName,
		"network disconnect " + proxyNetwork + " shop-web-1",
	}
	if strings.Join(changes, "\n") != strings.Join(want, "\n") {
		t.Errorf("changes:\n%s\nwant:\n%s", strings.Join(changes, "\n"), strings.Join(want, "\n"))
	}
}

// TestUpAppStepsOffOnlyForNewNetworks: compose makes a network anew when
// its settings changed, and Docker removes none the proxy is still on. The
// proxy leaves the app's networks for an up that changes them, and only
// then: else it keeps serving through the up.
func TestUpAppStepsOffOnlyForNewNetworks(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "shop")
	live := a.live("shop")
	next := filepath.Join(t.TempDir(), "compose.json")
	for _, test := range []struct {
		name     string
		config   map[string]any
		detected protocol.Detected
		leaves   bool
	}{
		{"the same networks", map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:2"}}}, live, false},
		{"a network setting changed", map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:2"}},
			"networks": map[string]any{"default": map[string]any{"name": "shop_default", "labels": map[string]any{"team": "ada"}}}}, live, true},
		{"the routed service moved", map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:2", "networks": map[string]any{"front": nil}}}}, live, true},
		{"no address any more", map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:2"}}}, protocol.Detected{Service: "web"}, true},
	} {
		saveJSON(next, test.config)
		calls := fakeNetworkDocker(t, map[string]string{"network ls --filter": "shop_default"})
		if err := a.upApp(t.Context(), "shop", next, test.detected, t.Logf, "up", "-d"); err != nil {
			t.Fatal(err)
		}
		got := readCalls(t, calls)
		if left := slices.Contains(got, "network disconnect shop_default "+proxyName); left != test.leaves {
			t.Errorf("%s: the proxy left: %v, want %v: %v", test.name, left, test.leaves, got)
		}
		if !strings.Contains(got[len(got)-1], " up -d") {
			t.Errorf("%s: the up is not last: %v", test.name, got)
		}
	}
	// A first deploy has no live release: nothing to stay on.
	if !newApps(t.TempDir()).changesNetworks("blog", next, live) {
		t.Error("a first deploy keeps the networks")
	}
}

// TestFirstDeployIsRouted: the proxy joins the network of an app's first
// release once it is the current one, before its routes are written.
func TestFirstDeployIsRouted(t *testing.T) {
	defer func(stable, window, tick time.Duration) { stableFor, startWindow, stableTick = stable, window, tick }(stableFor, startWindow, stableTick)
	stableFor, startWindow, stableTick = time.Millisecond, time.Second, time.Millisecond
	a := newApps(t.TempDir())
	if err := writeState(a.appFile("shop"), App{Project: "shop"}); err != nil {
		t.Fatal(err)
	}
	dir := a.releaseDir("shop", 1)
	detected := protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	saveJSON(filepath.Join(dir, "compose.json"), map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}})
	writeRelease(t, dir, releaseJSON{Detected: detected})
	calls := filepath.Join(t.TempDir(), "calls")
	fakeCommand(t, "docker", `echo "$*" >> `+calls+`
case "$*" in
*" ps "*) echo c0ffee ;;
"inspect -f {{.RestartCount}}"*) echo 0 ;;
"inspect -f"*) echo `+proxyNetwork+` ;;
"network ls --format"*) printf '%s\n' `+proxyNetwork+` shop_default ;;
esac
`)
	release := &release{start: protocol.DeployStart{App: "shop", Number: 1}, dir: dir, composeJSON: filepath.Join(dir, "compose.json"), detected: detected, logf: t.Logf}
	if err := a.startRelease(t.Context(), release); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(readCalls(t, calls), "network connect shop_default "+proxyName) {
		t.Errorf("the proxy did not join shop's network: %v", readCalls(t, calls))
	}
	if !exists(a.routesFile("shop")) {
		t.Error("no routes")
	}
}

// TestCheckDocker: moin needs Docker 28 or newer.
func TestCheckDocker(t *testing.T) {
	for version, ok := range map[string]bool{"29.1.2": true, "28.0.0": true, "27.5.1": false, "": false} {
		fakeCommand(t, "docker", "echo "+version+"\n")
		if err := checkDocker(t.Context()); (err == nil) != ok {
			t.Errorf("Docker %q: %v", version, err)
		}
	}
}

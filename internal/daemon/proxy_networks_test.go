package daemon

import (
	"fmt"
	"os"
	"path/filepath"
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

// fakeDocker answers the docker commands of the proxy's networks with
// answers, by the start of their arguments, and writes down every call.
func fakeDocker(t *testing.T, answers map[string]string) string {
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
	calls := fakeDocker(t, map[string]string{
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
	calls = fakeDocker(t, map[string]string{"inspect": "x; exit 1"})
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
	calls := fakeDocker(t, map[string]string{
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
	calls := fakeDocker(t, map[string]string{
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

// TestStartStepsTheProxyOffForTheUp: compose makes a network anew when its
// settings changed, and Docker removes none the proxy is still on. The
// proxy leaves the app's networks for the up and joins them after.
func TestStartStepsTheProxyOffForTheUp(t *testing.T) {
	defer func(stable, window time.Duration) { stableFor, startWindow = stable, window }(stableFor, startWindow)
	stableFor, startWindow = time.Millisecond, 10*time.Millisecond
	a := newApps(t.TempDir())
	liveApp(t, a, "shop")
	calls := fakeDocker(t, map[string]string{
		"network ls --filter label=com.docker.compose.project=shop": "shop_default",
		"inspect -f":          proxyNetwork,
		"network ls --format": proxyNetwork + " shop_default",
	})
	_ = a.start(t.Context(), "shop", a.composeJSON("shop"), protocol.Detected{Service: "web"}, false, t.Logf)
	order := []string{}
	for _, call := range readCalls(t, calls) {
		switch {
		case strings.HasPrefix(call, "network disconnect"), strings.HasPrefix(call, "network connect"):
			order = append(order, call)
		case strings.Contains(call, " up -d "):
			order = append(order, "up")
		}
	}
	want := []string{"network disconnect shop_default " + proxyName, "up", "network connect shop_default " + proxyName}
	if strings.Join(order, "\n") != strings.Join(want, "\n") {
		t.Errorf("order:\n%s\nwant:\n%s", strings.Join(order, "\n"), strings.Join(want, "\n"))
	}
}

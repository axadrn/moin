package daemon

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/protocol"
)

// TestNetworkNames: a network has a name like an app's, and none Docker
// or moin use. None has _, so none is a network compose named.
func TestNetworkNames(t *testing.T) {
	for _, name := range []string{"shop", "shop-2", "a"} {
		if err := checkNetworkName(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"", "default", "bridge", "host", "none", proxyNetwork, "shop_default", "Shop", "-shop", "shop.db"} {
		if checkNetworkName(name) == nil {
			t.Errorf("%q is taken as a network name", name)
		}
	}
}

// onNetworks writes the networks of an app into its app.json.
func onNetworks(t *testing.T, a *apps, app string, lines ...Network) {
	t.Helper()
	if err := a.change(app, func(state *App) error {
		state.Networks = lines
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// withServices gives an app's live release these services.
func withServices(t *testing.T, a *apps, app string, services ...string) {
	t.Helper()
	config := map[string]any{}
	for _, service := range services {
		config[service] = map[string]any{"image": app + ":1"}
	}
	saveJSON(filepath.Join(a.releaseDir(app, 1), "compose.json"), map[string]any{"services": config})
}

// TestAddNetworkRefuses: what AddNetworkHere stops at before the app
// starts again, with app.json as it was.
func TestAddNetworkRefuses(t *testing.T) {
	a := newApps(t.TempDir())
	for _, app := range []string{"shop-api", "shop-api-db", "shop", "web"} {
		liveApp(t, a, app)
	}
	withServices(t, a, "shop-api", "web", "db", "worker-1")
	withServices(t, a, "shop", "web", "api-db")
	onNetworks(t, a, "shop-api", Network{Name: "shop", Service: "db"})
	for _, test := range []struct{ app, name, service, says string }{
		{"shop-api", "default", "", "a network of Docker or moin"},
		{"shop-api", "shop_default", "", "not a network name"},
		{"shop-api", "shop", "cache", "has no service cache, only db, web, worker-1"},
		{"shop-api", "shop", "db", "is on shop already, as shop-api-db"},
		{"shop-api", "shop", "worker-1", "ends like the name of a container"},
		{"shop-api-db", "shop", "", "db of shop-api answers to shop-api-db on shop already"},
		{"shop", "shop", "api-db", "answers to shop-api-db on shop already"},
		{"gone", "shop", "", "no such app"},
	} {
		_, err := AddNetworkHere(t.Context(), filepath.Dir(a.dir), test.app, test.name, test.service, io.Discard)
		if err == nil || !strings.Contains(err.Error(), test.says) {
			t.Errorf("%s on %s, service %q: %v, want %q", test.app, test.name, test.service, err, test.says)
		}
	}
	if lines := a.networkList("shop-api"); !slices.Equal(lines, []Network{{Name: "shop", Service: "db"}}) {
		t.Errorf("app.json changed: %v", lines)
	}
	if lines := a.networkList("shop"); len(lines) > 0 {
		t.Errorf("app.json changed: %v", lines)
	}
	// The main service named is the main service: shop-api-db and shop-api
	// would both be shop-api-db on shop.
	if service, err := a.networkService("shop-api", "web"); service != "" || err != nil {
		t.Errorf("the main service by its name: %q, %v", service, err)
	}
}

// TestRemoveNetworkRefuses: rm takes off only what is on.
func TestRemoveNetworkRefuses(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "shop-api")
	onNetworks(t, a, "shop-api", Network{Name: "shop"})
	_, err := RemoveNetworkHere(t.Context(), filepath.Dir(a.dir), "shop-api", "other", "", io.Discard)
	if err == nil || !strings.Contains(err.Error(), "shop-api is not on other as shop-api") {
		t.Errorf("err = %v", err)
	}
	if lines := a.networkList("shop-api"); len(lines) != 1 {
		t.Errorf("app.json changed: %v", lines)
	}
}

// TestNetworksHere lists each network with its apps and the names they
// answer to, stopped apps too.
func TestNetworksHere(t *testing.T) {
	a := newApps(t.TempDir())
	for _, app := range []string{"shop-api", "shop-db", "blog"} {
		liveApp(t, a, app)
	}
	onNetworks(t, a, "shop-api", Network{Name: "shop"}, Network{Name: "shop", Service: "worker"})
	onNetworks(t, a, "shop-db", Network{Name: "shop"}, Network{Name: "admin"})
	if err := a.change("shop-db", func(state *App) error { state.Stopped = true; return nil }); err != nil {
		t.Fatal(err)
	}
	list, err := NetworksHere(filepath.Dir(a.dir))
	if err != nil {
		t.Fatal(err)
	}
	want := []NetworkApps{
		{Name: "admin", Apps: []NetworkApp{{App: "shop-db", Service: "web", Answers: "shop-db"}}},
		{Name: "shop", Apps: []NetworkApp{
			{App: "shop-api", Service: "web", Answers: "shop-api"},
			{App: "shop-api", Service: "worker", Answers: "shop-api-worker"},
			{App: "shop-db", Service: "web", Answers: "shop-db"},
		}},
	}
	if !slices.EqualFunc(list, want, func(x, y NetworkApps) bool { return x.Name == y.Name && slices.Equal(x.Apps, y.Apps) }) {
		t.Errorf("list = %+v\nwant %+v", list, want)
	}
}

// TestJoinNetworks: each container joins the networks of its service,
// under its app's name there, made when missing, and leaves those of
// moin's it is no longer on. The app's own networks stay.
func TestJoinNetworks(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "shop-api")
	onNetworks(t, a, "shop-api", Network{Name: "shop"}, Network{Name: "new"}, Network{Name: "shop", Service: "worker"})
	calls := fakeNetworkDocker(t, map[string]string{
		"network ls --filter label=" + labelNetwork: "shop old",
		"network ls --format":                       "bridge shop old shop-api_default",
		"ps -a":                                     "'shop-api-web-1 web shop-api_default,old' 'shop-api-worker-1 worker shop-api_default,shop' 'shop-api-db-1 db shop-api_default'",
	})
	if err := a.joinNetworks(t.Context(), "shop-api", "web"); err != nil {
		t.Fatal(err)
	}
	changes := []string{}
	for _, call := range readCalls(t, calls) {
		if strings.HasPrefix(call, "network connect") || strings.HasPrefix(call, "network disconnect") || strings.HasPrefix(call, "network create") {
			changes = append(changes, call)
		}
	}
	slices.Sort(changes)
	want := []string{
		"network connect --alias shop-api new shop-api-web-1",
		"network connect --alias shop-api shop shop-api-web-1",
		"network create --label " + labelNetwork + "=true new",
		"network disconnect old shop-api-web-1",
	}
	if !slices.Equal(changes, want) {
		t.Errorf("changes:\n%s\nwant:\n%s", strings.Join(changes, "\n"), strings.Join(want, "\n"))
	}

	// A network of that name moin did not make stops it.
	fakeNetworkDocker(t, map[string]string{
		"network ls --format": "new",
		"ps -a":               "'shop-api-web-1 web shop-api_default'",
	})
	if err := a.joinNetworks(t.Context(), "shop-api", "web"); err == nil || !strings.Contains(err.Error(), "did not make") {
		t.Errorf("err = %v", err)
	}
}

// TestPruneNetworks: a network goes with its last app, stopped apps
// count, and Docker's own and the apps' networks stay.
func TestPruneNetworks(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "shop-api")
	liveApp(t, a, "shop-db")
	onNetworks(t, a, "shop-db", Network{Name: "shop"})
	if err := a.change("shop-db", func(state *App) error { state.Stopped = true; return nil }); err != nil {
		t.Fatal(err)
	}
	calls := fakeNetworkDocker(t, map[string]string{"network ls --filter label=" + labelNetwork: "shop left"})
	if gone := a.pruneNetworks(t.Context()); !slices.Equal(gone, []string{"left"}) {
		t.Errorf("says gone %v, want left", gone)
	}
	removed := []string{}
	for _, call := range readCalls(t, calls) {
		if strings.HasPrefix(call, "network rm") {
			removed = append(removed, call)
		}
	}
	if !slices.Equal(removed, []string{"network rm left"}) {
		t.Errorf("removed %v, want only left", removed)
	}
}

// TestUpAppJoinsBeforeTheStart: an app on a network has compose make its
// containers, joins them, and only then starts them, made anew once.
func TestUpAppJoinsBeforeTheStart(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "shop-api")
	onNetworks(t, a, "shop-api", Network{Name: "shop"})
	calls := fakeNetworkDocker(t, map[string]string{
		"network ls --filter label=" + labelNetwork: "shop",
		"ps -a": "'shop-api-web-1 web shop-api_default'",
	})
	if err := a.upApp(t.Context(), "shop-api", a.composeJSON("shop-api"), a.live("shop-api"), t.Logf, "up", "-d", "--remove-orphans", "--force-recreate"); err != nil {
		t.Fatal(err)
	}
	order := []string{}
	for _, call := range readCalls(t, calls) {
		switch {
		case strings.Contains(call, " up "):
			order = append(order, call[strings.Index(call, " up ")+1:])
		case strings.HasPrefix(call, "network connect"):
			order = append(order, call)
		}
	}
	want := []string{
		"up --no-start --remove-orphans --force-recreate",
		"network connect --alias shop-api shop shop-api-web-1",
		"up -d --remove-orphans",
	}
	if !slices.Equal(order, want) {
		t.Errorf("order:\n%s\nwant:\n%s", strings.Join(order, "\n"), strings.Join(want, "\n"))
	}
}

// TestCheckNetworks: a deploy keeps a service of the app's networks, and
// gives it no hostname but its name there.
func TestCheckNetworks(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "shop-api")
	onNetworks(t, a, "shop-api", Network{Name: "shop", Service: "db"})
	for _, test := range []struct {
		hostname, says string
		gone           bool
	}{
		{"", "", false},
		{"shop-api-db", "", false},
		{"shop-api", "its hostname shop-api would be a name on the network shop", false},
		{"", "the service db, which the compose file no longer has", true},
	} {
		db := map[string]any{"image": "postgres:17"}
		if test.hostname != "" {
			db["hostname"] = test.hostname
		}
		services := map[string]any{"web": map[string]any{"image": "web"}, "db": db}
		if test.gone {
			delete(services, "db")
		}
		release := &release{start: protocol.DeployStart{App: "shop-api"}, config: map[string]any{"services": services}, detected: protocol.Detected{Service: "web"}}
		err := a.checkNetworks(release)
		if test.says == "" && err != nil || test.says != "" && (err == nil || !strings.Contains(err.Error(), test.says)) {
			t.Errorf("hostname %q, gone %v: %v, want %q", test.hostname, test.gone, err, test.says)
		}
	}
}

// TestRemoveLeavesTheNetworks: apps rm takes the app off its networks,
// and one no app is on goes.
func TestRemoveLeavesTheNetworks(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "shop-api")
	onNetworks(t, a, "shop-api", Network{Name: "shop"})
	calls := fakeNetworkDocker(t, map[string]string{"network ls --filter label=" + labelNetwork: "shop"})
	if err := a.remove(t.Context(), "shop-api"); err != nil {
		t.Fatal(err)
	}
	if got := readCalls(t, calls); got[len(got)-1] != "network rm shop" {
		t.Errorf("calls: %v", got)
	}
	if body, _ := os.ReadFile(a.appFile("shop-api")); strings.Contains(string(body), "shop\"") {
		t.Errorf("app.json: %s", body)
	}
}

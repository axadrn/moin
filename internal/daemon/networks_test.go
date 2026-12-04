package daemon

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/protocol"
)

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

// fakeContainers is a docker of one container per app, <app>-web-1 of
// the service web on <app>_default and on the networks of on, and the
// networks of moin's ours. Calls that match fail fail. It returns the
// log of the calls.
func fakeContainers(t *testing.T, ours, on, fail string) string {
	t.Helper()
	calls := filepath.Join(t.TempDir(), "calls")
	if fail == "" {
		fail = "never"
	}
	fakeCommand(t, "docker", `echo "$*" >> `+calls+`
case "$*" in
`+fail+`) exit 1 ;;
"network ls --filter label=`+labelNetwork+`"*) printf '%s\n' `+ours+` ;;
"ps -a --filter label=com.docker.compose.project="*) echo "${4#label=com.docker.compose.project=}-web-1 web" ;;
"inspect -f"*) echo "${4%-web-1}_default= `+on+`" ;;
esac
`)
	return calls
}

// changes are the calls that change networks.
func changes(t *testing.T, calls string) []string {
	t.Helper()
	list := []string{}
	for _, call := range readCalls(t, calls) {
		for _, verb := range []string{"network create", "network rm", "network connect", "network disconnect"} {
			if strings.HasPrefix(call, verb) {
				list = append(list, call)
			}
		}
	}
	return list
}

// TestAddNetworkRefuses: what ChangeNetworkHere stops at, with app.json and
// Docker as they were.
func TestAddNetworkRefuses(t *testing.T) {
	a := newApps(t.TempDir())
	for _, app := range []string{"shop-api", "shop-api-db", "shop", "web"} {
		liveApp(t, a, app)
	}
	withServices(t, a, "shop-api", "web", "db", "worker-1")
	withServices(t, a, "shop", "web", "api-db")
	onNetworks(t, a, "shop-api", Network{Name: "shop", Service: "db"})
	calls := fakeContainers(t, "shop", "", `"network create"*`)
	for _, test := range []struct{ app, name, service, says string }{
		{"shop-api", proxyNetwork, "", "the proxy's network"},
		{"shop-api", "shop_default", "", "not a network name"},
		{"shop-api", "Shop", "", "not a network name"},
		{"shop-api", "shop", "cache", "has no service cache, only db, web, worker-1"},
		{"shop-api", "shop", "db", "shop-api answers to shop-api-db on shop already"},
		{"shop-api", "shop", "worker-1", "ends like the name of a container"},
		{"shop-api-db", "shop", "", "shop-api answers to shop-api-db on shop already"},
		{"shop", "shop", "api-db", "shop-api answers to shop-api-db on shop already"},
		{"gone", "shop", "", "no such app"},
		// A network moin cannot make, like one of Docker's own.
		{"web", "bridge", "", "make the network bridge"},
	} {
		_, err := ChangeNetworkHere(t.Context(), filepath.Dir(a.dir), true, test.app, test.name, test.service)
		if err == nil || !strings.Contains(err.Error(), test.says) {
			t.Errorf("%s on %s, service %q: %v, want %q", test.app, test.name, test.service, err, test.says)
		}
	}
	if lines := a.networkList("shop-api"); !slices.Equal(lines, []Network{{Name: "shop", Service: "db"}}) {
		t.Errorf("app.json changed: %v", lines)
	}
	for _, app := range []string{"shop", "web", "shop-api-db"} {
		if lines := a.networkList(app); len(lines) > 0 {
			t.Errorf("app.json of %s changed: %v", app, lines)
		}
	}
	if got := changes(t, calls); !slices.Equal(got, []string{"network create --label " + labelNetwork + "=true bridge"}) {
		t.Errorf("changes: %v", got)
	}
}

// TestAddNetwork: the first app makes the network and joins it right
// away, the next joins it, and nothing restarts. A container that cannot
// join puts it all back.
func TestAddNetwork(t *testing.T) {
	a := newApps(t.TempDir())
	dir := filepath.Dir(a.dir)
	liveApp(t, a, "shop-api")
	liveApp(t, a, "shop-db")
	calls := fakeContainers(t, "", "", "")
	change, err := ChangeNetworkHere(t.Context(), dir, true, "shop-api", "shop", "web")
	if err != nil {
		t.Fatal(err)
	}
	if change != (NetworkChange{Service: "web", Answers: "shop-api", Made: true}) {
		t.Errorf("change = %+v", change)
	}
	want := []string{"network create --label " + labelNetwork + "=true shop", "network connect --alias shop-api shop shop-api-web-1"}
	if got := changes(t, calls); !slices.Equal(got, want) {
		t.Errorf("changes %v, want %v", got, want)
	}
	if got := readCalls(t, calls); slices.ContainsFunc(got, func(call string) bool { return strings.HasPrefix(call, "compose") }) {
		t.Errorf("it restarted: %v", got)
	}

	calls = fakeContainers(t, "shop", "", "")
	if change, err := ChangeNetworkHere(t.Context(), dir, true, "shop-db", "shop", ""); err != nil || change.Made {
		t.Errorf("the second app: %+v, %v", change, err)
	}
	if got := changes(t, calls); !slices.Equal(got, []string{"network connect --alias shop-db shop shop-db-web-1"}) {
		t.Errorf("changes: %v", got)
	}

	liveApp(t, a, "blog")
	calls = fakeContainers(t, "shop", "", `"network connect"*`)
	if _, err := ChangeNetworkHere(t.Context(), dir, true, "blog", "other", ""); err == nil || !strings.Contains(err.Error(), "nothing changed") {
		t.Errorf("err = %v", err)
	}
	if lines := a.networkList("blog"); len(lines) > 0 {
		t.Errorf("app.json kept %v", lines)
	}
	if got := changes(t, calls); !slices.Contains(got, "network rm other") {
		t.Errorf("the network it made stays: %v", got)
	}
}

// TestRemoveNetwork: an app leaves right away. The network stays while an
// app is on it, stopped ones too, and goes with the last.
func TestRemoveNetwork(t *testing.T) {
	a := newApps(t.TempDir())
	dir := filepath.Dir(a.dir)
	liveApp(t, a, "shop-api")
	liveApp(t, a, "shop-db")
	onNetworks(t, a, "shop-api", Network{Name: "shop"})
	onNetworks(t, a, "shop-db", Network{Name: "shop"})
	if err := a.change("shop-db", func(state *App) error { state.Stopped = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := ChangeNetworkHere(t.Context(), dir, false, "shop-api", "other", ""); err == nil || !strings.Contains(err.Error(), "shop-api is not on other as shop-api") {
		t.Errorf("err = %v", err)
	}
	calls := fakeContainers(t, "shop", "shop=shop-api", "")
	change, err := ChangeNetworkHere(t.Context(), dir, false, "shop-api", "shop", "")
	if err != nil || change.Gone {
		t.Errorf("not the last: %+v, %v", change, err)
	}
	if got := changes(t, calls); !slices.Equal(got, []string{"network disconnect shop shop-api-web-1"}) {
		t.Errorf("changes: %v", got)
	}
	calls = fakeContainers(t, "shop", "shop=shop-db", "")
	change, err = ChangeNetworkHere(t.Context(), dir, false, "shop-db", "shop", "")
	if err != nil || !change.Gone || !change.Stopped {
		t.Errorf("the last: %+v, %v", change, err)
	}
	if got := changes(t, calls); !slices.Equal(got, []string{"network disconnect shop shop-db-web-1", "network rm shop"}) {
		t.Errorf("changes: %v", got)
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

// TestJoinNetworks: a container joins the networks of its service under
// its app's name there, connects again when it is on one under another
// name, and leaves those of moin's it is no longer on. The app's own
// networks stay.
func TestJoinNetworks(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "shop-api")
	onNetworks(t, a, "shop-api", Network{Name: "shop"}, Network{Name: "admin"}, Network{Name: "new"}, Network{Name: "jobs", Service: "worker"})
	calls := fakeContainers(t, "'shop admin new old jobs'", "shop=shop-api admin=db old=shop-api", "")
	if err := a.joinLocked(t.Context(), "shop-api", "web"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"network disconnect admin shop-api-web-1",
		"network disconnect old shop-api-web-1",
		"network connect --alias shop-api admin shop-api-web-1",
		"network connect --alias shop-api new shop-api-web-1",
	}
	if got := changes(t, calls); !slices.Equal(got, want) {
		t.Errorf("changes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestUpAppJoinsBeforeTheStart: an app on a network has compose make its
// containers, joins them, and only then starts them, made anew once.
func TestUpAppJoinsBeforeTheStart(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "shop-api")
	onNetworks(t, a, "shop-api", Network{Name: "shop"})
	calls := fakeContainers(t, "shop", "", "")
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
// gives it no hostname or container_name but its name there.
func TestCheckNetworks(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "shop-api")
	onNetworks(t, a, "shop-api", Network{Name: "shop", Service: "db"})
	for _, test := range []struct {
		key, value, says string
		gone             bool
	}{
		{"", "", "", false},
		{"hostname", "shop-api-db", "", false},
		{"hostname", "shop-api", "its hostname shop-api would be a name on the network shop", false},
		{"container_name", "shop-db", "its container_name shop-db would be a name on the network shop", false},
		{"", "", "the service db, which the compose file no longer has", true},
	} {
		db := map[string]any{"image": "postgres:17"}
		if test.key != "" {
			db[test.key] = test.value
		}
		services := map[string]any{"web": map[string]any{"image": "web"}, "db": db}
		if test.gone {
			delete(services, "db")
		}
		release := &release{start: protocol.DeployStart{App: "shop-api"}, config: map[string]any{"services": services}, detected: protocol.Detected{Service: "web"}}
		err := a.checkNetworks(release)
		if test.says == "" && err != nil || test.says != "" && (err == nil || !strings.Contains(err.Error(), test.says)) {
			t.Errorf("%s %q, gone %v: %v, want %q", test.key, test.value, test.gone, err, test.says)
		}
	}
}

// TestRemoveLeavesTheNetworks: apps rm takes the app off its networks,
// and names the one no app is on any more, which goes. Others stay.
func TestRemoveLeavesTheNetworks(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "shop-api")
	liveApp(t, a, "shop-db")
	onNetworks(t, a, "shop-api", Network{Name: "shop"}, Network{Name: "admin"})
	onNetworks(t, a, "shop-db", Network{Name: "shop"})
	calls := fakeContainers(t, "'shop admin unused'", "", "")
	gone, err := a.remove(t.Context(), "shop-api")
	if err != nil || !slices.Equal(gone, []string{"admin"}) {
		t.Errorf("gone %v, %v", gone, err)
	}
	if got := changes(t, calls); !slices.Equal(got, []string{"network rm admin"}) {
		t.Errorf("changes: %v", got)
	}
	if lines := a.networkList("shop-api"); len(lines) > 0 {
		t.Errorf("app.json: %v", lines)
	}
}

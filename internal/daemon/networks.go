package daemon

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
)

// A network of moin's connects apps on one server, like shop for
// shop-api and shop-db. It is a setting of the app, like its domains, in
// its app.json: never a line of its compose file. Each service on it
// answers there to its app's name only: the main one as shop-api, another
// as shop-api-db. compose would also give it its service's name there,
// and web or db of one app would answer for another's, so compose never
// sees these networks: moin connects each container itself, after compose
// made it and before it starts (upApp). moin makes a network when its
// first app joins and removes it when its last leaves. The proxy never
// joins one.

// Network is a network of moin's the app is on, and its service there,
// "" for the main one.
type Network struct {
	Name    string `json:"name"`
	Service string `json:"service,omitempty"`
}

// NetworkApps is one network of moin's on this server and the apps on it.
type NetworkApps struct {
	Name string       `json:"name"`
	Apps []NetworkApp `json:"apps"`
}

// NetworkApp is one service of an app on a network, and the name it
// answers to there.
type NetworkApp struct {
	App     string `json:"app"`
	Service string `json:"service"`
	Answers string `json:"answers"`
}

// NetworkChange is what `networks add` or `networks rm` did: the
// service that joined or left a network, the name it answers to there,
// and whether moin made the network for it or removed it after it.
type NetworkChange struct {
	Service string `json:"service"`
	Answers string `json:"answers"`
	Made    bool   `json:"made,omitempty"`
	Gone    bool   `json:"gone,omitempty"`
}

// labelNetwork marks a Docker network moin made for apps.
const labelNetwork = ourName + ".network"

// reservedNetworks are names Docker or moin use for networks of their own.
var reservedNetworks = []string{"default", "bridge", "host", "none", proxyNetwork}

// checkNetworkName fails for a name a network of moin's cannot have. Like
// an app's name, it has no _, so it never is a network compose names
// <project>_<key>.
func checkNetworkName(name string) error {
	if err := checkAppName(name); err != nil {
		return fmt.Errorf("%q is not a network name: lowercase letters, digits and dashes", name)
	}
	if slices.Contains(reservedNetworks, name) {
		return fmt.Errorf("%s is a network of Docker or %s: pick another name", name, ourName)
	}
	return nil
}

// answersTo is the name a service of the app answers to on a network: the
// app's name for the main one, app-service for another.
func answersTo(app string, line Network) string {
	if line.Service == "" {
		return app
	}
	return app + "-" + line.Service
}

// networkList are the networks of moin's the app is on.
func (a *apps) networkList(app string) []Network {
	state, _ := a.load(app)
	return append([]Network{}, state.Networks...)
}

// NetworksHere lists the networks of moin's on this server, each with its
// apps, stopped ones too.
func NetworksHere(dir string) ([]NetworkApps, error) {
	a := newApps(dir)
	list := []NetworkApps{}
	for _, app := range a.names() {
		main := a.live(app).Service
		for _, line := range a.networkList(app) {
			i := slices.IndexFunc(list, func(each NetworkApps) bool { return each.Name == line.Name })
			if i < 0 {
				list = append(list, NetworkApps{Name: line.Name})
				i = len(list) - 1
			}
			list[i].Apps = append(list[i].Apps, NetworkApp{App: app, Service: serviceOf(line.Service, main), Answers: answersTo(app, line)})
		}
	}
	slices.SortFunc(list, func(x, y NetworkApps) int { return strings.Compare(x.Name, y.Name) })
	return list, nil
}

// serviceOf is the service of a network line: its own, or main for "".
func serviceOf(service, main string) string {
	if service == "" {
		return main
	}
	return service
}

// AddNetworkHere puts a service of the app on a network of moin's, the
// main one for "", and starts the app with it, without a build. When that
// fails, the app leaves the network again.
func AddNetworkHere(ctx context.Context, dir, app, name, service string, out io.Writer) (Result, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Result{}, err
	}
	if err := checkNetworkName(name); err != nil {
		return Result{}, err
	}
	service, err := a.networkService(app, service)
	if err != nil {
		return Result{}, err
	}
	line := Network{Name: name, Service: service}
	answers := answersTo(app, line)
	if len(answers) > 63 {
		return Result{}, fmt.Errorf("%s is longer than a name may be on a network, 63 letters: pick a shorter service name", answers)
	}
	// Docker names each container like <app>-<service>-1, on every
	// network it is on.
	if containerLike.MatchString(answers) {
		return Result{}, fmt.Errorf("%s ends like the name of a container, so it cannot be a name on a network", answers)
	}
	for _, other := range a.names() {
		for _, have := range a.networkList(other) {
			if have.Name == name && other != app && answersTo(other, have) == answers {
				return Result{}, fmt.Errorf("%s of %s answers to %s on %s already", serviceOf(have.Service, "the main service"), other, answers, name)
			}
		}
	}
	err = a.changeNetworks(app, func(lines []Network) ([]Network, error) {
		if slices.Contains(lines, line) {
			return nil, fmt.Errorf("%s is on %s already, as %s", app, name, answers)
		}
		return append(lines, line), nil
	})
	if err != nil {
		return Result{}, err
	}
	ours, err := a.ourNetworks(ctx)
	if err != nil {
		return Result{}, err
	}
	result, err := a.deployHere(ctx, a.newStart(app), out)
	if err != nil {
		_ = a.changeNetworks(app, func(lines []Network) ([]Network, error) {
			return slices.DeleteFunc(lines, func(each Network) bool { return each == line }), nil
		})
		a.pruneNetworks(ctx)
		return result, err
	}
	result.Network = &NetworkChange{Service: serviceOf(service, a.live(app).Service), Answers: answers, Made: !slices.Contains(ours, name)}
	return result, nil
}

// RemoveNetworkHere takes a service of the app off a network of moin's,
// the main one for "", and starts the app without it. A network no app is
// on any more goes. When the start fails, the app stays on it.
func RemoveNetworkHere(ctx context.Context, dir, app, name, service string, out io.Writer) (Result, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Result{}, err
	}
	service, err := a.networkService(app, service)
	if err != nil {
		return Result{}, err
	}
	line := Network{Name: name, Service: service}
	err = a.changeNetworks(app, func(lines []Network) ([]Network, error) {
		if !slices.Contains(lines, line) {
			return nil, fmt.Errorf("%s is not on %s as %s", app, name, answersTo(app, line))
		}
		return slices.DeleteFunc(lines, func(each Network) bool { return each == line }), nil
	})
	if err != nil {
		return Result{}, err
	}
	result, err := a.deployHere(ctx, a.newStart(app), out)
	if err != nil {
		_ = a.changeNetworks(app, func(lines []Network) ([]Network, error) { return append(lines, line), nil })
		return result, err
	}
	gone := a.pruneNetworks(ctx)
	result.Network = &NetworkChange{Service: serviceOf(service, a.live(app).Service), Answers: answersTo(app, line), Gone: slices.Contains(gone, name)}
	return result, nil
}

// networkService is the service of a network line: "" for the main one,
// also when it is named, else one the app's live compose file has.
func (a *apps) networkService(app, service string) (string, error) {
	if service == "" || service == a.live(app).Service {
		return "", nil
	}
	services := a.services(app)
	if !slices.Contains(services, service) {
		return "", fmt.Errorf("%s has no service %s, only %s", app, service, strings.Join(services, ", "))
	}
	return service, nil
}

// changeNetworks changes the networks in the app's app.json, under the
// app's lock.
func (a *apps) changeNetworks(app string, edit func([]Network) ([]Network, error)) error {
	defer a.lock(app)()
	return a.change(app, func(state *App) error {
		lines, err := edit(state.Networks)
		state.Networks = lines
		return err
	})
}

// checkNetworks fails for a release whose compose file lacks a service
// of the app's networks, or gives one a hostname of its own: Docker names
// a container by its hostname too, on every network it is on.
func (a *apps) checkNetworks(release *release) error {
	app := release.start.App
	services, _ := release.config["services"].(map[string]any)
	for _, line := range a.networkList(app) {
		name := serviceOf(line.Service, release.detected.Service)
		service, ok := services[name].(map[string]any)
		if !ok {
			return fmt.Errorf("%s is on the network %s with the service %s, which the compose file no longer has: %s", app, line.Name, name, appCommand(app, "networks", "rm", line.Name, "--service", name))
		}
		if hostname, _ := service["hostname"].(string); hostname != "" && hostname != answersTo(app, line) {
			return fmt.Errorf("service %s: its hostname %s would be a name on the network %s too: leave it out", name, hostname, line.Name)
		}
	}
	return nil
}

// networksLockFile keeps joinNetworks and pruneNetworks in a row, across
// the daemon and every command over SSH: no network goes while an app
// joins it. An app name never starts with a dot.
func (a *apps) networksLockFile() string { return a.lockFile(".networks") }

// joinNetworks puts each container of the app on the networks of moin's
// its service is on, under the name it answers to there, and takes it off
// the others of moin's. It makes a network that is not there yet. main is
// the main service of the compose file the containers run.
func (a *apps) joinNetworks(ctx context.Context, app, main string) error {
	lines := a.networkList(app)
	if len(lines) > 0 {
		unlock, err := fileLock(a.networksLockFile())
		if err != nil {
			return err
		}
		defer unlock()
	}
	ours, err := a.ourNetworks(ctx)
	if err != nil || len(lines) == 0 && len(ours) == 0 {
		return err
	}
	containers, err := a.output(ctx, "docker", "ps", "-a",
		"--filter", "label=com.docker.compose.project="+a.projectOf(app),
		"--filter", "label=com.docker.compose.oneoff=False",
		"--format", `{{.Names}} {{.Label "com.docker.compose.service"}} {{.Networks}}`)
	if err != nil {
		return err
	}
	for _, row := range strings.Split(strings.TrimSpace(containers), "\n") {
		fields := strings.Fields(row)
		if len(fields) < 2 {
			continue
		}
		container, service, on := fields[0], fields[1], []string{}
		if len(fields) > 2 {
			on = strings.Split(fields[2], ",")
		}
		want := map[string]string{}
		for _, line := range lines {
			if serviceOf(line.Service, main) == service {
				want[line.Name] = answersTo(app, line)
			}
		}
		for _, name := range on {
			if slices.Contains(ours, name) && want[name] == "" {
				if _, err := a.output(ctx, "docker", "network", "disconnect", name, container); err != nil {
					return err
				}
			}
		}
		for name, answers := range want {
			if slices.Contains(on, name) {
				continue
			}
			if !slices.Contains(ours, name) {
				if err := a.makeNetwork(ctx, name); err != nil {
					return err
				}
				ours = append(ours, name)
			}
			if _, err := a.output(ctx, "docker", "network", "connect", "--alias", answers, name, container); err != nil {
				return err
			}
		}
	}
	return nil
}

// ourNetworks are the names of the networks of moin's on this server.
func (a *apps) ourNetworks(ctx context.Context) ([]string, error) {
	names, err := a.output(ctx, "docker", "network", "ls", "--filter", "label="+labelNetwork, "--format", "{{.Name}}")
	return strings.Fields(names), err
}

// makeNetwork makes a network of moin's. A network of that name moin did
// not make stops it.
func (a *apps) makeNetwork(ctx context.Context, name string) error {
	all, err := a.output(ctx, "docker", "network", "ls", "--format", "{{.Name}}")
	if err != nil {
		return err
	}
	if slices.Contains(strings.Fields(all), name) {
		return fmt.Errorf("a network %s that %s did not make is on this server: pick another name", name, ourName)
	}
	_, err = a.output(ctx, "docker", "network", "create", "--label", labelNetwork+"=true", name)
	return err
}

// pruneNetworks removes each network of moin's no app is on any more,
// stopped apps too, and names those it removed. Docker removes none a
// container is still on.
func (a *apps) pruneNetworks(ctx context.Context) []string {
	unlock, err := fileLock(a.networksLockFile())
	if err != nil {
		return nil
	}
	defer unlock()
	ours, err := a.ourNetworks(ctx)
	if err != nil {
		return nil
	}
	used := map[string]bool{}
	for _, app := range a.names() {
		for _, line := range a.networkList(app) {
			used[line.Name] = true
		}
	}
	var gone []string
	for _, name := range ours {
		if !used[name] {
			if _, err := a.output(ctx, "docker", "network", "rm", name); err == nil {
				gone = append(gone, name)
			}
		}
	}
	return gone
}

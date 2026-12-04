package daemon

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// A network of moin's connects apps on one server, like shop for
// shop-api and shop-db. It is a setting of the app in its app.json, like
// its domains, never a line of its compose file. A service on it answers
// there only to its app's name: the main one as shop-api, another as
// shop-api-db. compose would add the service's own name, and db of one
// app would answer for another's, so compose never sees these networks:
// moin connects the containers itself, on `networks add` right away, and
// on every up before they start (upApp). The proxy never joins one.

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

// NetworkChange is what `networks add` or `networks rm` did: the service
// and its name there, whether moin made the network or removed it, and
// whether the app is stopped.
type NetworkChange struct {
	Service string `json:"service"`
	Answers string `json:"answers"`
	Made    bool   `json:"made,omitempty"`
	Gone    bool   `json:"gone,omitempty"`
	Stopped bool   `json:"stopped,omitempty"`
}

// labelNetwork marks a Docker network moin made for apps.
const labelNetwork = ourName + ".network"

// answersTo is the name a service of the app answers to on a network.
func answersTo(app string, line Network) string {
	if line.Service == "" {
		return app
	}
	return app + "-" + line.Service
}

// serviceOf is the service of a network line: its own, or main for "".
func serviceOf(service, main string) string {
	if service == "" {
		return main
	}
	return service
}

// networkList are the networks of moin's the app is on.
func (a *apps) networkList(app string) []Network {
	state, _ := a.load(app)
	return state.Networks
}

// NetworksHere lists the networks of moin's on this server, each with its
// apps, stopped ones too.
func NetworksHere(dir string) ([]NetworkApps, error) {
	a := newApps(dir)
	list := []NetworkApps{}
	for _, app := range a.names() {
		for _, line := range a.networkList(app) {
			i := slices.IndexFunc(list, func(each NetworkApps) bool { return each.Name == line.Name })
			if i < 0 {
				list = append(list, NetworkApps{Name: line.Name})
				i = len(list) - 1
			}
			list[i].Apps = append(list[i].Apps, NetworkApp{App: app, Service: serviceOf(line.Service, a.live(app).Service), Answers: answersTo(app, line)})
		}
	}
	slices.SortFunc(list, func(x, y NetworkApps) int { return strings.Compare(x.Name, y.Name) })
	return list, nil
}

// ChangeNetworkHere puts a service of the app on a network of moin's with
// add, or takes it off, the main one for "". Its containers connect or
// disconnect right away; nothing restarts. moin makes the network before
// anything else, so one it cannot make changes nothing, and removes it
// with its last app. When a container fails, everything goes back.
func ChangeNetworkHere(ctx context.Context, dir string, add bool, app, name, service string) (NetworkChange, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return NetworkChange{}, err
	}
	main := a.live(app).Service
	if service == main {
		service = ""
	}
	if services := a.services(app); service != "" && !slices.Contains(services, service) {
		return NetworkChange{}, fmt.Errorf("%s has no service %s, only %s", app, service, strings.Join(services, ", "))
	}
	line := Network{Name: name, Service: service}
	change := NetworkChange{Service: serviceOf(service, main), Answers: answersTo(app, line), Stopped: a.stoppedOnPurpose(app)}
	// The app's lock, then the networks', as a deploy takes them.
	defer a.lock(app)()
	unlock, err := fileLock(a.networksLockFile())
	if err != nil {
		return change, err
	}
	defer unlock()
	old := a.networkList(app)
	lines := slices.DeleteFunc(slices.Clone(old), func(each Network) bool { return each == line })
	if add {
		if err := a.checkJoin(app, line); err != nil {
			return change, err
		}
		ours, err := a.ourNetworks(ctx)
		if err != nil {
			return change, err
		}
		if change.Made = !slices.Contains(ours, name); change.Made {
			if _, err := a.output(ctx, "docker", "network", "create", "--label", labelNetwork+"=true", name); err != nil {
				return change, fmt.Errorf("make the network %s: %w", name, err)
			}
		}
		lines = append(lines, line)
	} else if len(lines) == len(old) {
		return change, fmt.Errorf("%s is not on %s as %s", app, name, change.Answers)
	}
	write := func(lines []Network) error {
		return a.change(app, func(state *App) error {
			state.Networks = lines
			return nil
		})
	}
	err = write(lines)
	if err == nil {
		err = a.joinLocked(ctx, app, main)
	}
	if err != nil {
		_ = write(old)
		_ = a.joinLocked(ctx, app, main)
		if change.Made {
			_, _ = a.output(ctx, "docker", "network", "rm", name)
		}
		return change, fmt.Errorf("the containers of %s could not change their networks, so nothing changed: %w", app, err)
	}
	change.Gone = !add && len(a.pruneLocked(ctx, []Network{line})) > 0
	return change, nil
}

// checkJoin fails for a line the app cannot join: a name that is not one
// of a network, the proxy's, one that ends like a container's, which
// Docker names <app>-<service>-1 on every network, or one an app answers
// to there already.
func (a *apps) checkJoin(app string, line Network) error {
	answers := answersTo(app, line)
	switch {
	case checkAppName(line.Name) != nil:
		return fmt.Errorf("%q is not a network name: lowercase letters, digits and dashes", line.Name)
	case line.Name == proxyNetwork:
		return fmt.Errorf("%s is the proxy's network: pick another name", line.Name)
	case containerLike.MatchString(answers):
		return fmt.Errorf("%s ends like the name of a container, so it cannot be a name on a network", answers)
	}
	for _, other := range a.names() {
		for _, have := range a.networkList(other) {
			if have.Name == line.Name && answersTo(other, have) == answers {
				return fmt.Errorf("%s answers to %s on %s already", other, answers, line.Name)
			}
		}
	}
	return nil
}

// checkNetworks fails for a release whose compose file lacks a service
// of the app's networks, or names one itself: Docker names a container by
// its hostname and its container_name too, on every network it is on.
func (a *apps) checkNetworks(release *release) error {
	app := release.start.App
	services, _ := release.config["services"].(map[string]any)
	for _, line := range a.networkList(app) {
		name := serviceOf(line.Service, release.detected.Service)
		service, ok := services[name].(map[string]any)
		if !ok {
			return fmt.Errorf("%s is on the network %s with the service %s, which the compose file no longer has: %s", app, line.Name, name, appCommand(app, "networks", "rm", line.Name, "--service", name))
		}
		for _, key := range []string{"hostname", "container_name"} {
			if value, _ := service[key].(string); value != "" && value != answersTo(app, line) {
				return fmt.Errorf("service %s: its %s %s would be a name on the network %s too: leave it out", name, key, value, line.Name)
			}
		}
	}
	return nil
}

// networksLockFile keeps every change of the networks of moin's in a
// row, across the daemon and every command over SSH. An app name never
// starts with a dot.
func (a *apps) networksLockFile() string { return a.lockFile(".networks") }

// joinLocked puts each container of the app on the networks of moin's its
// service is on, under its name there, and takes it off the others of
// moin's. main is the main service of the containers' compose file. The
// caller holds the networks' lock.
func (a *apps) joinLocked(ctx context.Context, app, main string) error {
	lines := a.networkList(app)
	ours, err := a.ourNetworks(ctx)
	if err != nil || len(lines) == 0 && len(ours) == 0 {
		return err
	}
	containers, err := a.output(ctx, "docker", "ps", "-a",
		"--filter", "label=com.docker.compose.project="+a.projectOf(app),
		"--filter", "label=com.docker.compose.oneoff=False",
		"--format", `{{.Names}} {{.Label "com.docker.compose.service"}}`)
	if err != nil {
		return err
	}
	for _, row := range strings.Split(strings.TrimSpace(containers), "\n") {
		container, service, ok := strings.Cut(row, " ")
		if !ok {
			continue
		}
		// Each network it is on, as name=aliases.
		inspect, err := a.output(ctx, "docker", "inspect", "-f", `{{range $k, $v := .NetworkSettings.Networks}}{{$k}}={{join $v.Aliases ","}} {{end}}`, container)
		if err != nil {
			return err
		}
		on, want := strings.Fields(inspect), []string{}
		for _, line := range lines {
			if serviceOf(line.Service, main) == service {
				want = append(want, line.Name+"="+answersTo(app, line))
			}
		}
		for _, each := range on {
			// On one under another name, it connects again.
			if name, _, _ := strings.Cut(each, "="); slices.Contains(ours, name) && !slices.Contains(want, each) {
				if _, err := a.output(ctx, "docker", "network", "disconnect", name, container); err != nil {
					return err
				}
			}
		}
		for _, each := range want {
			if name, answers, _ := strings.Cut(each, "="); !slices.Contains(on, each) {
				if _, err := a.output(ctx, "docker", "network", "connect", "--alias", answers, name, container); err != nil {
					return err
				}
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

// pruneLocked removes each network of lines no app is on any more,
// stopped apps too, and names those it removed. The caller holds the
// networks' lock.
func (a *apps) pruneLocked(ctx context.Context, lines []Network) []string {
	used := map[string]bool{}
	for _, app := range a.names() {
		for _, line := range a.networkList(app) {
			used[line.Name] = true
		}
	}
	var gone []string
	for _, line := range lines {
		if !used[line.Name] && !slices.Contains(gone, line.Name) {
			if _, err := a.output(ctx, "docker", "network", "rm", line.Name); err == nil {
				gone = append(gone, line.Name)
			}
		}
	}
	return gone
}

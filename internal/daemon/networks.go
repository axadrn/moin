package daemon

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

type Network struct {
	Name    string `json:"name"`
	Service string `json:"service,omitempty"`
}

type NetworkApps struct {
	Name string       `json:"name"`
	Apps []NetworkApp `json:"apps"`
}

type NetworkApp struct {
	App     string `json:"app"`
	Service string `json:"service"`
	Answers string `json:"answers"`
}

type NetworkChange struct {
	Service string `json:"service"`
	Answers string `json:"answers"`
	Made    bool   `json:"made,omitempty"`
	Gone    bool   `json:"gone,omitempty"`
	Stopped bool   `json:"stopped,omitempty"`
}

const labelNetwork = ourName + ".network"

func answersTo(app string, line Network) string {
	if line.Service == "" {
		return app
	}
	return app + "-" + line.Service
}

func serviceOf(service, main string) string {
	if service == "" {
		return main
	}
	return service
}

func (a *apps) networkList(app string) []Network {
	state, _ := a.load(app)
	return state.Networks
}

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

func (a *apps) networksLockFile() string { return a.lockFile(".networks") }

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

func (a *apps) ourNetworks(ctx context.Context) ([]string, error) {
	names, err := a.output(ctx, "docker", "network", "ls", "--filter", "label="+labelNetwork, "--format", "{{.Name}}")
	return strings.Fields(names), err
}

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

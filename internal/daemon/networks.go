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

func NetworksOnServer(dir string) ([]NetworkApps, error) {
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

func (a *apps) networkAliasOwner(network, answers string) string {
	for _, other := range a.names() {
		for _, have := range a.networkList(other) {
			if have.Name == network && answersTo(other, have) == answers {
				return other
			}
		}
	}
	return ""
}

func (a *apps) checkNetworks(d *deployRun) error {
	app := d.start.App
	services, _ := d.config["services"].(map[string]any)
	for _, line := range d.networks {
		name := serviceOf(line.Service, d.detected.Service)
		service, ok := services[name].(map[string]any)
		if !ok {
			return fmt.Errorf("%s is on the network %s with the service %s, which this deploy does not have", app, line.Name, name)
		}
		if err := checkServiceNetworkNames(app, name, line, service); err != nil {
			return err
		}
	}
	return nil
}

func checkServiceNetworkNames(app, serviceName string, line Network, service map[string]any) error {
	for _, key := range []string{"hostname", "container_name"} {
		if value, _ := service[key].(string); value != "" && value != answersTo(app, line) {
			return fmt.Errorf("service %s: its %s %s would be a name on the network %s too: leave it out", serviceName, key, value, line.Name)
		}
	}
	return nil
}

func (a *apps) networksLockFile() string { return a.lockFile(".networks") }

func (a *apps) joinLocked(ctx context.Context, app, main string, lines []Network) error {
	ours, err := a.ourNetworks(ctx)
	if err != nil || (len(lines) == 0 && len(ours) == 0) {
		return err
	}
	for _, line := range lines {
		if slices.Contains(ours, line.Name) {
			continue
		}
		if _, err := a.output(ctx, "docker", "network", "create", "--label", labelNetwork+"=true", line.Name); err != nil {
			return fmt.Errorf("make the network %s: %w", line.Name, err)
		}
		ours = append(ours, line.Name)
	}
	containers, err := a.output(ctx, "docker", "ps", "-a",
		"--filter", "label=com.docker.compose.project="+app,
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
		want := desiredNetworks(app, main, service, lines)
		if err := a.syncContainerNetworks(ctx, container, want, ours); err != nil {
			return err
		}
	}
	return nil
}

func desiredNetworks(app, main, service string, lines []Network) []string {
	var want []string
	for _, line := range lines {
		if serviceOf(line.Service, main) == service {
			want = append(want, line.Name+"="+answersTo(app, line))
		}
	}
	return want
}

func (a *apps) syncContainerNetworks(ctx context.Context, container string, want, ours []string) error {
	inspect, err := a.output(ctx, "docker", "inspect", "-f", `{{range $k, $v := .NetworkSettings.Networks}}{{$k}}={{join $v.Aliases ","}} {{end}}`, container)
	if err != nil {
		return err
	}
	on := strings.Fields(inspect)
	for _, each := range on {
		name, _, _ := strings.Cut(each, "=")
		if !slices.Contains(ours, name) || slices.Contains(want, each) {
			continue
		}
		if _, err := a.output(ctx, "docker", "network", "disconnect", name, container); err != nil {
			return err
		}
	}
	for _, each := range want {
		if slices.Contains(on, each) {
			continue
		}
		name, answers, _ := strings.Cut(each, "=")
		if _, err := a.output(ctx, "docker", "network", "connect", "--alias", answers, name, container); err != nil {
			return err
		}
	}
	return nil
}

func (a *apps) ourNetworks(ctx context.Context) ([]string, error) {
	names, err := a.output(ctx, "docker", "network", "ls", "--filter", "label="+labelNetwork, "--format", "{{.Name}}")
	return strings.Fields(names), err
}

func (a *apps) pruneLocked(ctx context.Context, lines []Network) []string {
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
	for _, line := range lines {
		if !slices.Contains(ours, line.Name) || used[line.Name] || slices.Contains(gone, line.Name) {
			continue
		}
		if _, err := a.output(ctx, "docker", "network", "rm", line.Name); err == nil {
			gone = append(gone, line.Name)
		}
	}
	return gone
}

package daemon

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/axadrn/moin/protocol"
)

func domainServices(detected protocol.Detected) []string {
	list := []string{}
	if len(detected.Domains) > 0 || detected.Instant != "" {
		list = append(list, detected.Service)
	}
	for _, service := range slices.Sorted(maps.Keys(detected.ServiceDomains)) {
		if len(detected.ServiceDomains[service]) > 0 && !slices.Contains(list, service) {
			list = append(list, service)
		}
	}
	return list
}

func serviceNetworks(service map[string]any) []string {
	networks, _ := service["networks"].(map[string]any)
	if len(networks) == 0 {
		return []string{"default"}
	}
	return slices.Sorted(maps.Keys(networks))
}

func proxyNetworkOf(service map[string]any) string {
	networks := serviceNetworks(service)
	if slices.Contains(networks, "default") {
		return "default"
	}
	return networks[0]
}

func proxyNetworks(config map[string]any, detected protocol.Detected) []string {
	services, _ := config["services"].(map[string]any)
	keys := []string{}
	for _, name := range domainServices(detected) {
		service, _ := services[name].(map[string]any)
		if key := proxyNetworkOf(service); !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}

func (a *apps) proxyNetworksOf(app string) []string {
	current := a.current(app)
	if current == 0 {
		return nil
	}
	config, err := readJSON(a.composeJSON(app))
	if err != nil {
		return nil
	}
	saved, err := readDeploy(a.deployDir(app, current))
	if err != nil {
		return nil
	}
	top, _ := config["networks"].(map[string]any)
	names := []string{}
	for _, key := range proxyNetworks(config, saved.Detected) {
		network, _ := top[key].(map[string]any)
		name, _ := network["name"].(string)
		if name == "" {
			name = app + "_" + key
		}
		names = append(names, name)
	}
	return names
}

func (a *apps) proxyLockFile() string { return a.lockFile(".proxy") }

func (a *apps) connectProxy(ctx context.Context) error {
	unlock, err := fileLock(a.proxyLockFile())
	if err != nil {
		return err
	}
	defer unlock()
	on, err := a.output(ctx, "docker", "inspect", "-f", "{{range $name, $_ := .NetworkSettings.Networks}}{{$name}} {{end}}", proxyName)
	if err != nil {
		return nil
	}
	there, err := a.output(ctx, "docker", "network", "ls", "--format", "{{.Name}}")
	if err != nil {
		return err
	}
	want := map[string]bool{proxyNetwork: true}
	for _, app := range a.names() {
		for _, name := range a.proxyNetworksOf(app) {
			want[name] = true
		}
	}
	joined := strings.Fields(on)
	var errs []error
	for _, name := range joined {
		if !want[name] {
			_, err := a.output(ctx, "docker", "network", "disconnect", name, proxyName)
			errs = append(errs, err)
		}
	}
	for _, name := range strings.Fields(there) {
		if want[name] && !slices.Contains(joined, name) {
			_, err := a.output(ctx, "docker", "network", "connect", name, proxyName)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (a *apps) upApp(ctx context.Context, app, composeJSON string, detected protocol.Detected, networks []Network, logf func(string, ...any), args ...string) error {
	if a.changesNetworks(app, composeJSON, detected) {
		if err := a.leaveProject(ctx, app); err != nil {
			return err
		}
	}
	if len(networks) > 0 {
		var err error
		args, err = a.createBeforeNetworkJoin(ctx, app, composeJSON, logf, args)
		if err != nil {
			return err
		}
	}
	unlock, err := fileLock(a.networksLockFile())
	if err != nil {
		return err
	}
	err = a.joinLocked(ctx, app, detected.Service, networks)
	unlock()
	if err != nil {
		return fmt.Errorf("networks: %w", err)
	}
	return a.compose(ctx, app, composeJSON, logf, args...)
}

func (a *apps) createBeforeNetworkJoin(ctx context.Context, app, composeJSON string, logf func(string, ...any), args []string) ([]string, error) {
	create := []string{"up", "--no-start"}
	for _, flag := range []string{"--remove-orphans", "--force-recreate"} {
		if slices.Contains(args, flag) {
			create = append(create, flag)
		}
	}
	if err := a.compose(ctx, app, composeJSON, logf, create...); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == "--force-recreate" }), nil
}

func (a *apps) changesNetworks(app, composeJSON string, detected protocol.Detected) bool {
	if a.current(app) == 0 {
		return true
	}
	live, err := readJSON(a.composeJSON(app))
	if err != nil {
		return true
	}
	next, err := readJSON(composeJSON)
	if err != nil {
		return true
	}
	return !reflect.DeepEqual(live["networks"], next["networks"]) ||
		!slices.Equal(proxyNetworks(live, a.live(app)), proxyNetworks(next, detected))
}

func (a *apps) leaveProject(ctx context.Context, app string) error {
	networks, err := a.output(ctx, "docker", "network", "ls", "--filter", "label=com.docker.compose.project="+app, "--format", "{{.Name}}")
	if err != nil {
		return err
	}
	for _, network := range strings.Fields(networks) {
		_, _ = a.output(ctx, "docker", "network", "disconnect", network, proxyName)
	}
	return nil
}

func (a *apps) downProject(ctx context.Context, app string, args ...string) error {
	unlock, err := fileLock(a.proxyLockFile())
	if err != nil {
		return err
	}
	defer unlock()
	if err := a.leaveProject(ctx, app); err != nil {
		return err
	}
	_, err = a.output(ctx, "docker", append([]string{"compose", "-p", app, "down"}, args...)...)
	return err
}

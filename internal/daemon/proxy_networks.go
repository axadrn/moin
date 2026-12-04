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

// Each app has its own networks, its own room. No app joins the proxy's
// network: only the proxy and cloudflared are on it. The proxy joins the
// network of each service it routes to instead, so apps reach each other
// only through the proxy, on their domains, with their passwords.

// routedServices are the services of an app the proxy routes to: the main
// one with its domains or instant address, and each with domains of its
// own.
func routedServices(detected protocol.Detected) []string {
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

// serviceNetworks are the networks of a service by their key in the
// compose file: default when it names none.
func serviceNetworks(service map[string]any) []string {
	networks, _ := service["networks"].(map[string]any)
	if len(networks) == 0 {
		return []string{"default"}
	}
	return slices.Sorted(maps.Keys(networks))
}

// proxyNetworkOf is the network of a routed service the proxy joins, by
// its key: default, or the first one the service names when it is not on
// default.
func proxyNetworkOf(service map[string]any) string {
	networks := serviceNetworks(service)
	if slices.Contains(networks, "default") {
		return "default"
	}
	return networks[0]
}

// proxyNetworks are the networks the proxy joins for an app, by their key
// in its compose file: the one of each routed service.
func proxyNetworks(config map[string]any, detected protocol.Detected) []string {
	services, _ := config["services"].(map[string]any)
	keys := []string{}
	for _, name := range routedServices(detected) {
		service, _ := services[name].(map[string]any)
		if key := proxyNetworkOf(service); !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}

// proxyNetworksOf are the names Docker knows the networks by that the
// proxy joins for the app's live release.
func (a *apps) proxyNetworksOf(app string) []string {
	current := a.current(app)
	if current == 0 {
		return nil
	}
	config, err := readJSON(a.composeJSON(app))
	if err != nil {
		return nil
	}
	release, err := readRelease(a.releaseDir(app, current))
	if err != nil {
		return nil
	}
	top, _ := config["networks"].(map[string]any)
	names := []string{}
	for _, key := range proxyNetworks(config, release.Detected) {
		network, _ := top[key].(map[string]any)
		name, _ := network["name"].(string)
		if name == "" {
			name = a.projectOf(app) + "_" + key
		}
		names = append(names, name)
	}
	return names
}

// proxyLockFile keeps connectProxy and downProject in a row, across the
// daemon and every command over SSH: no connect comes between the proxy
// leaving a project's networks and compose down. An app name never starts
// with a dot.
func (a *apps) proxyLockFile() string { return a.lockFile(".proxy") }

// connectProxy connects the proxy to the network of each service it routes
// to, of every app, and takes it off every other network but its own. It
// runs after anything that starts an app or the proxy. It does nothing
// while no proxy runs.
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

// upApp runs compose up with args on a compose file of an app, which
// routes as detected says. compose makes a network anew when its settings
// changed, and Docker removes none a container is still on. So when the
// file changes the app's networks, or those the proxy joins, the proxy
// steps off them first. Else it stays on them and keeps serving. The
// caller connects the proxy once the file is the app's live one
// (connectProxy).
//
// An app on networks of moin's has compose make its containers first,
// without starting them, so each is on its networks before it starts
// (joinLocked): one that reaches a database there at its start finds
// it.
func (a *apps) upApp(ctx context.Context, app, composeJSON string, detected protocol.Detected, logf func(string, ...any), args ...string) error {
	if a.changesNetworks(app, composeJSON, detected) {
		if err := a.leaveProject(ctx, a.projectOf(app)); err != nil {
			return err
		}
	}
	if len(a.networkList(app)) > 0 {
		create := []string{"up", "--no-start"}
		for _, flag := range []string{"--remove-orphans", "--force-recreate"} {
			if slices.Contains(args, flag) {
				create = append(create, flag)
			}
		}
		if err := a.compose(ctx, app, composeJSON, logf, create...); err != nil {
			return err
		}
		// Made anew once is enough.
		args = slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == "--force-recreate" })
	}
	unlock, err := fileLock(a.networksLockFile())
	if err != nil {
		return err
	}
	err = a.joinLocked(ctx, app, detected.Service)
	unlock()
	if err != nil {
		return fmt.Errorf("networks: %w", err)
	}
	return a.compose(ctx, app, composeJSON, logf, args...)
}

// changesNetworks reports whether a compose file of an app has other
// networks than its live release, or the proxy joins others for it. It
// does without a live release.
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

// leaveProject takes the proxy off the networks of a compose project:
// Docker removes no network a container is still on.
func (a *apps) leaveProject(ctx context.Context, name string) error {
	networks, err := a.output(ctx, "docker", "network", "ls", "--filter", "label=com.docker.compose.project="+name, "--format", "{{.Name}}")
	if err != nil {
		return err
	}
	for _, network := range strings.Fields(networks) {
		// Not on it is fine.
		_, _ = a.output(ctx, "docker", "network", "disconnect", network, proxyName)
	}
	return nil
}

// downProject takes a compose project down with args, the proxy off its
// networks first. No connectProxy comes back in between.
func (a *apps) downProject(ctx context.Context, name string, args ...string) error {
	unlock, err := fileLock(a.proxyLockFile())
	if err != nil {
		return err
	}
	defer unlock()
	if err := a.leaveProject(ctx, name); err != nil {
		return err
	}
	_, err = a.output(ctx, "docker", append([]string{"compose", "-p", name, "down"}, args...)...)
	return err
}

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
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

// proxyLockFile keeps the changes of the proxy's networks in a row, across
// the daemon and every command over SSH. An app name never starts with a
// dot.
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
	var errs []error
	for _, name := range strings.Fields(on) {
		if !want[name] {
			_, err := a.output(ctx, "docker", "network", "disconnect", name, proxyName)
			errs = append(errs, err)
		}
	}
	for _, name := range strings.Fields(there) {
		if want[name] && !slices.Contains(strings.Fields(on), name) {
			_, err := a.output(ctx, "docker", "network", "connect", name, proxyName)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// leaveProject takes the proxy off the networks of a compose project.
// Docker removes no network a container is still on, and compose removes
// one on down, and on up when its settings changed. connectProxy brings
// the proxy back after an up.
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

// leaveProxyNetwork moves the apps an older moin put on the proxy's
// network off it, right after an update: the compose file of each live
// release leaves it, the proxy joins the apps' own networks, and then
// every container but the proxy and cloudflared leaves the proxy's
// network. It can go after the next release.
func (a *apps) leaveProxyNetwork(ctx context.Context) error {
	for _, app := range a.names() {
		unlock := a.lock(app)
		err := leaveInFile(a.composeJSON(app))
		unlock()
		if err != nil {
			return err
		}
	}
	if err := a.connectProxy(ctx); err != nil {
		return err
	}
	containers, err := a.output(ctx, "docker", "network", "inspect", "-f", "{{range .Containers}}{{.Name}} {{end}}", proxyNetwork)
	if err != nil {
		return nil
	}
	var errs []error
	for _, container := range strings.Fields(containers) {
		if container != proxyName && container != tunnelName {
			_, err := a.output(ctx, "docker", "network", "disconnect", proxyNetwork, container)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// leaveInFile takes the proxy's network out of a compose file moin runs,
// when it is in it.
func leaveInFile(composeJSON string) error {
	config, err := readJSON(composeJSON)
	if err != nil {
		return nil
	}
	top, _ := config["networks"].(map[string]any)
	if _, ok := top[proxyNetwork]; !ok {
		return nil
	}
	delete(top, proxyNetwork)
	services, _ := config["services"].(map[string]any)
	for _, item := range services {
		service, _ := item.(map[string]any)
		networks, _ := service["networks"].(map[string]any)
		delete(networks, proxyNetwork)
	}
	body, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(composeJSON, body, 0o600)
}

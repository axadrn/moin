package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
)

// leaveProxyNetwork moves the apps an older moin put on the proxy's
// network off it, right after an update: the compose file of each live
// release leaves it, the proxy joins the apps' own networks, and then
// every container but the proxy and cloudflared leaves the proxy's
// network. It can go after the next release.
func (a *apps) leaveProxyNetwork(ctx context.Context) error {
	for _, app := range a.names() {
		// An app a command holds now waits for the next start.
		unlock, ok := tryFileLock(a.lockFile(app))
		if !ok {
			continue
		}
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

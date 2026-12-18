package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
)

func (a *apps) leaveProxyNetwork(ctx context.Context) error {
	for _, app := range a.names() {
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

package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

const (
	ourName = build.Name

	proxyName     = ourName + "-traefik"
	proxyNetwork  = ourName + "-proxy"
	tunnelName    = ourName + "-cloudflared"
	firewallTable = ourName

	labelMode  = ourName + ".mode"
	labelSetup = ourName + ".setup"
	labelToken = ourName + ".token"
	labelApp   = ourName + ".app"
)

func prefixed(app string) string { return ourName + "-" + app }

func tempName(what string) string { return ourName + "-" + what }

func appCommand(app string, words ...string) string {
	config, _ := readConfig()
	line := append([]string{ourName}, words...)
	return strings.Join(append(line, "--app", app, "--server", cmp.Or(config.Name, "<server>")), " ")
}

func serverCommand(server string, words ...string) string {
	line := append([]string{ourName}, words...)
	return strings.Join(append(line, "--server", cmp.Or(server, "<server>")), " ")
}

func (a *apps) volumeName(app, volume string) string {
	state, _ := a.load(app)
	if name := state.Volumes[volume]; name != "" {
		return name
	}
	name := prefixed(app) + "_" + volume
	_ = a.change(app, func(state *App) error {
		if state.Volumes == nil {
			state.Volumes = map[string]string{}
		}
		state.Volumes[volume] = name
		return nil
	})
	return name
}

func (a *apps) volumeNames(app string) []string {
	state, _ := a.load(app)
	var out []string
	for _, name := range state.Volumes {
		out = append(out, name)
	}
	return out
}

func pinNames(config map[string]any, app string, volume func(string) string) {
	volumes, _ := config["volumes"].(map[string]any)
	for key, item := range volumes {
		spec, _ := item.(map[string]any)
		if spec == nil {
			spec = map[string]any{}
			volumes[key] = spec
		}
		current, _ := spec["name"].(string)
		if spec["external"] == true || current != "" && current != prefixed(app)+"_"+key {
			continue
		}
		spec["name"] = volume(key)
	}
	networks, _ := config["networks"].(map[string]any)
	for key, item := range networks {
		spec, _ := item.(map[string]any)
		if spec == nil {
			spec = map[string]any{}
			networks[key] = spec
		}
		current, _ := spec["name"].(string)
		if spec["external"] == true || current != "" && !strings.HasSuffix(current, "_"+key) {
			continue
		}
		spec["name"] = app + "_" + key
	}
	services, _ := config["services"].(map[string]any)
	for _, item := range services {
		service, _ := item.(map[string]any)
		if service == nil {
			continue
		}
		labels, _ := service["labels"].(map[string]any)
		if labels == nil {
			labels = map[string]any{}
		}
		labels[labelApp] = app
		service["labels"] = labels
	}
}

func (a *apps) pinFile(ctx context.Context, start protocol.DeployStart, composeJSON string) error {
	body, err := os.ReadFile(composeJSON)
	if err != nil {
		return err
	}
	var config map[string]any
	if err := json.Unmarshal(body, &config); err != nil {
		return err
	}
	pinNames(config, start.App, func(volume string) string { return a.volumeName(start.App, volume) })
	body, err = json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(composeJSON, body, 0o600)
}

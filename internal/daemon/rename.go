package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/axadrn/moin/protocol"
)

func (a *apps) projectOf(app string) string {
	state, _ := a.load(app)
	if protocol.ValidAppName(state.Project) {
		return state.Project
	}
	return project(app)
}

func (a *apps) switchProject(ctx context.Context, app, name string, logf func(string, ...any)) error {
	old := a.projectOf(app)
	if old == name {
		return nil
	}
	for _, other := range a.names() {
		if other != app && a.projectOf(other) == name {
			return fmt.Errorf("another app on this server runs as %s: rename one of them", name)
		}
	}
	logf("the containers take the name %s", name)
	if err := a.downProject(ctx, old, "--remove-orphans"); err != nil {
		return fmt.Errorf("stop the containers of %s: %w", old, err)
	}
	return a.change(app, func(state *App) error {
		state.Project = name
		return nil
	})
}

func (a *apps) volumeName(app, volume string) string {
	state, _ := a.load(app)
	if name := state.Volumes[volume]; name != "" {
		return name
	}
	name := project(app) + "_" + volume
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

func pinNames(config map[string]any, app, name string, volume func(string) string) {
	volumes, _ := config["volumes"].(map[string]any)
	for key, item := range volumes {
		spec, _ := item.(map[string]any)
		if spec == nil {
			spec = map[string]any{}
			volumes[key] = spec
		}
		current, _ := spec["name"].(string)
		if spec["external"] == true || current != "" && current != project(app)+"_"+key {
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
		spec["name"] = name + "_" + key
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
	pinNames(config, start.App, start.App, func(volume string) string { return a.volumeName(start.App, volume) })
	body, err = json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(composeJSON, body, 0o600)
}

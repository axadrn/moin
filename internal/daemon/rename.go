package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/axadrn/moin/protocol"
)

// An app lives in its folder, its name. Its Compose project is its name
// too, so docker ps shows my-app-web-1; app.json says which one runs. Its
// named volumes have fixed names, kept in app.json:
// moin-<folder>_<volume>. Its networks follow the project.

// projectOf is the Compose project the app runs as: the one in app.json,
// or for an app from before renames moin-<folder>.
func (a *apps) projectOf(app string) string {
	state, _ := a.load(app)
	if protocol.ValidAppName(state.Project) {
		return state.Project
	}
	return project(app)
}

// switchProject makes name the app's project before it starts. When it
// ran as another project, such as moin-<folder>, it takes those
// containers down first, so nothing runs twice; volumes and images stay. A project another app of
// this server runs as is refused.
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
	if _, err := a.output(ctx, "docker", "compose", "-p", old, "down", "--remove-orphans"); err != nil {
		return fmt.Errorf("stop the containers of %s: %w", old, err)
	}
	return a.change(app, func(state *App) error {
		state.Project = name
		return nil
	})
}

// volumeName is the fixed name of a named volume of the app, chosen once
// and kept in app.json: the name compose gave it before renames. Only a
// deploy calls it, which holds the app's lock.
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

// volumeNames are the fixed names of the app's named volumes.
func (a *apps) volumeNames(app string) []string {
	state, _ := a.load(app)
	var out []string
	for _, name := range state.Volumes {
		out = append(out, name)
	}
	return out
}

// pinNames gives a compose file of the app the names that outlive a
// rename: each named volume compose named after the project gets its
// fixed name, each network compose named after a project takes name's,
// and every service carries the app's folder in a label, for metrics.
// Names someone chose stay, and so do external volumes and networks.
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

// pinFile pins the names of a compose file of a deploy.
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

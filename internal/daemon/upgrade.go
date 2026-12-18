package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/axadrn/moin/internal/build"
)

func UpgradeHere(ctx context.Context, dir string, out io.Writer) error {
	a := newApps(dir)
	var failed []error
	if err := moveCloudConfig(); err != nil {
		failed = append(failed, fmt.Errorf("move the cloud config in %s: %w", ConfigFile(), err))
	}
	var moved []string
	for _, app := range a.names() {
		if err := a.moveDeploys(app, out); err != nil {
			failed = append(failed, fmt.Errorf("move the deploys of %s: %w", app, err))
			continue
		}
		moved = append(moved, app)
	}
	for _, app := range moved {
		if err := a.startFromDeploys(ctx, app, out); err != nil {
			failed = append(failed, fmt.Errorf("%s still mounts files from its old folder: %w. Start it again: `%s`", app, err, appCommand(app, "app", "restart")))
		}
	}
	return errors.Join(failed...)
}

func (a *apps) oldDeploysDir(app string) string {
	return filepath.Join(a.appDir(app), "releases")
}

func (a *apps) moveDeploys(app string, out io.Writer) error {
	defer a.lockSaying(app, out)()
	old := a.oldDeploysDir(app)
	if !exists(old) {
		return nil
	}
	if exists(a.deploysDir(app)) {
		config, _ := readConfig()
		return fmt.Errorf("both %s and %s are there, because a deploy ran before the move. Move the folders of %s you want to keep into %s, remove %s, then run `%s` again", old, a.deploysDir(app), old, a.deploysDir(app), old, serverCommand(config.Name, "server", "update"))
	}
	entries, err := os.ReadDir(old)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := a.pointAtDeploys(app, filepath.Join(old, entry.Name())); err != nil {
			return err
		}
	}
	return os.Rename(old, a.deploysDir(app))
}

func (a *apps) pointAtDeploys(app, dir string) error {
	err := os.Rename(filepath.Join(dir, "release.json"), filepath.Join(dir, "deploy.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, name := range []string{"base.json", "compose.json"} {
		if err := replaceInFile(filepath.Join(dir, name), a.oldDeploysDir(app)+"/", a.deploysDir(app)+"/"); err != nil {
			return err
		}
	}
	return nil
}

func (a *apps) startFromDeploys(ctx context.Context, app string, out io.Writer) error {
	defer a.lockSaying(app, out)()
	if a.current(app) == 0 || a.stoppedOnPurpose(app) {
		return nil
	}
	ids, err := a.output(ctx, "docker", "ps", "-a", "-q", "--filter", "label=com.docker.compose.project="+app)
	if err != nil || strings.TrimSpace(ids) == "" {
		return err
	}
	sources, err := a.output(ctx, "docker", append([]string{"inspect", "-f", `{{range .Mounts}}{{.Source}}{{"\n"}}{{end}}`}, strings.Fields(ids)...)...)
	if err != nil {
		return err
	}
	if !mountsFrom(sources, a.oldDeploysDir(app)) {
		return nil
	}
	fmt.Fprintf(out, "Starting %s again from its new folder\n", app)
	return a.upApp(ctx, app, a.composeJSON(app), a.live(app), func(string, ...any) {}, "up", "-d", "--remove-orphans")
}

func mountsFrom(sources, folder string) bool {
	for _, source := range strings.Split(sources, "\n") {
		if strings.HasPrefix(strings.TrimSpace(source), folder+"/") {
			return true
		}
	}
	return false
}

func (a *apps) lockSaying(app string, out io.Writer) func() {
	if unlock, ok := tryFileLock(a.lockFile(app)); ok {
		unlock()
	} else {
		fmt.Fprintf(out, "Waiting for %s…\n", app)
	}
	return a.lock(app)
}

func replaceInFile(path, from, to string) error {
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !bytes.Contains(body, []byte(from)) {
		return nil
	}
	return writeWhole(path, bytes.ReplaceAll(body, []byte(from), []byte(to)))
}

func moveCloudConfig() error {
	file := ConfigFile()
	if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	unlock, err := fileLock(configLockFile())
	if err != nil {
		return err
	}
	defer unlock()
	body, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(body, &doc); err != nil {
		return err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	root := doc.Content[0]
	watchersAt, hasCloud := -1, false
	for i := 0; i+1 < len(root.Content); i += 2 {
		switch root.Content[i].Value {
		case "watchers":
			watchersAt = i
		case "cloud":
			hasCloud = true
		}
	}
	if watchersAt < 0 {
		return nil
	}
	var found *yaml.Node
	if !hasCloud {
		found = matchingCloudEntry(root.Content[watchersAt+1])
	}
	if found != nil {
		root.Content[watchersAt].Value = "cloud"
		root.Content[watchersAt+1] = found
	} else {
		root.Content = slices.Delete(root.Content, watchersAt, watchersAt+2)
	}
	updated, err := yaml.Marshal(&doc)
	if err != nil {
		return err
	}
	return writeWhole(file, updated)
}

func matchingCloudEntry(list *yaml.Node) *yaml.Node {
	if list.Kind != yaml.SequenceNode {
		return nil
	}
	for _, item := range list.Content {
		if item.Kind != yaml.MappingNode {
			continue
		}
		var entry Cloud
		if item.Decode(&entry) == nil && strings.TrimRight(entry.URL, "/") == build.CloudURL() {
			return item
		}
	}
	return nil
}

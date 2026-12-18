package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func UpgradeHere(ctx context.Context, dir string, out io.Writer) error {
	a := newApps(dir)
	var failed []error
	for _, app := range a.names() {
		if err := a.moveDeploys(ctx, app, out); err != nil {
			failed = append(failed, fmt.Errorf("move the deploys of %s: %w", app, err))
		}
	}
	return errors.Join(failed...)
}

func (a *apps) moveDeploys(ctx context.Context, app string, out io.Writer) error {
	defer a.lock(app)()
	old := filepath.Join(a.appDir(app), "releases")
	if exists(old) {
		if exists(a.deploysDir(app)) {
			return fmt.Errorf("both %s and %s are there", old, a.deploysDir(app))
		}
		if err := os.Rename(old, a.deploysDir(app)); err != nil {
			return err
		}
	}
	liveChanged := false
	for _, number := range a.deploys(app) {
		dir := a.deployDir(app, number)
		err := os.Rename(filepath.Join(dir, "release.json"), filepath.Join(dir, "deploy.json"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		for _, name := range []string{"base.json", "compose.json"} {
			changed, err := replaceInFile(filepath.Join(dir, name), old+"/", a.deploysDir(app)+"/")
			if err != nil {
				return err
			}
			if changed && name == "compose.json" && number == a.current(app) {
				liveChanged = true
			}
		}
	}
	if !liveChanged || a.stoppedOnPurpose(app) {
		return nil
	}
	err := a.upApp(ctx, app, a.composeJSON(app), a.live(app), func(string, ...any) {}, "up", "-d", "--remove-orphans")
	if err != nil {
		fmt.Fprintf(out, "%s could not start with its new folder: %s. Start it again: `%s`\n", app, err, appCommand(app, "app", "restart"))
	}
	return nil
}

func replaceInFile(path, from, to string) (bool, error) {
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !bytes.Contains(body, []byte(from)) {
		return false, nil
	}
	return true, writeWhole(path, bytes.ReplaceAll(body, []byte(from), []byte(to)))
}

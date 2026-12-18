package daemon

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func UpgradeHere(ctx context.Context, dir string, out io.Writer) error {
	a := newApps(dir)
	var failed []error
	if err := moveProblems(dir); err != nil {
		failed = append(failed, fmt.Errorf("move the open problems: %w", err))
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

func moveProblems(dir string) error {
	return changeState(dir, func(tx *sql.Tx) error {
		var found int
		if err := tx.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'alerts'`).Scan(&found); err != nil {
			return err
		}
		if found == 0 {
			return nil
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO problems (key, event, server, app, title, text, ok) SELECT key, event, server, app, title, text, ok FROM alerts`); err != nil {
			return err
		}
		_, err := tx.Exec(`DROP TABLE alerts`)
		return err
	})
}

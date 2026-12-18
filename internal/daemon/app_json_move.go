package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

var oldAppFiles = []string{"current", "deploying", "stopped", "project", "volumes.json", "images", "before-sql.json", "domains", "htpasswd"}

func (a *apps) oldFollowDir(app string) string {
	return filepath.Join(filepath.Dir(a.dir), "follow", app)
}

func MoveToAppJSON(dir string) error {
	if err := moveServerSchedule(dir); err != nil {
		return fmt.Errorf("move the server's own backup schedule in %s into its apps: %w", ConfigFile(), err)
	}
	if err := moveToStateDB(dir); err != nil {
		return fmt.Errorf("move into state.db: %w", err)
	}
	a := newApps(dir)
	for _, app := range a.names() {
		if err := a.moveToAppJSON(app); err != nil {
			return fmt.Errorf("move the files of %s into app.json: %w", app, err)
		}
		if err := a.moveToReleaseJSON(app); err != nil {
			return fmt.Errorf("move the files of %s into release.json: %w", app, err)
		}
	}
	return os.RemoveAll(filepath.Join(dir, "follow"))
}

func (a *apps) moveToAppJSON(app string) error {
	if !a.hasOldFiles(app) {
		return nil
	}
	defer a.lock(app)()
	if !a.hasOldFiles(app) {
		return nil
	}
	old, err := a.readOldFiles(app)
	if err != nil {
		return err
	}
	_, err = os.Stat(a.appFile(app))
	switch {
	case errors.Is(err, os.ErrNotExist):
		err = writeState(a.appFile(app), old)
	case err == nil:
		err = a.change(app, func(state *App) error {
			if old.Current > state.Current {
				state.Current, state.Stopped = old.Current, old.Stopped
				if old.Project != "" {
					state.Project = old.Project
				}
			}
			if len(state.Domains) == 0 {
				state.Domains = old.Domains
			}
			if state.Password == nil {
				state.Password = old.Password
			}
			if state.Follow == nil {
				state.Follow = old.Follow
			}
			return nil
		})
	}
	if err != nil {
		return err
	}
	follow := a.oldFollowDir(app)
	for from, to := range map[string]string{"key": a.deployKey(app), "known_hosts": a.knownHosts(app)} {
		if _, err := os.Lstat(to); err == nil {
			continue
		}
		if err := os.Rename(filepath.Join(follow, from), to); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	for _, name := range oldAppFiles {
		if err := os.Remove(filepath.Join(a.appDir(app), name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return os.RemoveAll(follow)
}

func (a *apps) hasOldFiles(app string) bool {
	for _, name := range oldAppFiles {
		if _, err := os.Lstat(filepath.Join(a.appDir(app), name)); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	_, err := os.Lstat(a.oldFollowDir(app))
	return !errors.Is(err, os.ErrNotExist)
}

func (a *apps) readOldFiles(app string) (App, error) {
	var state App
	read := func(name string) ([]byte, error) {
		body, err := os.ReadFile(filepath.Join(a.appDir(app), name))
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return body, err
	}
	body, err := read("current")
	if err != nil {
		return state, err
	}
	state.Current, _ = strconv.Atoi(strings.TrimSpace(string(body)))
	_, err = os.Stat(filepath.Join(a.appDir(app), "stopped"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return state, err
	}
	state.Stopped = err == nil
	if body, err = read("project"); err != nil {
		return state, err
	}
	state.Project = strings.TrimSpace(string(body))
	if body, err = read("volumes.json"); err != nil {
		return state, err
	}
	_ = json.Unmarshal(body, &state.Volumes)
	if body, err = read("images"); err != nil {
		return state, err
	}
	state.Images = strings.Fields(string(body))
	if body, err = read("before-sql.json"); err != nil {
		return state, err
	}
	var note sqlNote
	if json.Unmarshal(body, &note) == nil && note.Copy != "" {
		state.BeforeSQL = &note
	}
	if body, err = read("domains"); err != nil {
		return state, err
	}
	for _, line := range strings.Split(string(body), "\n") {
		fields := strings.Fields(line)
		switch len(fields) {
		case 0:
		case 1:
			state.Domains = append(state.Domains, Domain{Domain: fields[0]})
		default:
			state.Domains = append(state.Domains, Domain{Domain: fields[0], Service: fields[1]})
		}
	}
	followJSON := filepath.Join(a.oldFollowDir(app), "follow.json")
	body, err = os.ReadFile(followJSON)
	switch {
	case err == nil:
		state.Follow = &Follow{}
		if err := json.Unmarshal(body, state.Follow); err != nil {
			return state, fmt.Errorf("%s: %w. Fix it, or delete its folder to follow nothing, then run the command again", followJSON, err)
		}
	case !errors.Is(err, os.ErrNotExist):
		return state, err
	}
	htpasswd := filepath.Join(a.appDir(app), "htpasswd")
	body, err = os.ReadFile(htpasswd)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	bad := fmt.Errorf("%s is not one line user:hash. Keep one user:hash line, or delete the file for no password, then run the command again", htpasswd)
	lines := strings.Fields(string(body))
	if len(lines) != 1 {
		return state, bad
	}
	user, hash, _ := strings.Cut(lines[0], ":")
	if user == "" || hash == "" {
		return state, bad
	}
	state.Password = &Password{User: user, Hash: hash}
	return state, nil
}

var oldReleaseFiles = []string{"deploy.json", "detected.json", "kind"}

func (a *apps) moveToReleaseJSON(app string) error {
	if !a.hasOldReleaseFiles(app) {
		return nil
	}
	defer a.lock(app)()
	state, err := a.load(app)
	if err != nil {
		return err
	}
	for _, number := range a.releases(app) {
		if err := moveRelease(a.releaseDir(app, number), number == state.Current); err != nil {
			return fmt.Errorf("v%d: %w", number, err)
		}
	}
	return nil
}

func (a *apps) hasOldReleaseFiles(app string) bool {
	for _, number := range a.releases(app) {
		if hasAny(a.releaseDir(app, number), oldReleaseFiles) {
			return true
		}
	}
	return false
}

func hasAny(dir string, names []string) bool {
	for _, name := range names {
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

func moveRelease(dir string, live bool) error {
	file := filepath.Join(dir, "release.json")
	_, err := os.Stat(file)
	switch {
	case err == nil:
	case !errors.Is(err, os.ErrNotExist):
		return err
	case hasAny(dir, oldReleaseFiles):
		release, err := readOldReleaseFiles(dir, live)
		if err != nil {
			return err
		}
		if err := writeState(file, release); err != nil {
			return err
		}
	}
	for _, name := range oldReleaseFiles {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func readOldReleaseFiles(dir string, live bool) (releaseJSON, error) {
	var release releaseJSON
	if err := readOldFile(filepath.Join(dir, "deploy.json"), &release.Deploy); err != nil {
		release.Deploy = nil
		slog.Warn("the release's record is left out", "error", err)
	}
	kind, err := os.ReadFile(filepath.Join(dir, "kind"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("the release's kind is left out", "error", err)
	}
	release.Kind = strings.TrimSpace(string(kind))
	detected := filepath.Join(dir, "detected.json")
	err = readOldFile(detected, &release.Detected)
	if err == nil && live && !exists(detected) {
		err = fmt.Errorf("%s is missing", detected)
	}
	switch {
	case err != nil && live:
		return release, fmt.Errorf("%w. It is the live release: fix the file, then run the command again", err)
	case err != nil:
		release.Detected = protocol.Detected{}
		release.Kind = releaseFailed
		slog.Warn("what "+build.Name+" found in the release is left out, and no rollback goes to it", "error", err)
	}
	return release, nil
}

func readOldFile(file string, value any) error {
	body, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, value); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	return nil
}

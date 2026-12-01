package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// The move from the small files an app had before app.json. It can go
// after the next release.

// oldAppFiles are the small files app.json replaces.
var oldAppFiles = []string{"current", "deploying", "stopped", "project", "volumes.json", "images", "before-sql.json", "domains", "htpasswd"}

// MoveToAppJSON moves the small files of every app on this server into
// its app.json. The daemon runs it when it starts, and every `moin here`
// command first. When it fails, they stop: nothing runs on files that
// moved only halfway. Nothing restarts, and no path Docker or the proxy
// uses changes.
func MoveToAppJSON(dir string) error {
	a := newApps(dir)
	for _, app := range a.names() {
		if err := a.moveToAppJSON(app); err != nil {
			return fmt.Errorf("move the files of %s into app.json: %w", app, err)
		}
	}
	return nil
}

// moveToAppJSON writes what the old files of the app say into its
// app.json, then deletes them, under the app's lock. When app.json is
// there already it wins, and old files are leftovers, with two
// exceptions. A higher number in current is of a deploy an older moin
// finished after the move, which runs now: its current, stopped and
// project win. And domains or a password app.json has none of come from
// the old files, so an app.json from before they moved into it keeps no
// app open to everyone. Running it twice changes nothing. A file it
// cannot read stops it, and nothing is lost: the next run tries again.
func (a *apps) moveToAppJSON(app string) error {
	if !a.hasOldFiles(app) {
		return nil
	}
	defer a.lock(app)()
	// Another command may have moved them while this one waited.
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
			return nil
		})
	}
	if err != nil {
		return err
	}
	for _, name := range oldAppFiles {
		if err := os.Remove(filepath.Join(a.appDir(app), name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (a *apps) hasOldFiles(app string) bool {
	for _, name := range oldAppFiles {
		// One it cannot even look at counts too: the move then says why.
		if _, err := os.Lstat(filepath.Join(a.appDir(app), name)); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

// readOldFiles reads the old files of the app into an App. deploying
// needs nothing: the deploy's record says it runs (recoverDeploys).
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
	// domains has a line per domain: the domain, and the service it
	// reaches when it is not the main one.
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
	// htpasswd has one line, user:hash. Anything else, an empty file
	// too, stops the move: an app moin cannot tell the password of must
	// not open to everyone.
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

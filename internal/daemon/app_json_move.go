package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/axadrn/moin/protocol"
)

// The move from the small files an app had before app.json, a release
// before release.json, and the undos a SQLite restore kept next to its
// database. It can go after the next release.

// oldAppFiles are the small files app.json replaces.
var oldAppFiles = []string{"current", "deploying", "stopped", "project", "volumes.json", "images", "before-sql.json", "domains", "htpasswd"}

// oldFollowDir is the folder of what an app followed, outside its own:
// follow.json, the deploy key as key and key.pub, known_hosts, and the
// clones of a deploy.
func (a *apps) oldFollowDir(app string) string {
	return filepath.Join(filepath.Dir(a.dir), "follow", app)
}

// MoveToAppJSON moves the small files of every app on this server into
// its app.json, what it follows into its folder, the small files of each
// release into its release.json, and the undos of its SQLite databases
// into its undos folder. The daemon runs it when it starts,
// and every `moin here` command first. When it fails, they stop: nothing
// runs on files that moved only halfway. Nothing restarts, and no path
// Docker or the proxy uses changes.
func MoveToAppJSON(dir string) error {
	a := newApps(dir)
	for _, app := range a.names() {
		if err := a.moveToAppJSON(app); err != nil {
			return fmt.Errorf("move the files of %s into app.json: %w", app, err)
		}
		if err := a.moveToReleaseJSON(app); err != nil {
			return fmt.Errorf("move the files of %s into release.json: %w", app, err)
		}
		a.moveSQLiteUndos(app)
	}
	// Every app moved. What is left in the follow folder is of an app
	// that is gone.
	return os.RemoveAll(filepath.Join(dir, "follow"))
}

// moveToAppJSON writes what the old files of the app say into its
// app.json, moves the deploy key and known_hosts into the app's folder,
// then deletes the old files, under the app's lock. When app.json is
// there already it wins, and old files are leftovers, with three
// exceptions. A higher number in current is of a deploy an older moin
// finished after the move, which runs now: its current, stopped and
// project win. Domains or a password app.json has none of come from the
// old files, so an app.json from before they moved into it keeps no app
// open to everyone. And a follow app.json has none of comes from
// follow.json. Running it twice changes nothing. A file it cannot read
// stops it, and nothing is lost: the next run tries again.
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
			if state.Follow == nil {
				state.Follow = old.Follow
			}
			return nil
		})
	}
	if err != nil {
		return err
	}
	// The deploy key and the host key move into the app's folder, unless
	// it has its own already.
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
	// The rest of the follow folder goes: follow.json, key.pub, clones.
	return os.RemoveAll(follow)
}

func (a *apps) hasOldFiles(app string) bool {
	for _, name := range oldAppFiles {
		// One it cannot even look at counts too: the move then says why.
		if _, err := os.Lstat(filepath.Join(a.appDir(app), name)); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	_, err := os.Lstat(a.oldFollowDir(app))
	return !errors.Is(err, os.ErrNotExist)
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
	// follow.json is what the app follows. One it cannot read stops the
	// move: the app would stop following without a word.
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

// oldRecordFiles are the small files release.json replaces.
var oldRecordFiles = []string{"deploy.json", "detected.json", "kind"}

// oldReleaseFiles are the files the move deletes: those, and the copy of
// the repo's .env, which moin no longer reads.
var oldReleaseFiles = []string{"deploy.json", "detected.json", "kind", ".env"}

// moveToReleaseJSON writes what the old files of each release of the app
// say into its release.json, then deletes them, under the app's lock.
// When release.json is there already it wins, and the old files are
// leftovers. Running it twice changes nothing.
func (a *apps) moveToReleaseJSON(app string) error {
	if !a.hasOldReleaseFiles(app) {
		return nil
	}
	defer a.lock(app)()
	// One it cannot read stops the move: it could not tell the live
	// release.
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

// hasAny reports whether the folder dir has one of the files names. One
// it cannot even look at counts too: the move then says why.
func hasAny(dir string, names []string) bool {
	for _, name := range names {
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

// moveRelease moves the old files of the release folder dir into its
// release.json. A release with none of deploy.json, detected.json and
// kind gets none: an empty release.json would drop the routes of a live
// one. live says whether it is the app's live release.
func moveRelease(dir string, live bool) error {
	file := filepath.Join(dir, "release.json")
	_, err := os.Stat(file)
	switch {
	case err == nil:
		// release.json wins: the old files are leftovers.
	case !errors.Is(err, os.ErrNotExist):
		return err
	case hasAny(dir, oldRecordFiles):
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

// readOldReleaseFiles reads the old files of the release folder dir. One
// it cannot read is left out, with a line in the log, so one broken file
// never stops the server. A release without its record lists its number
// and time, as one from before records. A release without what moin
// found is marked failed, so no rollback goes to it. Only for the live
// release that stops the move, and so does a missing detected.json: its
// domains would go.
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
		slog.Warn("what moin found in the release is left out, and no rollback goes to it", "error", err)
	}
	return release, nil
}

// readOldFile reads the JSON in file into value. A file that is not
// there leaves value as it is.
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

// moveSQLiteUndos moves what a SQLite restore kept next to the database,
// app.db.moin-before-<id>, into the undo of id in the app's undos folder,
// under the app's lock. It never waits: an app whose lock another holds,
// like a restore that runs, is left for the next run, and so is one with
// a restore that was cut off, until it is recovered. A file it cannot
// move stays, with a line in the log, and never stops the server.
func (a *apps) moveSQLiteUndos(app string) {
	for _, database := range a.liveDatabases(app) {
		if database.HostPath == "" {
			continue
		}
		e := &sqliteEngine{b: a.backups, app: app, database: database}
		if len(e.oldUndos()) == 0 || a.backups.restoring(app) {
			continue
		}
		unlock, ok := tryFileLock(a.lockFile(app))
		if !ok {
			continue
		}
		if !a.backups.restoring(app) {
			for id, aside := range e.oldUndos() {
				if err := e.moveUndo(aside, id); err != nil {
					slog.Warn("an undo stays next to its database", "app", app, "database", database.Path, "undo", id, "error", err)
				}
			}
		}
		unlock()
	}
}

// oldUndos are the files next to the database that hold an undo, by its
// id.
func (e *sqliteEngine) oldUndos() map[string]string {
	root, live, err := e.folder()
	if err != nil {
		return nil
	}
	defer root.Close()
	entries, _ := fs.ReadDir(root.FS(), filepath.ToSlash(filepath.Dir(live)))
	undos := map[string]string{}
	for _, entry := range entries {
		id, ok := strings.CutPrefix(entry.Name(), asideFile(filepath.Base(live), ""))
		if ok && protocol.ValidCopyID(id) {
			undos[id] = filepath.Join(filepath.Dir(live), entry.Name())
		}
	}
	return undos
}

// moveUndo keeps the file aside next to the database as the undo of id.
func (e *sqliteEngine) moveUndo(aside, id string) error {
	root, _, err := e.folder()
	if err != nil {
		return err
	}
	defer root.Close()
	return e.keepAside(root, aside, id)
}

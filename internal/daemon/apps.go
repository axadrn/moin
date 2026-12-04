package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/axadrn/moin/protocol"
)

// Every app lives in <state dir>/apps/<app>:
//
//	app.env                    the app's env, the values as they are now, 0600
//	releases/<n>/src           the source of deploy n
//	releases/<n>/base.json     the compose file as moin read it
//	releases/<n>/compose.json  the compose project moin runs, 0600
//	releases/<n>/.env          a copy of the source's .env, when it has one
//	releases/<n>/release.json  its kind, its record and what moin found (releaseJSON)
//	releases/<n>/deploy.log    what the deploy printed (deploys.go)
//	app.json                   what moin knows about the app (App)
//	volumes/                   bind mounts that are not part of the repo
//
// compose.json is the user's compose.yml after `docker compose config`, with
// each ${VAR} kept, image tags per release and the data mounts filled in;
// the main service of a compose file moin made reads app.env (finish).
// Every compose command on it reads .env and app.env (composeArgs), so
// Docker fills in ${VAR} when it starts the containers, and no file but
// app.env holds a value of the env.
// Starting an old compose.json again is a rollback: same images, the env
// as it is now.
const (
	maxSourceSize = 200 << 20
	// waitTimeout is how long compose waits for the services to run and be
	// healthy: a JVM app with a healthcheck takes a minute or more on its
	// first start.
	waitTimeout = 120 * time.Second
)

// apps runs the deploys, logs and removals of the apps on this server.
type apps struct {
	dir string
	// backups copies the databases before a deploy changes them.
	backups *backups
	// proxyMode is "direct" or "tunnel", from the server config.
	proxyMode func() string
	// envMu keeps the changes of env files in a row.
	envMu sync.Mutex

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func newApps(dir string) *apps {
	a := &apps{dir: filepath.Join(dir, "apps"), locks: map[string]*sync.Mutex{}}
	a.backups = newBackups(a)
	// The tunnel is in the config, read each time, so a change by
	// another command counts at once. "" when the config cannot be read.
	a.proxyMode = func() string {
		config, _, err := loadSecurity(dir)
		if err != nil {
			return ""
		}
		s := &security{apps: a, config: config}
		return s.proxyMode()
	}
	return a
}

func (a *apps) lockFile(app string) string {
	return filepath.Join(filepath.Dir(a.dir), "locks", app+".lock")
}

// lock serializes everything that touches one app: in this process, and
// with a file lock across the daemon and every command over SSH.
func (a *apps) lock(app string) func() {
	a.mu.Lock()
	lock := a.locks[app]
	if lock == nil {
		lock = &sync.Mutex{}
		a.locks[app] = lock
	}
	a.mu.Unlock()
	lock.Lock()
	unlockFile, err := fileLock(a.lockFile(app))
	if err != nil {
		slog.Warn("lock the app across commands", "app", app, "error", err)
		return lock.Unlock
	}
	return func() {
		unlockFile()
		lock.Unlock()
	}
}

func (a *apps) appDir(app string) string { return filepath.Join(a.dir, app) }

// tempDir is the daemon's own folder for copies and checks, which no app
// mounts: an app name never starts with a dot.
func (a *apps) tempDir() string { return filepath.Join(a.dir, ".tmp") }

func (a *apps) releaseDir(app string, number int) string {
	return filepath.Join(a.appDir(app), "releases", strconv.Itoa(number))
}

func (a *apps) current(app string) int {
	state, _ := a.load(app)
	return state.Current
}

// logs returns the last lines of every container of the app.
func (a *apps) logs(ctx context.Context, request protocol.LogsRequest) (protocol.LogsResult, error) {
	if !protocol.ValidAppName(request.App) {
		return protocol.LogsResult{}, errors.New("invalid app name")
	}
	tail := min(max(request.Tail, 1), 1000)
	output, err := a.output(ctx, "docker", "compose", "-p", a.projectOf(request.App), "logs", "--no-color", "--timestamps", "--tail", strconv.Itoa(tail))
	if err != nil {
		return protocol.LogsResult{}, err
	}
	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = []string{}
	}
	return protocol.LogsResult{Lines: lines}, nil
}

// remove stops the app and deletes its containers, images and releases. The
// volumes stay, so the data survives. Its backups stop; what is in the
// bucket stays there. It leaves its networks, and names those no app is
// on any more, which go.
func (a *apps) remove(ctx context.Context, app string) ([]string, error) {
	if !protocol.ValidAppName(app) {
		return nil, errors.New("invalid app name")
	}
	defer a.lock(app)()
	networks := a.networkList(app)
	// By the project's name only: compose finds the containers, networks
	// and images by their labels and reads no compose file, so a ${VAR}
	// the env no longer has cannot stop the removal.
	err := a.downProject(ctx, a.projectOf(app), "--rmi", "all", "--remove-orphans")
	if err != nil {
		return nil, err
	}
	_ = os.RemoveAll(filepath.Join(a.appDir(app), "releases"))
	// Its containers are gone. The names of its volumes stay with the
	// volumes, and its images stay listed, as before app.json. Its
	// domains and its password go: nothing runs that reads them, and a
	// domain is free for another app. What it follows goes too, so no
	// push brings the app back.
	err = a.change(app, func(state *App) error {
		*state = App{Volumes: state.Volumes, Images: state.Images}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// It left its networks with its containers. One no app is on goes.
	unlock, err := fileLock(a.networksLockFile())
	if err != nil {
		return nil, err
	}
	defer unlock()
	gone := a.pruneLocked(ctx, networks)
	// Its env and its routes go with it too.
	_ = os.Remove(a.routesFile(app))
	_ = os.Remove(a.envFile(app))
	// And the deploy key of the branch it followed.
	_ = a.removeDeployKey(app)
	return gone, nil
}

// stop stops the containers of the app's current release. Their restart
// policy is unless-stopped, so they stay stopped after a reboot.
func (a *apps) stop(ctx context.Context, app string) error {
	if !protocol.ValidAppName(app) {
		return errors.New("invalid app name")
	}
	defer a.lock(app)()
	current := a.current(app)
	if current == 0 {
		return errors.New("the app has no release on this server")
	}
	if _, err := a.output(ctx, "docker", a.composeArgs(app, a.composeJSON(app), "stop")...); err != nil {
		return err
	}
	// Stopped on purpose: the watchers show it as stopped, not as a
	// problem, until a deploy starts it again.
	return a.change(app, func(state *App) error {
		state.Stopped = true
		return nil
	})
}

// stoppedOnPurpose says whether `moin stop` stopped the app.
func (a *apps) stoppedOnPurpose(app string) bool {
	state, _ := a.load(app)
	return state.Stopped
}

// composeJSON is the compose.json moin runs for the app's live deploy.
func (a *apps) composeJSON(app string) string {
	return filepath.Join(a.releaseDir(app, a.current(app)), "compose.json")
}

// live is what moin found in an app's live deploy, nothing before the
// first.
func (a *apps) live(app string) protocol.Detected {
	current := a.current(app)
	if current == 0 {
		return protocol.Detected{}
	}
	release, _ := readRelease(a.releaseDir(app, current))
	return release.Detected
}

func saveJSON(path string, value any) {
	body, err := json.Marshal(value)
	if err == nil {
		_ = os.WriteFile(path, body, 0o600)
	}
}

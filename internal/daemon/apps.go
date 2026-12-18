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

const (
	maxSourceSize = 200 << 20
	waitTimeout   = 120 * time.Second
)

type apps struct {
	dir       string
	backups   *backups
	proxyMode func() string
	envMu     sync.Mutex

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func newApps(dir string) *apps {
	a := &apps{dir: filepath.Join(dir, "apps"), locks: map[string]*sync.Mutex{}}
	a.backups = newBackups(a)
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

func (a *apps) tempDir() string { return filepath.Join(a.dir, ".tmp") }

func (a *apps) releaseDir(app string, number int) string {
	return filepath.Join(a.appDir(app), "releases", strconv.Itoa(number))
}

func (a *apps) current(app string) int {
	state, _ := a.load(app)
	return state.Current
}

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

func (a *apps) remove(ctx context.Context, app string) ([]string, error) {
	if !protocol.ValidAppName(app) {
		return nil, errors.New("invalid app name")
	}
	defer a.lock(app)()
	networks := a.networkList(app)
	err := a.downProject(ctx, a.projectOf(app), "--rmi", "all", "--remove-orphans")
	if err != nil {
		return nil, err
	}
	_ = os.RemoveAll(filepath.Join(a.appDir(app), "releases"))
	err = a.change(app, func(state *App) error {
		*state = App{Volumes: state.Volumes, Images: state.Images}
		return nil
	})
	if err != nil {
		return nil, err
	}
	unlock, err := fileLock(a.networksLockFile())
	if err != nil {
		return nil, err
	}
	defer unlock()
	gone := a.pruneLocked(ctx, networks)
	_ = os.Remove(a.routesFile(app))
	_ = os.Remove(a.envFile(app))
	_ = a.removeDeployKey(app)
	return gone, nil
}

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
	return a.change(app, func(state *App) error {
		state.Stopped = true
		return nil
	})
}

func (a *apps) stoppedOnPurpose(app string) bool {
	state, _ := a.load(app)
	return state.Stopped
}

func (a *apps) composeJSON(app string) string {
	return filepath.Join(a.releaseDir(app, a.current(app)), "compose.json")
}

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

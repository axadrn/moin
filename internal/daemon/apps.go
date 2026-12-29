package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/axadrn/moin/protocol"
)

const (
	maxSourceSize = 200 << 20
	waitTimeout   = 120 * time.Second
)

type apps struct {
	dir string

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func newApps(dir string) *apps {
	return &apps{dir: filepath.Join(dir, "apps"), locks: map[string]*sync.Mutex{}}
}

func (a *apps) lockFile(app string) string {
	return filepath.Join(filepath.Dir(a.dir), "locks", app+".lock")
}

func (a *apps) lockApp(app string) (func(), error) {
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
		lock.Unlock()
		return nil, fmt.Errorf("lock %s: %w", app, err)
	}
	return func() {
		unlockFile()
		lock.Unlock()
	}, nil
}

func (a *apps) queueFile() string { return a.lockFile("_deploys") }

func (a *apps) takeTurn(ctx context.Context, app string, logf func(string, ...any)) (done func(), err error) {
	done, free := tryFileLock(a.queueFile())
	if !free {
		running, _ := os.ReadFile(a.queueFile())
		logf("waiting: this server deploys %s first", cmp.Or(string(running), "another app"))
		if done, err = waitForLock(ctx, a.queueFile()); err != nil {
			return nil, fmt.Errorf("wait for the deploy before this one: %w", err)
		}
	}
	if err := os.WriteFile(a.queueFile(), []byte(app), 0o600); err != nil {
		done()
		return nil, err
	}
	return done, nil
}

func waitForLock(ctx context.Context, name string) (unlock func(), err error) {
	file, err := openLock(name)
	if err != nil {
		return nil, err
	}
	got := make(chan error)
	go func() {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
		select {
		case got <- err:
		case <-ctx.Done():
			file.Close()
		}
	}()
	select {
	case err := <-got:
		if err != nil {
			file.Close()
			return nil, err
		}
		return func() { file.Close() }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (a *apps) appDir(app string) string { return filepath.Join(a.dir, app) }

func (a *apps) tempDir() string { return filepath.Join(a.dir, ".tmp") }

func (a *apps) deploysDir(app string) string { return filepath.Join(a.appDir(app), "deploys") }

func (a *apps) deployDir(app string, number int) string {
	return filepath.Join(a.deploysDir(app), strconv.Itoa(number))
}

func (a *apps) currentDeploy(app string) (int, error) {
	state, err := a.load(app)
	if err != nil {
		return 0, fmt.Errorf("read %s app state: %w", app, err)
	}
	return state.Current, nil
}

func (a *apps) current(app string) int {
	current, err := a.currentDeploy(app)
	if err != nil {
		slog.Warn("read app state", "app", app, "error", err)
	}
	return current
}

func (a *apps) remove(ctx context.Context, app string) ([]string, error) {
	if err := protocol.CheckName(app); err != nil {
		return nil, err
	}
	unlockApp, err := a.lockApp(app)
	if err != nil {
		return nil, err
	}
	defer unlockApp()
	networks := a.networkList(app)
	err = a.downProject(ctx, app, "--rmi", "all", "--remove-orphans")
	if err != nil {
		return nil, err
	}
	removeErr := os.RemoveAll(a.deploysDir(app))
	err = a.change(app, func(state *App) error {
		*state = App{Images: state.Images}
		return nil
	})
	if err != nil {
		return nil, errors.Join(err, removeErr)
	}
	removeErr = errors.Join(removeErr, a.finishRestores(app, "the app was removed"))
	unlock, err := fileLock(a.networksLockFile())
	if err != nil {
		return nil, errors.Join(err, removeErr)
	}
	defer unlock()
	gone := a.pruneLocked(ctx, networks)
	removeErr = errors.Join(
		removeErr,
		removeIfExists(a.routesFile(app)),
		removeIfExists(a.envFile(app)),
		a.removeDeployKey(app),
	)
	return gone, removeErr
}

func (a *apps) stop(ctx context.Context, app string) error {
	unlock, err := a.lockApp(app)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := a.output(ctx, "docker", a.composeArgs(app, a.composeJSON(app), "stop")...); err != nil {
		return err
	}
	return a.change(app, func(state *App) error {
		state.Stopped = true
		return nil
	})
}

func (a *apps) stoppedOnPurpose(app string) bool {
	state, err := a.load(app)
	if err != nil {
		slog.Warn("read app state", "app", app, "error", err)
	}
	return state.Stopped
}

func (a *apps) composeJSON(app string) string {
	return filepath.Join(a.deployDir(app, a.current(app)), "compose.json")
}

func (a *apps) live(app string) protocol.Detected {
	current := a.current(app)
	if current == 0 {
		return protocol.Detected{}
	}
	saved, _ := readDeploy(a.deployDir(app, current))
	return saved.Detected
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func saveJSON(path string, value any) error {
	return writeState(path, value)
}

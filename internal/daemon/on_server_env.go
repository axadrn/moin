package daemon

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/dotenv"
	"github.com/axadrn/moin/protocol"
)

type EnvSaved struct {
	dotenv.Change
	Live bool `json:"live"`
}

func ValidEnvName(name string) bool { return dotenv.ValidKey(name) }

func EnvNamesOnServer(dir, app string) ([]string, error) {
	a := newApps(dir)
	if err := protocol.CheckName(app); err != nil {
		return nil, err
	}
	env, err := readEnvFile(a.envFile(app))
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, a.mustHave(app)
	}
	if err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(env)), nil
}

func SetEnvOnServer(dir, app, text string) (EnvSaved, error) {
	set, err := dotenv.Parse(text)
	if err != nil {
		return EnvSaved{}, err
	}
	return newApps(dir).saveEnv(app, func(env map[string]string) { maps.Copy(env, set) })
}

func SetEnvVarOnServer(dir, app, name, value string) (EnvSaved, error) {
	return newApps(dir).saveEnv(app, func(env map[string]string) { env[name] = value })
}

func RemoveEnvVarOnServer(dir, app, name string) (EnvSaved, error) {
	a := newApps(dir)
	if err := protocol.CheckName(app); err != nil {
		return EnvSaved{}, err
	}
	if !exists(a.envFile(app)) {
		if err := a.mustHave(app); err != nil {
			return EnvSaved{}, err
		}
	}
	return a.saveEnv(app, func(env map[string]string) { delete(env, name) })
}

func (a *apps) saveEnv(app string, change func(env map[string]string)) (EnvSaved, error) {
	if err := protocol.CheckName(app); err != nil {
		return EnvSaved{}, err
	}
	unlock, err := a.lockApp(app)
	if err != nil {
		return EnvSaved{}, err
	}
	defer unlock()
	oldRaw, readErr := os.ReadFile(a.envFile(app))
	hadEnv := readErr == nil
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return EnvSaved{}, readErr
	}
	old, err := a.env(app)
	if err != nil {
		return EnvSaved{}, err
	}
	next := maps.Clone(old)
	change(next)
	for name, value := range next {
		if !ValidEnvName(name) {
			safe, _, _ := strings.Cut(name, "=")
			return EnvSaved{}, fmt.Errorf("%q is not an env name: letters, digits and _, like DATABASE_URL", safe)
		}
		if name == protocol.CommitVar || name == protocol.TagVar {
			return EnvSaved{}, fmt.Errorf("%s is set by the server on each deploy, so it cannot be an env var here", name)
		}
		if strings.IndexByte(value, 0) >= 0 {
			return EnvSaved{}, fmt.Errorf("%s contains a NUL byte, nothing changed", name)
		}
	}
	saved := EnvSaved{Change: dotenv.Diff(old, next), Live: a.current(app) > 0}
	if saved.None() {
		return saved, nil
	}
	if err := writeEnv(a.envFile(app), next); err != nil {
		return saved, err
	}
	if saved.Live {
		if err := a.change(app, func(state *App) error { markPending(state, "env"); return nil }); err != nil {
			return EnvSaved{}, errors.Join(err, a.restoreEnvFile(app, oldRaw, hadEnv))
		}
	}
	return saved, nil
}

func (a *apps) restoreEnvFile(app string, body []byte, had bool) error {
	if had {
		return writeWhole(a.envFile(app), body)
	}
	err := os.Remove(a.envFile(app))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

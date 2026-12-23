package daemon

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/axadrn/moin/internal/dotenv"
	"github.com/axadrn/moin/protocol"
)

type EnvSaved struct {
	dotenv.Change
	Live bool `json:"live"`
}

func ValidEnvName(name string) bool { return envNamePattern.MatchString(name) }

func EnvNamesHere(dir, app string) ([]string, error) {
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

func SetEnvHere(dir, app, text string) (EnvSaved, error) {
	set, err := dotenv.Parse(text)
	if err != nil {
		return EnvSaved{}, err
	}
	return newApps(dir).saveEnv(app, func(env map[string]string) { maps.Copy(env, set) })
}

func SetEnvVarHere(dir, app, name, value string) (EnvSaved, error) {
	return newApps(dir).saveEnv(app, func(env map[string]string) { env[name] = value })
}

func RemoveEnvVarHere(dir, app, name string) (EnvSaved, error) {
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
	old, err := a.env(app)
	if err != nil {
		return EnvSaved{}, err
	}
	next := maps.Clone(old)
	change(next)
	for name := range next {
		if !ValidEnvName(name) {
			return EnvSaved{}, fmt.Errorf("%q is not an env name: letters, digits and _, like DATABASE_URL", name)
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
		if err := a.change(app, func(state *App) error {
			state.NeedsRestart = true
			return nil
		}); err != nil {
			return saved, err
		}
	}
	return saved, nil
}

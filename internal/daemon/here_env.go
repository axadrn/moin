package daemon

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/axadrn/moin/internal/dotenv"
)

// The env of an app works before its first deploy too: an app that needs
// DATABASE_URL to start gets it first. So these check the app's name,
// not that it runs.

// EnvSaved is what a change of the env did, by name, and whether the app
// runs a release that starts again with it. Before the first deploy it
// does not: the env waits for that deploy.
type EnvSaved struct {
	dotenv.Change
	Live bool `json:"live"`
}

// ValidEnvName reports whether name can name an env var, like
// DATABASE_URL.
func ValidEnvName(name string) bool { return envNamePattern.MatchString(name) }

// EnvNamesHere names the app's env vars, never a value.
func EnvNamesHere(dir, app string) ([]string, error) {
	a := newApps(dir)
	if err := checkAppName(app); err != nil {
		return nil, err
	}
	env, err := readEnvFile(a.envFile(app))
	if errors.Is(err, os.ErrNotExist) {
		// No env yet: an app that runs has none, any other is not here.
		return []string{}, a.mustHave(app)
	}
	if err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(env)), nil
}

// SetEnvHere sets each env var of the .env text and says what changed,
// by name. Names not in the text stay. The app takes it on its next start.
func SetEnvHere(dir, app, text string) (EnvSaved, error) {
	set, err := dotenv.Parse(text)
	if err != nil {
		return EnvSaved{}, err
	}
	return newApps(dir).saveEnv(app, func(env map[string]string) { maps.Copy(env, set) })
}

// SetEnvVarHere sets one env var of the app, the others stay.
func SetEnvVarHere(dir, app, name, value string) (EnvSaved, error) {
	return newApps(dir).saveEnv(app, func(env map[string]string) { env[name] = value })
}

// RemoveEnvVarHere removes one env var of the app, the others stay. An
// app with neither env nor release is not on this server.
func RemoveEnvVarHere(dir, app, name string) (EnvSaved, error) {
	a := newApps(dir)
	if err := checkAppName(app); err != nil {
		return EnvSaved{}, err
	}
	if !exists(a.envFile(app)) {
		if err := a.mustHave(app); err != nil {
			return EnvSaved{}, err
		}
	}
	return a.saveEnv(app, func(env map[string]string) { delete(env, name) })
}

// saveEnv writes the env after change changed a copy of it, when that
// changes anything.
func (a *apps) saveEnv(app string, change func(env map[string]string)) (EnvSaved, error) {
	if err := checkAppName(app); err != nil {
		return EnvSaved{}, err
	}
	a.envMu.Lock()
	defer a.envMu.Unlock()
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
	return saved, writeEnv(a.envFile(app), next)
}

package daemon

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/axadrn/moin/catalog"
	"github.com/axadrn/moin/internal/dotenv"
	"github.com/axadrn/moin/protocol"
)

func (a *apps) envFile(app string) string { return filepath.Join(a.appDir(app), "app.env") }

func (a *apps) env(app string) (map[string]string, error) {
	env, err := readEnvFile(a.envFile(app))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	return env, err
}

func (a *apps) setEnv(request protocol.EnvSet) (protocol.AppEnv, error) {
	if !protocol.ValidAppName(request.App) {
		return protocol.AppEnv{}, errors.New("invalid app name")
	}
	a.envMu.Lock()
	defer a.envMu.Unlock()
	env, err := a.env(request.App)
	if err != nil {
		return protocol.AppEnv{}, err
	}
	for key, value := range request.Set {
		if !envNamePattern.MatchString(key) {
			return protocol.AppEnv{}, fmt.Errorf("invalid env key %q", key)
		}
		env[key] = value
	}
	for _, key := range request.Remove {
		delete(env, key)
	}
	if err := writeEnv(a.envFile(request.App), env); err != nil {
		return protocol.AppEnv{}, err
	}
	slog.Info("env set", "app", request.App, "set", slices.Sorted(maps.Keys(request.Set)), "removed", request.Remove)
	return a.envKeys(request.App), nil
}

func (a *apps) makeSecrets(app, slug string) error {
	compose, ok := catalog.Compose(slug)
	if !ok {
		return fmt.Errorf("the catalog of this daemon has no %s: update the daemon", slug)
	}
	a.envMu.Lock()
	defer a.envMu.Unlock()
	env, err := a.env(app)
	if err != nil {
		return err
	}
	made := []string{}
	for _, name := range catalog.Secrets(compose) {
		if _, ok := env[name]; !ok {
			env[name] = catalog.NewSecret(name)
			made = append(made, name)
		}
	}
	if len(made) == 0 {
		return nil
	}
	err = writeEnv(a.envFile(app), env)
	if err != nil {
		return err
	}
	slog.Info("secrets made", "app", app, "keys", made)
	return nil
}

func (a *apps) envKeys(app string) protocol.AppEnv {
	keys := protocol.AppEnv{Keys: []string{}}
	info, err := os.Stat(a.envFile(app))
	if err != nil {
		return keys
	}
	keys.ChangedAt = info.ModTime().UTC()
	env, err := a.env(app)
	if err != nil {
		slog.Warn("read the env file", "app", app, "error", err)
		return keys
	}
	keys.Keys = slices.Sorted(maps.Keys(env))
	return keys
}

func (a *apps) allEnvKeys() map[string]protocol.AppEnv {
	entries, _ := os.ReadDir(a.dir)
	all := map[string]protocol.AppEnv{}
	for _, entry := range entries {
		if entry.IsDir() && protocol.ValidAppName(entry.Name()) {
			all[entry.Name()] = a.envKeys(entry.Name())
		}
	}
	return all
}

func (a *apps) ensureEnv(app string) error {
	a.envMu.Lock()
	defer a.envMu.Unlock()
	if exists(a.envFile(app)) {
		return nil
	}
	return writeEnv(a.envFile(app), map[string]string{})
}

func readEnvFile(file string) (map[string]string, error) {
	body, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	env, err := dotenv.Parse(string(body))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return env, nil
}

func writeEnv(file string, env map[string]string) error {
	return writeWhole(file, []byte(dotenv.Format(env)))
}

func (a *apps) envArgs(app, dir string) []string {
	var args []string
	for _, file := range []string{filepath.Join(dir, ".env"), a.envFile(app)} {
		if exists(file) {
			args = append(args, "--env-file", file)
		}
	}
	return args
}

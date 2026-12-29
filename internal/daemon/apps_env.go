package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/axadrn/moin/internal/dotenv"
)

func (a *apps) envFile(app string) string { return filepath.Join(a.appDir(app), "app.env") }

func (a *apps) env(app string) (map[string]string, error) {
	env, err := readEnvFile(a.envFile(app))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	return env, err
}

func (a *apps) ensureEnv(app string) error {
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

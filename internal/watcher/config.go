package watcher

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"os"
	"regexp"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
	"gopkg.in/yaml.v3"
)

const DefaultConfig = "/etc/" + build.Name + "/watcher.yml"

type Config struct {
	Password string              `yaml:"password"`
	Servers  map[string]string   `yaml:"servers"`
	Alerts   []alert.Destination `yaml:"alerts"`
}

const minPassword = 16

var serverName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@._-]{0,126}$`)

func LoadConfig(path string) (Config, error) {
	var config Config
	info, err := os.Stat(path)
	if err != nil {
		return config, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return config, fmt.Errorf("%s holds tokens, only its owner may read it: chmod 600 %s", path, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return config, err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&config); err != nil {
		return config, fmt.Errorf("%s: %w", path, err)
	}
	if err := config.check(); err != nil {
		return config, fmt.Errorf("%s: %w", path, err)
	}
	return config, nil
}

func (c Config) check() error {
	if len(c.Password) < minPassword {
		return fmt.Errorf("the password needs at least %d characters, the pages ask for it", minPassword)
	}
	for _, d := range c.Alerts {
		if err := alert.Check(d); err != nil {
			return err
		}
	}
	seen := map[string]string{}
	for name, token := range c.Servers {
		if err := CheckName(name); err != nil {
			return err
		}
		if len(token) < 16 {
			return fmt.Errorf("the token of %s is too short; make one with `%s watcher token --server %s`", name, build.Name, name)
		}
		if other, ok := seen[token]; ok {
			return fmt.Errorf("%s and %s have the same token", other, name)
		}
		seen[token] = name
	}
	return nil
}

func CheckName(name string) error {
	if !serverName.MatchString(name) {
		return fmt.Errorf("%q is not a server name: letters, digits, dots, dashes, underscores and @", name)
	}
	return nil
}

func NewToken() string {
	return rand.Text()
}

package watcher

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"os"
	"regexp"
	"strings"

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

func renameInConfig(path, old, name string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	key := serverKey(&doc, old)
	if key == nil {
		return fmt.Errorf("%s has no server %s", path, old)
	}
	lines := strings.SplitAfter(string(data), "\n")
	line := lines[key.Line-1]
	at := key.Column - 1
	if key.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0 {
		at++
	}
	if at > len(line) || !strings.HasPrefix(line[at:], old) {
		return fmt.Errorf("%s: the name %s is not where it should be", path, old)
	}
	written := name
	if key.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) == 0 {
		out, err := yaml.Marshal(name)
		if err != nil {
			return err
		}
		written = strings.TrimSuffix(string(out), "\n")
	}
	lines[key.Line-1] = line[:at] + written + line[at+len(old):]
	temp := path + ".tmp"
	if err := os.WriteFile(temp, []byte(strings.Join(lines, "")), 0o600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

func serverKey(doc *yaml.Node, old string) *yaml.Node {
	if len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "servers" {
			continue
		}
		servers := root.Content[i+1]
		for j := 0; j+1 < len(servers.Content); j += 2 {
			if servers.Content[j].Value == old {
				return servers.Content[j]
			}
		}
	}
	return nil
}

func NewToken() string {
	return rand.Text()
}

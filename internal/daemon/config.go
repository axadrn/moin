package daemon

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"filippo.io/age"
	"gopkg.in/yaml.v3"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
)

const DefaultConfigFile = "/etc/" + build.Name + "/config.yml"

func ConfigFile() string {
	if file := build.Getenv("CONFIG"); file != "" {
		return file
	}
	return DefaultConfigFile
}

type Config struct {
	Name         string              `yaml:"name,omitempty"`
	Watchers     []Watcher           `yaml:"watchers,omitempty"`
	Alerts       []alert.Destination `yaml:"alerts,omitempty"`
	Bucket       *Bucket             `yaml:"bucket,omitempty"`
	BackupKey    *BackupKey          `yaml:"backup_key,omitempty"`
	Backups      Backups             `yaml:"backups,omitempty"`
	Mounts       []string            `yaml:"mounts,omitempty"`
	ServerAccess bool                `yaml:"server_access,omitempty"`
	Security     *SecurityConfig     `yaml:"security,omitempty"`
}

type Watcher struct {
	URL   string `yaml:"url" json:"url"`
	Token string `yaml:"token" json:"token"`
}

type SecurityConfig struct {
	SSHOnTailscale bool   `yaml:"ssh_on_tailscale,omitempty"`
	Firewall       bool   `yaml:"firewall,omitempty"`
	TunnelToken    string `yaml:"tunnel_token,omitempty"`
}

func loadSecurity() (config SecurityConfig, set bool, err error) {
	whole, err := readConfig()
	if err != nil || whole.Security == nil {
		return SecurityConfig{}, false, err
	}
	return *whole.Security, true, nil
}

func (c SecurityConfig) proxyMode() string {
	if c.TunnelToken != "" {
		return "tunnel"
	}
	return "direct"
}

func tunnelOn() bool {
	config, _, _ := loadSecurity()
	return config.TunnelToken != ""
}

func (c Config) cloud() *Watcher {
	for _, watcher := range c.Watchers {
		if strings.TrimRight(watcher.URL, "/") == build.CloudURL() {
			return &watcher
		}
	}
	return nil
}

type Bucket struct {
	Endpoint  string `yaml:"endpoint,omitempty" json:"endpoint,omitempty"`
	Region    string `yaml:"region,omitempty" json:"region,omitempty"`
	Bucket    string `yaml:"bucket" json:"bucket"`
	Path      string `yaml:"path,omitempty" json:"path,omitempty"`
	AccessKey string `yaml:"access_key" json:"access_key"`
	SecretKey string `yaml:"secret_key" json:"secret_key,omitempty"`
	Locked    bool   `yaml:"locked,omitempty" json:"locked"`
}

type BackupKey struct {
	Public    string `yaml:"public" json:"public"`
	Confirmed bool   `yaml:"confirmed,omitempty" json:"confirmed"`
}

type Backups struct {
	Apps map[string]Schedule `yaml:"apps,omitempty"`
}

type Schedule struct {
	Every string `yaml:"every,omitempty"`
	Keep  string `yaml:"keep,omitempty"`
}

const (
	defaultEvery = time.Hour
	defaultKeep  = 7 * day
	minEvery     = 5 * time.Minute
	minKeep      = day
)

func span(word string) (time.Duration, error) {
	if len(word) < 2 {
		return 0, fmt.Errorf("%q is not a time span like 15m, 1h or 7d", word)
	}
	unit, ok := map[byte]time.Duration{'m': time.Minute, 'h': time.Hour, 'd': day}[word[len(word)-1]]
	number, err := strconv.Atoi(word[:len(word)-1])
	if !ok || err != nil || number < 1 || number > 10000 {
		return 0, fmt.Errorf("%q is not a time span like 15m, 1h or 7d", word)
	}
	return time.Duration(number) * unit, nil
}

func (c Config) schedule(app string) (every, keep time.Duration) {
	every, keep = defaultEvery, defaultKeep
	own := c.Backups.Apps[app]
	if d, err := span(own.Every); err == nil {
		every = d
	}
	if d, err := span(own.Keep); err == nil {
		keep = d
	}
	return every, keep
}

func (c Config) check() error {
	for app, schedule := range c.Backups.Apps {
		where := "backups of " + app
		for _, word := range []string{schedule.Every, schedule.Keep} {
			if _, err := span(word); word != "" && err != nil {
				return fmt.Errorf("%s: %w", where, err)
			}
		}
		if every, err := span(schedule.Every); err == nil && every < minEvery {
			return fmt.Errorf("%s: every %s is too often, the least is 5m", where, schedule.Every)
		}
		if keep, err := span(schedule.Keep); err == nil && keep < minKeep {
			return fmt.Errorf("%s: keep %s is too short, the least is 1d", where, schedule.Keep)
		}
	}
	if b := c.Bucket; b != nil && (b.Bucket == "" || b.AccessKey == "" || b.SecretKey == "") {
		return errors.New("bucket: it needs bucket, access_key and secret_key")
	}
	if c.BackupKey != nil {
		if _, err := age.ParseHybridRecipient(c.BackupKey.Public); err != nil {
			return errors.New("backup_key: public is not the public half of a post-quantum backup key, like age1pq1…")
		}
	}
	return nil
}

func LoadConfig() (Config, error) {
	config, err := readConfig()
	if err != nil {
		return Config{}, err
	}
	return named(config), nil
}

func named(config Config) Config {
	if config.Name == "" {
		config.Name, _ = os.Hostname()
	}
	return config
}

func readConfig() (Config, error) {
	var config Config
	body, err := os.ReadFile(ConfigFile())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(body))
	decoder.KnownFields(true)
	if err := decoder.Decode(&config); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("%s: %w", ConfigFile(), err)
	}
	if key := config.BackupKey; key != nil && strings.HasPrefix(key.Public, "age1") && !strings.HasPrefix(key.Public, "age1pq1") {
		config.BackupKey = nil
	}
	if err := config.check(); err != nil {
		return Config{}, fmt.Errorf("%s: %w", ConfigFile(), err)
	}
	return config, nil
}

func keepComments(old, fresh *yaml.Node) {
	if old.Kind != fresh.Kind {
		return
	}
	fresh.HeadComment, fresh.LineComment, fresh.FootComment = old.HeadComment, old.LineComment, old.FootComment
	switch fresh.Kind {
	case yaml.SequenceNode:
		for index := range min(len(old.Content), len(fresh.Content)) {
			keepComments(old.Content[index], fresh.Content[index])
		}
	case yaml.MappingNode:
		for f := 0; f+1 < len(fresh.Content); f += 2 {
			for o := 0; o+1 < len(old.Content); o += 2 {
				if old.Content[o].Value == fresh.Content[f].Value {
					keepComments(old.Content[o], fresh.Content[f])
					keepComments(old.Content[o+1], fresh.Content[f+1])
				}
			}
		}
	}
}

func changeConfig(change func(*Config) error) error {
	if err := os.MkdirAll(filepath.Dir(ConfigFile()), 0o755); err != nil {
		return err
	}
	unlock, err := fileLock(configLockFile())
	if err != nil {
		return err
	}
	defer unlock()
	config, err := readConfig()
	if err != nil {
		return err
	}
	if err := change(&config); err != nil {
		return err
	}
	if err := config.check(); err != nil {
		return err
	}
	var fresh, old yaml.Node
	if err := fresh.Encode(config); err != nil {
		return err
	}
	if written, err := os.ReadFile(ConfigFile()); err == nil && yaml.Unmarshal(written, &old) == nil && len(old.Content) == 1 {
		keepComments(old.Content[0], &fresh)
		fresh.HeadComment = cmp.Or(old.HeadComment, fresh.HeadComment)
	}
	body, err := yaml.Marshal(&fresh)
	if err != nil {
		return err
	}
	return writeWhole(ConfigFile(), body)
}

func configLockFile() string {
	return ConfigFile() + ".lock"
}

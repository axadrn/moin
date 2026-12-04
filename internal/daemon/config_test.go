package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/protocol"
)

// useConfig points the config file at a temp file with body.
func useConfig(t *testing.T, body string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "config.yml")
	if body != "" {
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MOIN_CONFIG", file)
	return file
}

// The example in the comment of DefaultConfigFile reads as it is written.
func TestLoadConfig(t *testing.T) {
	useConfig(t, `
name: prod
watchers:
  - url: https://watcher.example.com
    token: t1
alerts:
  - kind: telegram
    token: bot
    chat_id: "42"
bucket:
  endpoint: https://s3.example.com
  region: auto
  bucket: backups
  path: moin
  access_key: key
  secret_key: secret
backups:
  every: 1d
  keep: 30d
  apps:
    shop:
      every: 15m
mounts: [/mnt/media]
`)
	config, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.Name != "prod" || config.Watchers[0].Token != "t1" || config.Alerts[0].ChatID != "42" || config.Bucket.SecretKey != "secret" || config.Mounts[0] != "/mnt/media" {
		t.Fatalf("config = %+v", config)
	}
	// An app takes what it sets and the default for the rest. The
	// server's own schedule from before reads, and counts no more.
	if every, keep := config.schedule("shop"); every != 15*time.Minute || keep != 7*day {
		t.Errorf("shop: every %s, keep %s", every, keep)
	}
	if every, keep := config.schedule("blog"); every != time.Hour || keep != 7*day {
		t.Errorf("blog: every %s, keep %s", every, keep)
	}
}

// A server without a config file has its hostname as name, no bucket,
// and copies hourly, kept a week, once it has one.
func TestConfigDefaults(t *testing.T) {
	useConfig(t, "")
	config, err := LoadConfig()
	hostname, _ := os.Hostname()
	if err != nil || config.Name != hostname || config.Bucket != nil {
		t.Fatalf("config = %+v, %v", config, err)
	}
	if every, keep := config.schedule("shop"); every != time.Hour || keep != 7*day {
		t.Errorf("every %s, keep %s", every, keep)
	}
}

// A typo in the config is an error that names it: it never changes how
// long copies are kept without a word.
func TestConfigMistakes(t *testing.T) {
	for body, want := range map[string]string{
		"backups: {apps: {shop: {keep: 7}}}":          `"7" is not a time span`,
		"backups: {apps: {shop: {every: 1w}}}":        `"1w" is not a time span`,
		"backups: {apps: {shop: {every: 1m}}}":        "too often",
		"backups: {apps: {shop: {keep: forever}}}":    "backups of shop",
		"bucket: {bucket: b}":                         "access_key and secret_key",
		"watchers: [{token: t}]":                      "no url",
		"name: [":                                     "config.yml",
		"backups: {every: 1h, keeps: 7d}\nname: prod": "field keeps not found",
	} {
		useConfig(t, body)
		_, err := LoadConfig()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", body, err, want)
		}
	}
}

// A typo in the config stops nothing: the last good config keeps working,
// and the mistake is known.
func TestAMistakeKeepsTheLastGoodConfig(t *testing.T) {
	good := "name: prod\nbucket:\n  bucket: b\n  access_key: k\n  secret_key: s\nbackups:\n  apps:\n    shop:\n      keep: 30d\n"
	file := useConfig(t, good)
	b := newBackups(newApps(t.TempDir()))
	if !b.on() {
		t.Fatal("no bucket")
	}
	os.WriteFile(file, []byte(strings.Replace(good, "keep:", "kep:", 1)), 0o600)
	config, mistake := b.configNow()
	if mistake == nil || !strings.Contains(mistake.Error(), "kep") {
		t.Fatalf("the mistake: %v", mistake)
	}
	if _, keep := config.schedule("shop"); config.Bucket == nil || keep != 30*day || !b.on() {
		t.Fatalf("the last good config is gone: %+v", config)
	}
	if _, _, err := b.where("shop", protocol.Database{Path: "/data/app.db"}, "prod"); err != nil {
		t.Fatalf("copies stop: %v", err)
	}
	os.WriteFile(file, []byte(good), 0o600)
	if _, mistake := b.configNow(); mistake != nil {
		t.Fatalf("after the fix: %v", mistake)
	}
	// A command that never read a good config says the mistake, not "no bucket".
	os.WriteFile(file, []byte("bucket: [\n"), 0o600)
	fresh := newBackups(newApps(t.TempDir()))
	if _, _, err := fresh.where("shop", protocol.Database{Path: "/data/app.db"}, "prod"); err == nil || errors.Is(err, errNoBucket) {
		t.Fatalf("a config that never read: %v", err)
	}
}

// A schedule that copies too often or keeps too short is a mistake, not
// silently another schedule.
func TestScheduleLimits(t *testing.T) {
	for body, want := range map[string]string{
		"backups:\n  apps:\n    shop:\n      every: 1m\n": "every 1m is too often",
		"backups:\n  apps:\n    shop:\n      keep: 12h\n": "keep 12h is too short, the least is 1d",
		"backups:\n  apps:\n    shop:\n      keep: 5m\n":  "backups of shop: keep 5m is too short",
	} {
		useConfig(t, body)
		if _, err := LoadConfig(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", body, err)
		}
	}
	useConfig(t, "backups:\n  every: 5m\n  keep: 1d\n")
	if _, err := LoadConfig(); err != nil {
		t.Errorf("the least of both: %v", err)
	}
}

// What a command changes in the config leaves your comments where they
// are, and never writes the hostname down as the server's name.
func TestChangeConfigKeepsCommentsAndNoHostname(t *testing.T) {
	file := useConfig(t, `# The config of our server.

# Where the backups go.
bucket:
  bucket: b # ours
  access_key: k
  secret_key: s
backups:
  # The shop changes all day.
  apps:
    shop:
      every: 15m # often
`)
	address := fakeWatcher(t, "t")
	if err := ConnectWatcherHere(t.Context(), t.TempDir(), Watcher{URL: address, Token: "t"}); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(file)
	for _, kept := range []string{"# The config of our server.", "# Where the backups go.", "bucket: b # ours", "# The shop changes all day.", "every: 15m # often", "url: " + address} {
		if !strings.Contains(string(body), kept) {
			t.Errorf("%q is gone:\n%s", kept, body)
		}
	}
	if strings.Contains(string(body), "name:") {
		t.Errorf("the hostname was written down as the name:\n%s", body)
	}
	if config, err := LoadConfig(); err != nil || config.Name == "" || config.Backups.Apps["shop"].Every != "15m" {
		t.Fatalf("read back: %+v %v", config, err)
	}
}

// changeConfig writes the file for root only, and it reads back the same.
func TestChangeConfig(t *testing.T) {
	file := useConfig(t, "")
	err := changeConfig(func(config *Config) error {
		config.Name = "prod"
		config.Alerts = []alert.Destination{{Kind: "webhook", URL: "https://example.com/hook"}}
		config.Bucket = &Bucket{Bucket: "b", AccessKey: "k", SecretKey: "s"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("config.yml: %v, %v", info, err)
	}
	again, err := LoadConfig()
	if err != nil || again.Bucket.SecretKey != "s" || again.Alerts[0].URL != "https://example.com/hook" {
		t.Fatalf("read back %+v, %v", again, err)
	}
	err = changeConfig(func(config *Config) error {
		config.Bucket = &Bucket{}
		return nil
	})
	if err == nil {
		t.Fatal("saved a bucket without keys")
	}
}

// Many changes at once each wait their turn: none is lost.
func TestChangeConfigAtOnce(t *testing.T) {
	useConfig(t, "")
	const changes = 30
	var wg sync.WaitGroup
	for n := range changes {
		wg.Go(func() {
			err := changeConfig(func(config *Config) error {
				config.Alerts = append(config.Alerts, alert.Destination{Kind: "webhook", URL: fmt.Sprintf("https://example.com/hook/%d", n)})
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	config, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(config.Alerts) != changes {
		t.Fatalf("%d alerts, want %d: changes were lost", len(config.Alerts), changes)
	}
}

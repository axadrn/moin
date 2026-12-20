package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
)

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

func TestConfigCloudURL(t *testing.T) {
	t.Setenv(build.Env("CLOUD_URL"), "https://cloud.example.com")
	useConfig(t, "cloud:\n  url: https://other.example.com\n  token: secret\n")
	if _, err := readConfig(); err == nil {
		t.Fatal("accepted cloud with another url")
	}
	for _, url := range []string{build.CloudURL(), build.CloudURL() + "/"} {
		useConfig(t, "cloud:\n  url: "+url+"\n  token: secret\n")
		if _, err := readConfig(); err != nil {
			t.Fatalf("refused %s: %v", url, err)
		}
	}
}

func TestDaemonRefusesUnreadableConfig(t *testing.T) {
	for _, body := range []string{
		"watchers:\n  - url: https://cloud.example.com\n    token: secret\n",
		"name: web-1\nformer_names: [old]\n",
		"name: [broken\n",
	} {
		file := useConfig(t, body)
		dir := t.TempDir()
		err := Run(t.Context(), dir)
		if err == nil {
			t.Fatalf("Run succeeded on %q", body)
		}
		if !strings.Contains(err.Error(), file) || !strings.Contains(err.Error(), build.Name+" server update") {
			t.Fatalf("err = %q, want %s and `%s server update`", err, file, build.Name)
		}
		if exists(filepath.Join(dir, stateFile)) {
			t.Fatalf("Run created %s despite bad config", stateFile)
		}
	}
}

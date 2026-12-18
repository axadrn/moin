package cli

import (
	"strings"
	"testing"
)

func TestOnlyKnownServers(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := saveServer(serverLine{"web-1", "root@my-server", ""}); err != nil {
		t.Fatal(err)
	}
	flags := newFlags("logs", "logs").withApp()
	if err := flags.parse([]string{"--app", "shop", "--server", "web-1"}); err != nil || flags.serverNamed() != "web-1" {
		t.Errorf("--server web-1: %q, %v", flags.serverNamed(), err)
	}
	want := "no server by that name on this laptop. Yours: web-1. Add it: `moin servers add <user@host>`"
	flags = newFlags("logs", "logs").withApp()
	if err := flags.parse([]string{"--app", "shop", "--server", "my-server"}); err == nil || err.Error() != want {
		t.Errorf("--server my-server: %v", err)
	}
	flags = newFlags("secure", "secure --server <server>").withServer()
	if err := flags.parse([]string{"--server", "my-server"}); err == nil || err.Error() != want {
		t.Errorf("secure --server my-server: %v", err)
	}
}

func TestStopsNeverPrintWhatYouTyped(t *testing.T) {
	fakeSSH(t, `{"apps": [{"name": "shop"}]}`)
	if err := writeServers([]serverLine{{"prod", "root@prod", ""}}); err != nil {
		t.Fatal(err)
	}
	const secret = "hunter22"
	for _, args := range [][]string{
		{"watcher", "connect", "root@prod", "https://watcher.example.com", secret},
		{"alerts", "add", "root@prod", "telegram", "--token", secret},
		{"alerts", "add", "root@prod", "slack", "--url", "https://hooks.example.com/" + secret},
		{"env", "set", "API_KEY", secret, "--server", "root@prod"},
		{"password", secret, "--server", "root@prod"},
		{"env", "--server", "root@prod", "set", "API_KEY=" + secret},
		{"env", "set", "token", secret, "--server", "prod"},
		{"password", secret, "--server", "prod"},
		{"password", "set", "--app", "shop", "--user", secret},
		{"password", "--app", "shop", "--user", secret},
		{"follow", "set", "--repo", secret, "--app", "shop", "--server", "prod"},
		{"follow", "set", "--repo", secret, "--branch", secret, "--app", "shop"},
		{"follow", "--app", "shop", "--image", secret},
		{"env", "set", "--app", "shop", "--", "-FOO=" + secret},
		{"env", "set", "--app", "shop", "--server", "prod", "--", "-FOO=" + secret},
		{"env", "set", "API_KEY", secret, "--file", "-", "--app", "shop", "--server", "prod"},
		{"env", "rm", "API_KEY=" + secret, "--app", "shop", "--server", "prod", "--yes"},
		{"env", "rm", secret, "--app", "shop"},
		{"logs", secret, "--app", "shop", "--server", "root@prod"},
		{"exec", "--app", "shop", "--server", "root@prod", "--", "--app", secret},
		{"sql", "select '" + secret + "'", "--app", "shop"},
		{"watcher", "connect", "https://watcher.example.com", secret},
		{"watcher", "connect", "https://watcher.example.com", secret, "--server", "root@prod"},
		{"watcher", "connect", "prod", "https://watcher.example.com", secret},
		{"alerts", "add", "slack", "--url", "https://hooks.example.com/" + secret},
		{"alerts", "add", "telegram", "--token", secret, "--server", "root@prod"},
		{"registry", "set", "ghcr.io", "you", secret},
		{"keys", "rm", secret},
		{"update", secret},
		{"watcher", "token", secret},
		{"secure", "--server", secret},
		{"logs", "--app", "shop", "--server", secret},
	} {
		var stdout, stderr strings.Builder
		Run(args, strings.NewReader(""), &stdout, &stderr)
		if strings.Contains(stdout.String()+stderr.String(), secret) {
			t.Errorf("moin %q printed the secret:\n%s%s", args, stdout.String(), stderr.String())
		}
	}
}

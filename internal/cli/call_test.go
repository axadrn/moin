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
	c, err := parse(appThing, actionOf(appThing, "logs"), []string{"--app", "shop", "--server", "web-1"}, nil, nil)
	if err != nil || c.Server() != "web-1" {
		t.Errorf("--server web-1: %q, %v", c.Server(), err)
	}
	want := "no server by that name on this computer. Yours: web-1. Add it: `moin server add <user@host>`"
	if _, err = parse(appThing, actionOf(appThing, "logs"), []string{"--app", "shop", "--server", "my-server"}, nil, nil); err == nil || err.Error() != want {
		t.Errorf("--server my-server: %v", err)
	}
	if _, err = parse(serverThing, actionOf(serverThing, "secure"), []string{"--server", "my-server"}, nil, nil); err == nil || err.Error() != want {
		t.Errorf("server secure --server my-server: %v", err)
	}
}

func TestStopsNeverPrintWhatYouTyped(t *testing.T) {
	fakeSSH(t, `{"apps": [{"name": "shop"}]}`)
	if err := writeServers([]serverLine{{"prod", "root@prod", ""}}); err != nil {
		t.Fatal(err)
	}
	const secret = "hunter22"
	for _, args := range [][]string{
		{"alert", "add", "root@prod", "telegram", "--token", secret},
		{"alert", "add", "root@prod", "slack", "--url", "https://hooks.example.com/" + secret},
		{"env", "set", "API_KEY", secret, "--server", "root@prod"},
		{"password", secret, "--server", "root@prod"},
		{"env", "--server", "root@prod", "set", "API_KEY=" + secret},
		{"env", "set", "token", secret, "--server", "prod"},
		{"password", secret, "--server", "prod"},
		{"password", "set", "--app", "shop", "--user", secret},
		{"password", "--app", "shop", "--user", secret},
		{"follow", "add", "--repo", secret, "--app", "shop", "--server", "prod"},
		{"follow", "add", "--repo", secret, "--branch", secret, "--app", "shop"},
		{"follow", "--app", "shop", "--image", secret},
		{"env", "set", "--app", "shop", "--", "-FOO=" + secret},
		{"env", "set", "--app", "shop", "--server", "prod", "--", "-FOO=" + secret},
		{"env", "set", "API_KEY", secret, "--file", "-", "--app", "shop", "--server", "prod"},
		{"env", "rm", "API_KEY=" + secret, "--app", "shop", "--server", "prod", "--yes"},
		{"env", "rm", secret, "--app", "shop"},
		{"app", "logs", secret, "--app", "shop", "--server", "root@prod"},
		{"app", "exec", "--app", "shop", "--server", "root@prod", "--", "--app", secret},
		{"app", "sql", "select '" + secret + "'", "--app", "shop"},
		{"alert", "add", "slack", "--url", "https://hooks.example.com/" + secret},
		{"alert", "add", "telegram", "--token", secret, "--server", "root@prod"},
		{"registry", "add", "ghcr.io", "you", secret},
		{"key", "rm", secret},
		{"update", secret},
		{"server", "secure", "--server", secret},
		{"app", "logs", "--app", "shop", "--server", secret},
	} {
		var stdout, stderr strings.Builder
		Run(args, strings.NewReader(""), &stdout, &stderr)
		if strings.Contains(stdout.String()+stderr.String(), secret) {
			t.Errorf("moin %q printed the secret:\n%s%s", args, stdout.String(), stderr.String())
		}
	}
}

func actionOf(thing Thing, name string) Action {
	for _, action := range thing.Actions {
		if action.Name == name {
			return action
		}
	}
	panic(name)
}

//go:build docker

package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestAppPassword(t *testing.T) {
	if exec.Command("docker", "inspect", proxyName).Run() == nil {
		t.Skipf("a %s runs on this machine: the test would replace it", proxyName)
	}
	ctx := context.Background()
	defer func(stable, window time.Duration) { stableFor, startWindow = stable, window }(stableFor, startWindow)
	stableFor, startWindow = time.Second, 30*time.Second
	suffix := make([]byte, 3)
	_, _ = rand.Read(suffix)
	app := "pw-" + hex.EncodeToString(suffix)
	t.Cleanup(func() {
		_ = exec.Command("docker", "compose", "-p", app, "down", "--volumes", "--remove-orphans").Run()
		_ = exec.Command("docker", "rm", "-f", proxyName).Run()
		_ = exec.Command("docker", "network", "rm", proxyNetwork).Run()
	})
	a := newApps(t.TempDir())
	inTunnelMode(t)
	domain := app + ".example.net"
	if err := writeState(a.appFile(app), App{Domains: []Domain{{Domain: domain}}}); err != nil {
		t.Fatal(err)
	}
	start := a.newStart(app)
	start.SourceFile = sourceFile(t, map[string]string{"moin.yml": "app: " + app + "\nserver: prod\ndomains:\n  - " + domain + "\nbuild: compose\nbuild_file: compose.yml\nbackups: off\nfollow: off\n", "compose.yml": `services:
  web:
    image: busybox:latest
    command: ["sh", "-c", "mkdir -p /www && echo ok > /www/index.html && httpd -f -p 8080 -h /www"]
`})
	if _, err := a.deployOnServer(ctx, newBackups(a), start, io.Discard); err != nil {
		t.Fatal(err)
	}

	status := func(user, password string) int {
		out, err := exec.Command("docker", "inspect", "-f", "{{(index .NetworkSettings.Networks \""+proxyNetwork+"\").IPAddress}}", proxyName).Output()
		if err != nil {
			return 0
		}
		request, _ := http.NewRequest(http.MethodGet, "http://"+strings.TrimSpace(string(out))+":"+tunnelPort+"/", nil)
		request.Host = domain
		request.Header.Set("X-Forwarded-Proto", "https")
		if user != "" {
			request.SetBasicAuth(user, password)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return 0
		}
		response.Body.Close()
		return response.StatusCode
	}
	soon := func(what string, user, password string, want int) {
		t.Helper()
		got := 0
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
			if got = status(user, password); got == want {
				return
			}
		}
		t.Fatalf("%s: HTTP %d, want %d", what, got, want)
	}
	restart := func() {
		t.Helper()
		if _, err := a.deployOnServer(ctx, newBackups(a), a.newStart(app), io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	set := func(user, password string) {
		t.Helper()
		hash, err := passwordHash(password)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.changePassword(app, &Password{User: user, Hash: hash}); err != nil {
			t.Fatal(err)
		}
	}

	soon("without a password", "", "", http.StatusOK)

	set("ada", "first")
	if !a.hasPassword(app) {
		t.Fatal("the app has no password")
	}
	soon("still open before restart", "", "", http.StatusOK)
	restart()
	soon("a visitor without the password", "", "", http.StatusUnauthorized)
	soon("a visitor with the password", "ada", "first", http.StatusOK)
	soon("a visitor with a wrong password", "ada", "wrong", http.StatusUnauthorized)
	soon("a visitor with another user", "bob", "first", http.StatusUnauthorized)

	set("ada", "second")
	restart()
	soon("the new password", "ada", "second", http.StatusOK)
	soon("the old password", "ada", "first", http.StatusUnauthorized)

	if _, err := a.changePassword(app, nil); err != nil {
		t.Fatal(err)
	}
	restart()
	soon("without a password again", "", "", http.StatusOK)
	if a.hasPassword(app) {
		t.Error("the password is still there")
	}
}

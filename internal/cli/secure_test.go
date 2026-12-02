package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/daemon"
)

// The fix for the tailnet's rules names this computer the way the rules
// know it: by its tags, else by its login.
func TestTailnetRulesFix(t *testing.T) {
	tailnet := daemon.Tailnet{Name: "web-1.tail0000.ts.net", IP: "100.64.0.7"}
	cases := map[string]string{
		`{"BackendState":"Running","Self":{"Tags":["tag:laptop"],"UserID":1},"User":{"1":{"LoginName":"ada@example.com"}}}`: `"src": ["tag:laptop"]`,
		`{"BackendState":"Running","Self":{"UserID":1},"User":{"1":{"LoginName":"ada@example.com"}}}`:                       `"src": ["ada@example.com"]`,
		`{"BackendState":"Running","Self":{}}`: `"src": ["autogroup:member"]`,
	}
	for status, want := range cases {
		var self thisComputer
		if err := json.Unmarshal([]byte(status), &self); err != nil {
			t.Fatal(err)
		}
		fix := tailnetRulesFix("web-1", tailnet, self)
		for _, part := range []string{want, `"dst": ["tag:server"], "ip": ["tcp:22"]`, "Machines, web-1,", "secure --server web-1 again"} {
			if !strings.Contains(fix, part) {
				t.Errorf("%s: the fix misses %q:\n%s", status, part, fix)
			}
		}
	}
}

// --tunnel takes only off.
func TestSecureTunnelTakesOnlyOff(t *testing.T) {
	testLaptop(t)
	err := secure(t.Context(), []string{"--server", "web-1", "--tunnel", "on"}, strings.NewReader(""), new(strings.Builder))
	if err == nil || !strings.Contains(err.Error(), "--tunnel takes only off") {
		t.Fatalf("err = %v", err)
	}
}

// A name that resolves to the server's tailnet address, like MagicDNS's
// short name, is the tailnet already: no knock on it, no alias to point.
func TestReachesTailnet(t *testing.T) {
	tailnet := daemon.Tailnet{IP: "127.0.0.1", Name: "my-server.tail0000.ts.net"}
	for public, want := range map[string]bool{
		"my-server.tail0000.ts.net": true,
		"127.0.0.1":                 true,
		"localhost":                 true,
		"203.0.113.7":               false,
	} {
		if got := reachesTailnet(public, tailnet); got != want {
			t.Errorf("reachesTailnet(%q) = %v, want %v", public, got, want)
		}
	}
	if reachesTailnet("localhost", daemon.Tailnet{}) {
		t.Error("a server in no tailnet is not reached through it")
	}
	if address := answersSSH(nil); address != "" {
		t.Errorf("no public address known, yet %q answers", address)
	}
}

// printSecurity says port 22 is closed only when moin closed it. A server
// whose sshd listens elsewhere has nothing open on 22, but nothing closed.
func TestPrintSecuritySaysClosedOnlyWhenClosed(t *testing.T) {
	change := daemon.Secure{CloseSSH: true}
	var out strings.Builder
	printSecurity(&out, "web-1", change, daemon.Security{})
	if strings.Contains(out.String(), "closed") || strings.Contains(out.String(), "Locked out") {
		t.Errorf("sshd elsewhere, yet it says:\n%s", out.String())
	}
	out.Reset()
	printSecurity(&out, "web-1", change, daemon.Security{SSHOnTailscale: true})
	for _, part := range []string{"Public port 22 is closed", "Locked out one day?"} {
		if !strings.Contains(out.String(), part) {
			t.Errorf("closed, but it misses %q:\n%s", part, out.String())
		}
	}
}

// What a server answers about its tailnet reaches ssh and the terminal
// only when it is a Tailscale address and a plain name.
func TestCheckTailnet(t *testing.T) {
	cases := []struct {
		tailnet daemon.Tailnet
		name    string
		refused bool
	}{
		{daemon.Tailnet{IP: "100.64.0.7", Name: "web-1.tail0000.ts.net"}, "web-1.tail0000.ts.net", false},
		{daemon.Tailnet{IP: "fd7a:115c:a1e0::7", Name: "web-1"}, "web-1", false},
		{daemon.Tailnet{IP: "100.64.0.7", Name: "x$(id)"}, "", false},
		{daemon.Tailnet{IP: "100.64.0.7", Name: "web-1\x1b[2J"}, "", false},
		{daemon.Tailnet{IP: "100.64.0.7", Name: "-oProxyCommand=id"}, "", false},
		{daemon.Tailnet{IP: "203.0.113.7", Name: "web-1"}, "", true},
		{daemon.Tailnet{IP: "100.64.0.7$(id)", Name: "web-1"}, "", true},
	}
	for _, c := range cases {
		got, err := checkTailnet("web-1", c.tailnet)
		if (err != nil) != c.refused {
			t.Errorf("%+v: err = %v, refused should be %v", c.tailnet, err, c.refused)
			continue
		}
		if err == nil && got.Name != c.name {
			t.Errorf("%+v: name = %q, want %q", c.tailnet, got.Name, c.name)
		}
	}
}

// After secure, a server keeps its name and target in the list, and moin
// connects to it at its tailnet address: every later ssh goes there. An
// alias of the ssh config gets the line to change there.
func TestPointAt(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	writeServers([]serverLine{{"web-1", "root@203.0.113.7", ""}, {"prod", "prod", ""}})
	var out bytes.Buffer
	if err := pointAt(&out, "web-1", "203.0.113.7", "100.64.0.7"); err != nil {
		t.Fatal(err)
	}
	if servers, _ := loadServers(); !slices.Equal(servers, []string{"web-1", "prod"}) {
		t.Errorf("servers = %q", servers)
	}
	if !strings.Contains(out.String(), "root@100.64.0.7") {
		t.Errorf("out = %q", out.String())
	}
	ssh := sshCommand(t.Context(), "web-1", "true", false)
	if !slices.Contains(ssh.Args, "HostName=100.64.0.7") || ssh.Args[len(ssh.Args)-2] != "root@203.0.113.7" {
		t.Errorf("ssh = %q", ssh.Args)
	}
	if address, _ := sshHostname(t.Context(), "web-1"); address != "100.64.0.7" {
		t.Errorf("ssh dials %q", address)
	}
	out.Reset()
	if err := pointAt(&out, "prod", "198.51.100.4", "100.64.0.8"); err != nil {
		t.Fatal(err)
	}
	if _, address := sshTarget("prod"); !strings.Contains(out.String(), "HostName 100.64.0.8") || address != "100.64.0.8" {
		t.Errorf("an alias: %q", out.String())
	}
}

// Before a server joins a tailnet, this computer must be in one: without
// Tailscale, or logged out, moin stops with where to get it.
func TestLaptopTailnet(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if err := laptopTailnet(t.Context()); err == nil || !strings.Contains(err.Error(), "tailscale.com/download") {
		t.Errorf("no tailscale: %v", err)
	}
	for state, ok := range map[string]bool{"Running": true, "NeedsLogin": false} {
		fake := "#!/bin/sh\necho '{\"BackendState\": \"" + state + "\"}'\n"
		if err := os.WriteFile(filepath.Join(dir, "tailscale"), []byte(fake), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := laptopTailnet(t.Context()); (err == nil) != ok {
			t.Errorf("%s: %v", state, err)
		}
	}
}

// moin unlock on a laptop says it runs on the server.
func TestUnlockOnALaptop(t *testing.T) {
	t.Setenv("MOIN_STATE_DIR", filepath.Join(t.TempDir(), "none"))
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "none", "config.yml"))
	err := unlock(t.Context(), nil, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "runs on the server") {
		t.Errorf("err = %v", err)
	}
}

// A machine that is only a watcher has /etc/moin and /var/lib/moin too,
// but no server config: unlock leaves its sshd alone.
func TestUnlockOnAWatcher(t *testing.T) {
	state, etc := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(state, "watcher"), 0o700)
	os.WriteFile(filepath.Join(etc, "watcher.yml"), []byte("x"), 0o600)
	t.Setenv("MOIN_STATE_DIR", state)
	t.Setenv("MOIN_CONFIG", filepath.Join(etc, "config.yml"))
	err := unlock(t.Context(), nil, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "runs on the server") {
		t.Errorf("err = %v", err)
	}
}

// --tunnel off on a server without a tunnel changes nothing and joins no
// tailnet.
func TestTunnelOffWithoutATunnel(t *testing.T) {
	runs := fakeSSH(t, `{"version": "v1.0.0", "apps": [], "tunnel": false}`)
	var out strings.Builder
	if err := secure(t.Context(), []string{"--server", "web-1", "--tunnel", "off"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "the web is on ports 80 and 443 already") || strings.Count(readFile(t, runs), "\n") != 1 {
		t.Errorf("out %q, ran %q", out.String(), readFile(t, runs))
	}
	// An older server does not say: it decides itself, moin goes on.
	runs = fakeSSH(t, `{"version": "v1.0.0", "apps": []}`)
	out.Reset()
	secure(t.Context(), []string{"--server", "web-1", "--tunnel", "off"}, strings.NewReader(""), &out)
	if strings.Contains(out.String(), "already") || strings.Count(readFile(t, runs), "\n") < 2 {
		t.Errorf("an older server: out %q, ran %q", out.String(), readFile(t, runs))
	}
}

// moin reaches a server over Tailscale at its tailnet address, never at
// its tailnet name: a new name of the server changes the name, the
// address stays. The server shows the host key it shows at public.
func TestTryTailnetTakesTheAddress(t *testing.T) {
	runs := fakeSSH(t, "")
	tailnet := daemon.Tailnet{Name: "web-1.tail0000.ts.net", IP: "100.64.0.7"}
	reach, err := tryTailnet(t.Context(), "web-1", "203.0.113.7", tailnet)
	if err != nil || reach != "100.64.0.7" {
		t.Fatalf("reach %q, %v", reach, err)
	}
	ran := readFile(t, runs)
	if strings.Contains(ran, "HostName=web-1.tail0000.ts.net") || !strings.Contains(ran, "HostName=100.64.0.7") || !strings.Contains(ran, "HostKeyAlias=203.0.113.7") {
		t.Errorf("ssh ran:\n%s", ran)
	}
	// An address needs nothing: ssh dials it already.
	if err := setAddress("web-1", "100.64.0.7"); err != nil {
		t.Fatal(err)
	}
	if reach := tailnetAddress(t.Context(), "web-1"); reach != "" {
		t.Errorf("tailnetAddress = %q", reach)
	}
}

// The server joins no tailnet while this computer is in none. A server in
// a tailnet already needs no look at this computer.
func TestJoinTailnetChecksThisComputer(t *testing.T) {
	runs := fakeSSH(t, `{}`)
	if _, err := joinTailnet(t.Context(), "web-1", strings.NewReader(""), io.Discard); err == nil || !strings.Contains(err.Error(), "Nothing changed on web-1") {
		t.Errorf("err = %v", err)
	}
	if n := strings.Count(readFile(t, runs), "\n"); n != 1 {
		t.Errorf("ssh ran %d times, want only the question", n)
	}
	fakeSSH(t, `{"ip": "100.64.0.7", "name": "web-1.example.ts.net"}`)
	if tailnet, err := joinTailnet(t.Context(), "web-1", strings.NewReader(""), io.Discard); err != nil || tailnet.IP != "100.64.0.7" {
		t.Errorf("in a tailnet: %+v, %v", tailnet, err)
	}
}

// A server that runs a tunnel keeps it: secure does not ask for a token.
func TestSecureKeepsARunningTunnel(t *testing.T) {
	fakeSSH(t, `{"version": "v1.0.0", "apps": [{"name": "my-app"}], "tunnel": true}`)
	stdin := strings.NewReader("a-token\n")
	var out strings.Builder
	secure(t.Context(), []string{"--server", "web-1"}, stdin, &out)
	if !strings.Contains(out.String(), "web-1 keeps its Cloudflare Tunnel.") || stdin.Len() != len("a-token\n") {
		t.Errorf("out %q, stdin left %d", out.String(), stdin.Len())
	}
}

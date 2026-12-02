package daemon

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestFirewallRules: what each switch closes, and what it leaves open.
func TestFirewallRules(t *testing.T) {
	if rules := firewallRules(SecurityConfig{}, true); rules != "" {
		t.Fatalf("nothing closed, but rules:\n%s", rules)
	}
	syn := "tcp flags & (syn | ack) == syn"
	cases := []struct {
		name          string
		config        SecurityConfig
		web           bool
		want, unwants []string
	}{
		{
			name:   "ssh only",
			config: SecurityConfig{SSHOnTailscale: true},
			want: []string{"policy accept", "ct state established,related accept", "iif lo accept",
				`iifname != "tailscale0" tcp dport 22 ` + syn + ` counter name knock_ssh drop`,
				`iifname != "tailscale0" tcp dport 22 drop`},
			unwants: []string{"policy drop", "dport 80", "dport 443", `name knock_other drop`, "chain forward"},
		},
		{
			name:   "firewall web direct ssh public",
			config: SecurityConfig{Firewall: true},
			web:    true,
			want: []string{"policy drop", "ct state established,related accept", "tcp dport 22 accept",
				"tcp dport 80 accept", "tcp dport 443 accept", "udp dport 41641 accept",
				`tcp dport { 23, 2323 } ` + syn + ` counter name knock_telnet drop`,
				`tcp dport 5432 ` + syn + ` counter name knock_postgres drop`,
				syn + ` counter name knock_other drop`,
				// A port an app publishes: only the web from everywhere.
				"type filter hook forward priority filter - 1; policy accept;",
				"ct status dnat ct original proto-dst { 80, 443 } accept",
				`ct status dnat iifname "tailscale0" accept`,
				"ct status dnat drop"},
			unwants: []string{`knock_ssh drop`, `knock_http drop`, "\t\tiifname \"tailscale0\" accept"},
		},
		{
			name:   "firewall tunnel ssh on tailscale",
			config: SecurityConfig{Firewall: true, SSHOnTailscale: true, TunnelToken: "token"},
			// SSH through the tailnet on any port: sshd may listen on
			// another one.
			want: []string{"policy drop", `iifname "tailscale0" accept`, "udp dport 41641 accept",
				`tcp dport 22 ` + syn + ` counter name knock_ssh drop`,
				`tcp dport { 80, 443 } ` + syn + ` counter name knock_http drop`,
				"ct status dnat drop"},
			unwants: []string{"tcp dport 80 accept", "tcp dport 443 accept", "\t\ttcp dport 22 accept", "proto-dst { 80, 443 }"},
		},
	}
	for _, c := range cases {
		rules := firewallRules(c.config, c.web)
		for _, want := range c.want {
			if !strings.Contains(rules, want) {
				t.Errorf("%s: rules miss %q:\n%s", c.name, want, rules)
			}
		}
		for _, unwant := range c.unwants {
			if strings.Contains(rules, unwant) {
				t.Errorf("%s: rules have %q:\n%s", c.name, unwant, rules)
			}
		}
		// A counter for every knock name, so reading them is the same in
		// each mode.
		for _, name := range knockNames() {
			if !strings.Contains(rules, "\tcounter "+knockCounter(name)+" {") {
				t.Errorf("%s: no counter for %s", c.name, name)
			}
		}
		if path := os.Getenv("MOIN_WRITE_RULES"); path != "" {
			os.WriteFile(filepath.Join(path, strings.ReplaceAll(c.name, " ", "-")+".nft"), []byte(rules), 0o644)
		}
	}
}

// TestKnockPortsAreOnePlace: no port is in the list twice.
func TestKnockPortsAreOnePlace(t *testing.T) {
	seen := map[int]string{}
	for _, knock := range knockPorts {
		for _, port := range knock.Ports {
			if other, ok := seen[port]; ok {
				t.Errorf("port %d is %s and %s", port, other, knock.Name)
			}
			seen[port] = knock.Name
		}
	}
}

// fakeCommand puts a shell script named name first on PATH.
func fakeCommand(t *testing.T, name, script string) string {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return bin
}

// TestTunnelTokenStaysOffTheCommandLine: docker gets the token through its
// environment, so ps never shows it.
func TestTunnelTokenStaysOffTheCommandLine(t *testing.T) {
	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
case "$1" in
inspect) exit 1 ;;
run) echo "$*" > "$dir/args"; echo "$TUNNEL_TOKEN" > "$dir/env" ;;
esac
`)
	token := "eyJhIjoidGVzdC10dW5uZWwtdG9rZW4ifQ"
	s := &security{apps: &apps{}}
	if err := s.ensureTunnel(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(filepath.Join(bin, "args"))
	env, _ := os.ReadFile(filepath.Join(bin, "env"))
	if strings.Contains(string(args), token) || !strings.Contains(string(args), "-e TUNNEL_TOKEN ") {
		t.Fatalf("docker args = %q", args)
	}
	if strings.TrimSpace(string(env)) != token {
		t.Fatalf("docker env TUNNEL_TOKEN = %q, want the token", env)
	}
}

// TestTailscaleKeyStaysOffTheCommandLine: tailscale reads the auth key from
// a file, and the file is gone afterwards.
func TestTailscaleKeyStaysOffTheCommandLine(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	bin := fakeCommand(t, "tailscale", `dir=$(dirname "$0")
case "$1" in
status) if [ -f "$dir/up" ]; then echo '{"BackendState":"Running","Self":{"DNSName":"prod.tail0000.ts.net.","TailscaleIPs":["100.64.0.7","fd7a::7"]}}'; else echo '{"BackendState":"NeedsLogin"}'; fi ;;
up) echo "$*" > "$dir/up"; for arg; do case "$arg" in --auth-key=file:*) cat "${arg#--auth-key=file:}" > "$dir/key" ;; esac; done ;;
esac
`)
	key := "tskey-auth-secret"
	tailnet, err := JoinTailnetHere(context.Background(), key, new(strings.Builder))
	if err != nil || tailnet != (Tailnet{IP: "100.64.0.7", Name: "prod.tail0000.ts.net"}) {
		t.Fatalf("JoinTailnetHere = %+v, %v", tailnet, err)
	}
	args, _ := os.ReadFile(filepath.Join(bin, "up"))
	read, _ := os.ReadFile(filepath.Join(bin, "key"))
	if strings.Contains(string(args), key) || string(read) != key {
		t.Fatalf("tailscale args = %q, key file = %q", args, read)
	}
	for _, arg := range strings.Fields(string(args)) {
		if file, ok := strings.CutPrefix(arg, "--auth-key=file:"); ok {
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Fatalf("key file %s is still there: %v", file, err)
			}
		}
	}
}

// Without nft the firewall says what to install, not an empty error.
func TestFirewallWithoutNftSaysWhatToInstall(t *testing.T) {
	fakeFirewall(t)
	t.Setenv("PATH", t.TempDir())
	err := setFirewall(t.Context(), fixedRules(firewallRules(SecurityConfig{Firewall: true}, true)), false)
	if !errors.Is(err, errNoNft) {
		t.Fatalf("err = %v, want errNoNft", err)
	}
}

// SSH never closes on a server that is in no tailnet: you would be
// locked out.
func TestSecureNeedsATailnetToCloseSSH(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	fakeCommand(t, "tailscale", `echo '{"BackendState":"NeedsLogin"}'`)
	_, err := SecureHere(t.Context(), t.TempDir(), Secure{CloseSSH: true}, new(strings.Builder))
	if err == nil || !strings.Contains(err.Error(), "no tailnet") {
		t.Fatalf("err = %v", err)
	}
}

// SSH closes on a server in a tailnet, also when no sshd listens on port
// 22: Tailscale SSH may answer it. The CLI's new session over Tailscale
// is the test. Without nft, it stops at the firewall, past the SSH check.
func TestSecureClosesSSHWithoutSSHD(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	bin := fakeCommand(t, "tailscale", `echo '{"BackendState":"Running","Self":{"DNSName":"my-server.tail0000.ts.net.","TailscaleIPs":["100.64.0.7"]}}'`)
	t.Setenv("PATH", bin)
	_, err := SecureHere(t.Context(), t.TempDir(), Secure{CloseSSH: true}, new(strings.Builder))
	if !errors.Is(err, errNoNft) {
		t.Fatalf("err = %v, want errNoNft", err)
	}
}

// A port published on loopback is not open to the internet. One on every
// address, or a public one, is.
func TestOutsidePorts(t *testing.T) {
	docker := "127.0.0.1:8090->8090/tcp\n" +
		"[::1]:8091->8091/tcp\n" +
		"0.0.0.0:5432->5432/tcp, [::]:5432->5432/tcp\n" +
		"203.0.113.7:6379->6379/tcp\n" +
		"9000/tcp\n" +
		"0.0.0.0:53->53/udp\n"
	got := outsidePorts(docker)
	if want := []string{"53/udp", "5432/tcp", "6379/tcp"}; !slices.Equal(got, want) {
		t.Fatalf("ports = %v, want %v", got, want)
	}
}

func TestValidTunnelToken(t *testing.T) {
	good := base64.StdEncoding.EncodeToString([]byte(`{"a":"account","t":"tunnel-id","s":"secret"}`))
	bad := base64.StdEncoding.EncodeToString([]byte(`{"a":"account"}`))
	for token, want := range map[string]bool{good: true, "hello": false, bad: false} {
		if validTunnelToken(token) != want {
			t.Errorf("validTunnelToken(%q) = %v", token, !want)
		}
	}
}

// Tailscale's key: under two weeks left, moin says so. Tailscale that
// does not run is a need too: SSH only comes through it.
func TestTailnetNeeds(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	state, tailnet := parseTailscaleStatus([]byte(`{"BackendState":"Running","Self":{"DNSName":"prod.tail0000.ts.net.","TailscaleIPs":["100.64.0.7"],"KeyExpiry":"2026-12-03T10:00:00Z"}}`))
	if state != "Running" || tailnet.IP != "100.64.0.7" || !tailnet.KeyExpiry.Equal(time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("parsed %q, %+v", state, tailnet)
	}
	needs := needsOf(state, tailnet, now)
	if len(needs) != 1 || needs[0].key != "tailnet/key" || !strings.Contains(needs[0].title, "December 3") || !strings.Contains(needs[0].text, "Machines, prod,") {
		t.Fatalf("a key that expires in six days: %+v", needs)
	}
	if needs := needsOf(state, tailnet, now.AddDate(0, 0, -30)); len(needs) != 0 {
		t.Fatalf("a key with a month left: %+v", needs)
	}
	// Key expiry turned off: Tailscale names no date.
	_, never := parseTailscaleStatus([]byte(`{"BackendState":"Running","Self":{"DNSName":"prod.tail0000.ts.net.","TailscaleIPs":["100.64.0.7"]}}`))
	if needs := needsOf("Running", never, now); len(needs) != 0 {
		t.Fatalf("no expiry: %+v", needs)
	}
	if needs := needsOf("NeedsLogin", Tailnet{}, now); len(needs) != 1 || needs[0].key != "tailnet/down" {
		t.Fatalf("Tailscale logged out: %+v", needs)
	}
}

// A server that never closed SSH needs nothing from its tailnet.
func TestTailnetNeedsOnlyWithSSHClosed(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	fakeCommand(t, "tailscale", `echo '{"BackendState":"Stopped"}'`)
	if needs := tailnetNeeds(t.Context(), t.TempDir(), time.Now()); len(needs) != 0 {
		t.Fatalf("needs = %+v", needs)
	}
}

// The tunnel's label tells tokens apart, but gives away nothing of one.
func TestTokenLabel(t *testing.T) {
	token := base64.StdEncoding.EncodeToString([]byte(`{"a":"account","t":"tunnel-id","s":"secret-secret"}`))
	label := tokenLabel(token)
	if len(label) != 12 || strings.Contains(token, label) || label == tokenLabel(token+"x") || tokenLabel("") != "" {
		t.Fatalf("label %q for %q", label, token)
	}
}

// TestWebNeedsAnApp: a server without apps keeps 80 and 443 closed behind
// the firewall and starts no proxy. Its first deploy opens them, unless a
// tunnel brings the web.
func TestWebNeedsAnApp(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	s := &security{apps: a, config: SecurityConfig{Firewall: true, SSHOnTailscale: true}}
	// Env set before the first deploy makes the app's folder, no release.
	os.MkdirAll(a.appDir("shop"), 0o700)
	if s.web() || strings.Contains(firewallRules(s.config, s.web()), "dport 443 accept") {
		t.Fatal("a server without apps opens 443")
	}
	os.MkdirAll(a.releaseDir("shop", 1), 0o700)
	if !s.web() || !strings.Contains(firewallRules(s.config, s.web()), "tcp dport 443 accept") {
		t.Fatal("the first deploy does not open 443")
	}
	s.config.TunnelToken = "token"
	if s.web() {
		t.Fatal("behind a tunnel 443 opens")
	}
}

// A published port says which service, which port, and how to keep it to
// the server.
func TestPublishedPortText(t *testing.T) {
	got := PublishedPort{Service: "web", Port: "8000/tcp"}.Text()
	if got != "web publishes port 8000 to the internet, without HTTPS. Use expose: in compose.yml instead, or bind it to 127.0.0.1" {
		t.Errorf("text = %q", got)
	}
}

// fakeFirewall puts a fake nft, systemctl, systemd-run and docker on PATH.
// Each writes its arguments to a log, nft its rules too, and nft -f
// fails. The firewall's files go to a temp folder, so no test ever
// touches the real ones, also as root. It returns the folder of the logs.
func fakeFirewall(t *testing.T) string {
	t.Helper()
	file, unit := firewallFile, firewallUnitFile
	firewallFile, firewallUnitFile = filepath.Join(t.TempDir(), "firewall.nft"), filepath.Join(t.TempDir(), "moin-firewall.service")
	t.Cleanup(func() { firewallFile, firewallUnitFile = file, unit })
	bin := fakeCommand(t, "nft", `dir=$(dirname "$0")
echo "nft $*" >> "$dir/log"
if [ "$1" = "-f" ]; then cat > "$dir/rules"; exit 1; fi
`)
	for name, exit := range map[string]string{"systemctl": "0", "systemd-run": "0", "docker": "1"} {
		script := "#!/bin/sh\necho \"" + name + " $*\" >> \"$(dirname \"$0\")/log\"\nexit " + exit + "\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return bin
}

// readFile is the text of a file, "" when there is none.
func readFile(path string) string {
	body, _ := os.ReadFile(path)
	return string(body)
}

// moin unlock opens port 22 also when config.yml cannot be read: then it
// takes moin's firewall down whole, and starts sshd.
func TestUnlockWithAFileThatCannotBeRead(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	if err := os.WriteFile(config, []byte("security:\n  ssh_on_tailscale: true\ntypo: yes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := fakeFirewall(t)
	err := unlockSSH(t.Context(), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "Port 22 is open now") {
		t.Fatalf("err = %v", err)
	}
	log := readFile(filepath.Join(bin, "log"))
	if !strings.Contains(log, "nft delete table inet "+firewallTable) {
		t.Errorf("the firewall stays:\n%s", log)
	}
	if !listening(22) && !strings.Contains(log, "systemctl enable --now ssh.service") {
		t.Errorf("sshd does not start:\n%s", log)
	}
}

// moin unlock opens port 22, keeps the rest of the firewall, and saves it.
func TestUnlockKeepsTheFirewall(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	if err := os.WriteFile(config, []byte("security:\n  ssh_on_tailscale: true\n  firewall: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := fakeFirewall(t)
	// The fake nft fails on the rules, so only that is the error.
	if err := unlockSSH(t.Context(), dir); err == nil || strings.Contains(err.Error(), "Port 22 is open now") {
		t.Fatalf("err = %v", err)
	}
	if got, _, err := loadSecurity(dir); err != nil || got != (SecurityConfig{Firewall: true}) {
		t.Fatalf("saved %+v, %v", got, err)
	}
	if rules := readFile(filepath.Join(bin, "rules")); !strings.Contains(rules, "policy drop") || !strings.Contains(rules, "\t\ttcp dport 22 accept") {
		t.Errorf("port 22 stays closed:\n%s", rules)
	}
}

// moin unlock on a server that never closed anything writes nothing.
func TestUnlockWritesNothingForNothing(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	fakeFirewall(t)
	if err := unlockSSH(t.Context(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if exists(config) {
		t.Fatal("unlock wrote the config")
	}
}

// The daemon closes nothing on a config it cannot read: not on the last
// one it knew, not on an empty one.
func TestPutBackSecuritySkipsAFileThatCannotBeRead(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	bin := fakeFirewall(t)
	dir := t.TempDir()
	if err := putBackSecurity(t.Context(), dir, newApps(dir)); err != nil {
		t.Fatalf("a server that closed nothing: %v", err)
	}
	if err := os.WriteFile(config, []byte("security:\n  firewall: true\ntypo: yes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := putBackSecurity(t.Context(), dir, newApps(dir)); err == nil {
		t.Fatal("no error for a config that cannot be read")
	}
	if log := readFile(filepath.Join(bin, "log")); log != "" {
		t.Fatalf("it acted:\n%s", log)
	}
}

// When what is closed cannot be read, the proxy stays as it is: no guess
// ever starts it on ports 80 and 443 in place of the tunnel.
func TestProxyStaysWhenTheFileCannotBeRead(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	if err := os.WriteFile(config, []byte("security:\n  tunnel_token: token\ntypo: yes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := fakeFirewall(t)
	if err := newApps(t.TempDir()).ensureProxy(t.Context(), "", func(string, ...any) {}); err == nil || !strings.Contains(err.Error(), "the proxy stays as it is") {
		t.Fatalf("err = %v", err)
	}
	if log := readFile(filepath.Join(bin, "log")); log != "" {
		t.Fatalf("it acted:\n%s", log)
	}
}

// When moin secure can't save, the guard stays: the save may have failed
// only after the file was written, and then the daemon closes what it says.
func TestSecureKeepsTheGuardWhenSavingFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only folder")
	}
	folder := t.TempDir()
	config := filepath.Join(folder, "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	if err := os.WriteFile(config, []byte("name: my-server\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configLockFile(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	os.Chmod(folder, 0o500)
	t.Cleanup(func() { os.Chmod(folder, 0o700) })
	bin := fakeFirewall(t)
	if _, err := SecureHere(t.Context(), t.TempDir(), Secure{Firewall: true}, new(strings.Builder)); err == nil {
		t.Fatal("no error")
	}
	log := readFile(filepath.Join(bin, "log"))
	_, after, armed := strings.Cut(log, "systemd-run")
	if !armed || strings.Contains(after, "stop "+guardUnit) || strings.Contains(log, "nft -f") {
		t.Fatalf("the guard went, or something closed:\n%s", log)
	}
}

// What an older moin wrote to server.json moves into config.yml once.
// The config keeps its other keys and comments, and a second move
// changes nothing.
func TestMoveServerJSON(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	if err := os.WriteFile(config, []byte("# my server\nname: my-server\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	old := filepath.Join(dir, "server.json")
	if err := os.WriteFile(old, []byte(`{"ssh_on_tailscale":true,"firewall":true,"tunnel_token":"token"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Before the move a reader fails closed, and writes nothing.
	if _, _, err := loadSecurity(dir); err == nil || readFile(config) != "# my server\nname: my-server\n" {
		t.Fatalf("a reader before the move: %v\n%s", err, readFile(config))
	}
	if err := moveServerJSON(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("server.json is still there: %v", err)
	}
	moved := readFile(config)
	for _, want := range []string{"# my server", "name: my-server", "security:", "ssh_on_tailscale: true", "firewall: true", "tunnel_token: token"} {
		if !strings.Contains(moved, want) {
			t.Errorf("config misses %q:\n%s", want, moved)
		}
	}
	if err := moveServerJSON(dir); err != nil || readFile(config) != moved {
		t.Fatalf("the second move: %v\n%s", err, readFile(config))
	}
	// A server.json left over by a crash right after the move: the block
	// in the config wins, it may have changed since.
	if err := os.WriteFile(old, []byte(`{"firewall":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := moveServerJSON(dir); err != nil || readFile(config) != moved {
		t.Fatalf("a leftover server.json: %v\n%s", err, readFile(config))
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the leftover is still there: %v", err)
	}
	got, set, err := loadSecurity(dir)
	if err != nil || !set || got != (SecurityConfig{SSHOnTailscale: true, Firewall: true, TunnelToken: "token"}) {
		t.Fatalf("loadSecurity = %+v, %v, %v", got, set, err)
	}
}

// A server that closed nothing has no security block, and one that
// unlocked everything still has one: it closed something once.
func TestSecuritySetWhenEmpty(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	dir := t.TempDir()
	if _, set, err := loadSecurity(dir); set || err != nil {
		t.Fatalf("no config: set %v, %v", set, err)
	}
	err := changeConfig(func(whole *Config) error {
		whole.Security = &SecurityConfig{}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, set, err := loadSecurity(dir); !set || err != nil {
		t.Fatalf("an empty block: set %v, %v\n%s", set, err, readFile(config))
	}
}

// On a server that still has the server.json of an older moin, unlock
// keeps the firewall it says, opens port 22, and moves the file with port
// 22 open in one write.
func TestUnlockMovesServerJSON(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	dir := t.TempDir()
	if err := os.WriteFile(serverJSON(dir), []byte(`{"ssh_on_tailscale":true,"firewall":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := fakeFirewall(t)
	// The fake nft fails on the rules, so only that is the error.
	if err := unlockSSH(t.Context(), dir); err == nil || strings.Contains(err.Error(), "Port 22 is open now") {
		t.Fatalf("err = %v", err)
	}
	if rules := readFile(filepath.Join(bin, "rules")); !strings.Contains(rules, "policy drop") || !strings.Contains(rules, "\t\ttcp dport 22 accept") {
		t.Errorf("rules:\n%s", rules)
	}
	if got, _, err := loadSecurity(dir); err != nil || got != (SecurityConfig{Firewall: true}) || exists(serverJSON(dir)) {
		t.Fatalf("security = %+v, %v", got, err)
	}
}

// A server.json that is broken stays where it is and closes nothing: the
// daemon acts on no guess, and the error says what to do.
func TestBrokenServerJSON(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	dir := t.TempDir()
	if err := os.WriteFile(serverJSON(dir), []byte(`{"firewall":tr`), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := fakeFirewall(t)
	if err := moveServerJSON(dir); err == nil || !strings.Contains(err.Error(), "Fix the JSON") {
		t.Fatalf("err = %v", err)
	}
	if err := putBackSecurity(t.Context(), dir, newApps(dir)); err == nil {
		t.Fatal("no error")
	}
	if !exists(serverJSON(dir)) {
		t.Fatal("server.json is gone")
	}
	if log := readFile(filepath.Join(bin, "log")); log != "" {
		t.Fatalf("it acted:\n%s", log)
	}
}

// fakeKernel is fakeFirewall with an nft that keeps what it loads, like
// the kernel: nft -f loads the table, nft list shows it, with counts that
// change on every call unless -s, nft delete takes it away. It returns
// the folder of the logs, where table is what is loaded.
func fakeKernel(t *testing.T) string {
	t.Helper()
	bin := fakeFirewall(t)
	nft := `#!/bin/sh
dir=$(dirname "$0")
echo "nft $*" >> "$dir/log"
stateless=
if [ "$1" = "-s" ]; then stateless=yes; shift; fi
case "$1" in
-f) tail -n +3 > "$dir/table" ;;
list) [ -f "$dir/table" ] || exit 1; cat "$dir/table"; [ -n "$stateless" ] || echo "# packets $(wc -l < "$dir/log") bytes 60" ;;
delete) rm -f "$dir/table" ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "nft"), []byte(nft), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// The firewall loads the rules only when the kernel has others: changed,
// gone, or a boot copy that is not theirs. Counts that change don't count.
func TestFirewallLoadsOnlyWhatDiffers(t *testing.T) {
	bin := fakeKernel(t)
	loads := func() int { return strings.Count(readFile(filepath.Join(bin, "log")), "nft -f") }
	rules := firewallRules(SecurityConfig{Firewall: true}, true)
	set := func(rules string, want int, why string) {
		t.Helper()
		if err := setFirewall(t.Context(), fixedRules(rules), false); err != nil {
			t.Fatalf("%s: %v", why, err)
		}
		if loads() != want {
			t.Fatalf("%s: %d loads, want %d", why, loads(), want)
		}
	}
	set(rules, 1, "the first round")
	if boot := readFile(firewallFile); !strings.HasPrefix(boot, firewallScript(rules)) {
		t.Fatalf("the boot copy:\n%s", boot)
	}
	set(rules, 1, "the same rules again")
	// Someone changed the rules, and the input chain is still there.
	table := filepath.Join(bin, "table")
	os.WriteFile(table, []byte("table inet moin {\n\tchain input {\n\t}\n}\n"), 0o600)
	set(rules, 2, "a changed table")
	os.Remove(table)
	set(rules, 3, "a table that is gone")
	// A boot copy that still holds the rules, but not what the kernel has.
	os.WriteFile(firewallFile, []byte(firewallScript(rules)), 0o600)
	set(rules, 4, "a stale boot copy")
	set(firewallRules(SecurityConfig{Firewall: true}, false), 5, "other rules")
	if !firewallLoaded(t.Context(), firewallRules(SecurityConfig{Firewall: true}, false)) {
		t.Fatal("the rules just loaded are not loaded")
	}
}

// Without nft moin can't tell whether its table is loaded. Where it
// loaded one, taking it down fails: it never counts as no firewall.
func TestRemoveFirewallWithoutNft(t *testing.T) {
	fakeFirewall(t)
	t.Setenv("PATH", t.TempDir())
	if err := removeFirewall(t.Context()); err != nil {
		t.Fatalf("a server moin never closed: %v", err)
	}
	os.WriteFile(firewallFile, []byte("table inet moin {\n}\n"), 0o600)
	if err := removeFirewall(t.Context()); !errors.Is(err, errNoNft) {
		t.Fatalf("err = %v, want errNoNft", err)
	}
	if !exists(firewallFile) {
		t.Fatal("the boot copy is gone, with the table maybe still loaded")
	}
	if err := unlockSSH(t.Context(), t.TempDir()); !errors.Is(err, errNoNft) {
		t.Fatalf("unlock: %v, want errNoNft", err)
	}
}

// confirm stops the guard only when the kernel has what the config says:
// not after a save the rules never followed, not when the config can't
// be read.
func TestConfirmKeepsTheGuardUntilTheRulesAreLoaded(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	bin := fakeKernel(t)
	fakeCommand(t, "tailscale", `echo '{"BackendState":"NeedsLogin"}'`)
	dir := t.TempDir()
	stopped := func() bool { return strings.Contains(readFile(filepath.Join(bin, "log")), "stop "+guardUnit) }
	// Saved, but never loaded.
	os.WriteFile(config, []byte("security:\n  ssh_on_tailscale: true\n  firewall: true\n"), 0o600)
	if _, err := ConfirmHere(t.Context(), dir); err == nil || stopped() {
		t.Fatalf("rules not loaded: err %v, stopped %v", err, stopped())
	}
	os.WriteFile(config, []byte("security:\n  firewall: true\ntypo: yes\n"), 0o600)
	if _, err := ConfirmHere(t.Context(), dir); err == nil || stopped() {
		t.Fatalf("a config that can't be read: err %v, stopped %v", err, stopped())
	}
	os.WriteFile(config, []byte("security:\n  ssh_on_tailscale: true\n  firewall: true\n"), 0o600)
	if err := setFirewall(t.Context(), fixedRules(firewallRules(SecurityConfig{SSHOnTailscale: true, Firewall: true}, false)), false); err != nil {
		t.Fatal(err)
	}
	if _, err := ConfirmHere(t.Context(), dir); err != nil || !stopped() {
		t.Fatalf("rules loaded: err %v, stopped %v", err, stopped())
	}
}

// fixedRules gives rules to setFirewall.
func fixedRules(rules string) func() (string, error) {
	return func() (string, error) { return rules, nil }
}

// Only one moin process changes the firewall at a time: the next waits
// for the lock.
func TestFirewallWaitsForTheLock(t *testing.T) {
	bin := fakeKernel(t)
	unlock, err := fileLock(firewallFile + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error)
	go func() {
		done <- setFirewall(t.Context(), fixedRules(firewallRules(SecurityConfig{Firewall: true}, true)), false)
	}()
	time.Sleep(200 * time.Millisecond)
	if log := readFile(filepath.Join(bin, "log")); log != "" {
		t.Fatalf("it ran while another held the lock:\n%s", log)
	}
	unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readFile(filepath.Join(bin, "log")), "nft -f") {
		t.Fatal("no load after the lock")
	}
}

// moin unlock always loads its rules: also when the boot copy says they
// are loaded, while the kernel still keeps port 22 closed.
func TestUnlockAlwaysLoads(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	os.WriteFile(config, []byte("security:\n  ssh_on_tailscale: true\n  firewall: true\n"), 0o600)
	bin := fakeKernel(t)
	closed, open := firewallRules(SecurityConfig{SSHOnTailscale: true, Firewall: true}, false), firewallRules(SecurityConfig{Firewall: true}, false)
	if err := setFirewall(t.Context(), fixedRules(closed), false); err != nil {
		t.Fatal(err)
	}
	loaded, _ := listFirewall(t.Context())
	os.WriteFile(firewallFile, []byte(bootCopy(open, loaded)), 0o600)
	if err := unlockSSH(t.Context(), t.TempDir()); err != nil && !strings.Contains(err.Error(), "sshd") {
		t.Fatal(err)
	}
	if table := readFile(filepath.Join(bin, "table")); !strings.Contains(table, "\t\ttcp dport 22 accept") {
		t.Fatalf("port 22 stays closed:\n%s", table)
	}
}

// The round reads the config again under the lock: what moin unlock saved
// after the round began counts.
func TestRoundReadsTheConfigAgain(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	os.WriteFile(config, []byte("security:\n  firewall: true\n"), 0o600)
	bin := fakeKernel(t)
	dir := t.TempDir()
	s := &security{apps: newApps(dir), config: SecurityConfig{SSHOnTailscale: true, Firewall: true}}
	if err := setFirewall(t.Context(), s.rulesNow, false); err != nil {
		t.Fatal(err)
	}
	if table := readFile(filepath.Join(bin, "table")); !strings.Contains(table, "\t\ttcp dport 22 accept") {
		t.Fatalf("the round closed port 22 from what it read before:\n%s", table)
	}
}

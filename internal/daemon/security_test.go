package daemon

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
				"type filter hook forward priority filter - 1; policy accept;",
				"ct status dnat ct original proto-dst { 80, 443 } accept",
				`ct status dnat iifname "tailscale0" accept`,
				"ct status dnat drop"},
			unwants: []string{`knock_ssh drop`, `knock_http drop`, "\t\tiifname \"tailscale0\" accept"},
		},
		{
			name:   "firewall tunnel ssh on tailscale",
			config: SecurityConfig{Firewall: true, SSHOnTailscale: true, TunnelToken: "token"},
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

func fakeCommand(t *testing.T, name, script string) string {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return bin
}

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

func TestSecureNeedsATailnetToCloseSSH(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	fakeCommand(t, "tailscale", `echo '{"BackendState":"NeedsLogin"}'`)
	_, err := SecureHere(t.Context(), t.TempDir(), Secure{CloseSSH: true}, new(strings.Builder))
	if err == nil || !strings.Contains(err.Error(), "no tailnet") {
		t.Fatalf("err = %v", err)
	}
}

func TestTokenLabel(t *testing.T) {
	token := base64.StdEncoding.EncodeToString([]byte(`{"a":"account","t":"tunnel-id","s":"secret-secret"}`))
	label := tokenLabel(token)
	if len(label) != 12 || strings.Contains(token, label) || label == tokenLabel(token+"x") || tokenLabel("") != "" {
		t.Fatalf("label %q for %q", label, token)
	}
}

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

func readFile(path string) string {
	body, _ := os.ReadFile(path)
	return string(body)
}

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

func TestUnlockKeepsTheFirewall(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	if err := os.WriteFile(config, []byte("security:\n  ssh_on_tailscale: true\n  firewall: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := fakeFirewall(t)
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

func TestConfirmKeepsTheGuardUntilTheRulesAreLoaded(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	bin := fakeKernel(t)
	fakeCommand(t, "tailscale", `echo '{"BackendState":"NeedsLogin"}'`)
	dir := t.TempDir()
	stopped := func() bool { return strings.Contains(readFile(filepath.Join(bin, "log")), "stop "+guardUnit) }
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

func fixedRules(rules string) func() (string, error) {
	return func() (string, error) { return rules, nil }
}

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

package daemon

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestFirewallRules(t *testing.T) {
	useSSHConfig(t, "", nil)
	if rules := firewallRules(SecurityConfig{}, true); rules != "" {
		t.Fatalf("nothing closed, but rules:\n%s", rules)
	}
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
				`iifname != "tailscale0" tcp dport 22 drop`},
			unwants: []string{"policy drop", "dport 80", "dport 443", "counter", "chain forward"},
		},
		{
			name:   "firewall web direct ssh public",
			config: SecurityConfig{Firewall: true},
			web:    true,
			want: []string{"policy drop", "ct state established,related accept", "tcp dport 22 accept",
				"tcp dport 80 accept", "tcp dport 443 accept", "udp dport 41641 accept",
				"type filter hook forward priority filter - 1; policy accept;",
				"ct status dnat ct original proto-dst { 80, 443 } accept",
				`ct status dnat iifname "tailscale0" accept`,
				"ct status dnat drop"},
			unwants: []string{"counter", "\t\tiifname \"tailscale0\" accept"},
		},
		{
			name:   "firewall tunnel ssh on tailscale",
			config: SecurityConfig{Firewall: true, SSHOnTailscale: true, TunnelToken: "token"},
			want: []string{"policy drop", `iifname "tailscale0" accept`, "udp dport 41641 accept",
				"ct status dnat drop"},
			unwants: []string{"tcp dport 80 accept", "tcp dport 443 accept", "\t\ttcp dport 22 accept", "proto-dst { 80, 443 }", "counter"},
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
		if path := os.Getenv("MOIN_WRITE_RULES"); path != "" {
			os.WriteFile(filepath.Join(path, strings.ReplaceAll(c.name, " ", "-")+".nft"), []byte(rules), 0o644)
		}
	}
}

func useSSHConfig(t *testing.T, main string, dropIns map[string]string) {
	t.Helper()
	dir := t.TempDir()
	oldFile, oldDir, oldProbe := sshdConfigFile, sshdConfigDir, probeSystemSSH
	sshdConfigFile = filepath.Join(dir, "sshd_config")
	sshdConfigDir = filepath.Join(dir, "sshd_config.d")
	probeSystemSSH = false
	t.Cleanup(func() { sshdConfigFile, sshdConfigDir, probeSystemSSH = oldFile, oldDir, oldProbe })
	if main != "" {
		if err := os.WriteFile(sshdConfigFile, []byte(main), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if len(dropIns) > 0 {
		if err := os.MkdirAll(sshdConfigDir, 0o700); err != nil {
			t.Fatal(err)
		}
		for name, content := range dropIns {
			if err := os.WriteFile(filepath.Join(sshdConfigDir, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func useProcNetTCP(t *testing.T, lines string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "tcp")
	if err := os.WriteFile(file, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	old := procNetTCPFiles
	procNetTCPFiles = []string{file}
	t.Cleanup(func() { procNetTCPFiles = old })
}

func TestFirewallRulesAllowDHCPv6(t *testing.T) {
	useSSHConfig(t, "", nil)
	rules := firewallRules(SecurityConfig{Firewall: true}, true)
	want := "ip6 saddr fe80::/10 udp sport 547 udp dport 546 accept"
	if !strings.Contains(rules, want) {
		t.Fatalf("firewall rules miss DHCPv6 rule %q:\n%s", want, rules)
	}
}

func TestSSHPortsDefaultAndCustom(t *testing.T) {
	useSSHConfig(t, "", nil)
	if got := sshPorts(); !slices.Equal(got, []int{22}) {
		t.Fatalf("missing config sshPorts() = %v, want [22]", got)
	}

	useSSHConfig(t, "#Port 2222\nPort 0\nPort 70000\nPort nope\nMatch User ops\nPort 2223\n", nil)
	if got := sshPorts(); !slices.Equal(got, []int{22}) {
		t.Fatalf("commented/invalid/match sshPorts() = %v, want [22]", got)
	}

	useSSHConfig(t, "Port 2222\n", nil)
	if got := sshPorts(); !slices.Equal(got, []int{2222}) {
		t.Fatalf("custom sshPorts() = %v, want [2222]", got)
	}

	useSSHConfig(t, "Port=2222\n", map[string]string{
		"10-extra.conf": "port 2200\nPort 2222\n",
	})
	if got := sshPorts(); !slices.Equal(got, []int{2200, 2222}) {
		t.Fatalf("drop-in sshPorts() = %v, want [2200 2222]", got)
	}
}

func TestFirewallRulesCustomSSHPort(t *testing.T) {
	useSSHConfig(t, "Port 2222\n", nil)

	if got := openPorts(SecurityConfig{Firewall: true}, false); !slices.Equal(got, []string{"2222/tcp", "41641/udp"}) {
		t.Fatalf("openPorts = %v, want [2222/tcp 41641/udp]", got)
	}

	sshOnly := firewallRules(SecurityConfig{SSHOnTailscale: true}, false)
	if !strings.Contains(sshOnly, `iifname != "tailscale0" tcp dport 2222 drop`) || strings.Contains(sshOnly, "dport 22 ") {
		t.Fatalf("ssh-only rules wrong for custom port:\n%s", sshOnly)
	}

	publicFW := firewallRules(SecurityConfig{Firewall: true}, false)
	if !strings.Contains(publicFW, "\t\ttcp dport 2222 accept") || strings.Contains(publicFW, "tcp dport 22 accept") {
		t.Fatalf("public firewall rules wrong for custom port:\n%s", publicFW)
	}

	tailnetFW := firewallRules(SecurityConfig{Firewall: true, SSHOnTailscale: true}, false)
	if strings.Contains(tailnetFW, "tcp dport 2222 accept") || strings.Contains(tailnetFW, "tcp dport 22 accept") {
		t.Fatalf("tailnet firewall rules left SSH open:\n%s", tailnetFW)
	}
}

func TestPublicSSHCustomPort(t *testing.T) {
	fakeKernel(t)
	useSSHConfig(t, "Port 2222\n", nil)
	useProcNetTCP(t, "  sl  local_address rem_address   st\n   0: 00000000:08AE 00000000:0000 0A 00000000:00000000\n")

	if !publicSSH(t.Context(), SecurityConfig{}) {
		t.Fatal("publicSSH = false when sshd listens on custom port 2222")
	}
	if !publicSSH(t.Context(), SecurityConfig{SSHOnTailscale: true}) {
		t.Fatal("publicSSH = false without loaded firewall table")
	}
	if err := setFirewall(t.Context(), fixedRules(firewallRules(SecurityConfig{SSHOnTailscale: true, Firewall: true}, false)), false); err != nil {
		t.Fatal(err)
	}
	if publicSSH(t.Context(), SecurityConfig{SSHOnTailscale: true, Firewall: true}) {
		t.Fatal("publicSSH = true even though firewall blocks custom port 2222")
	}
}

func TestUnlockCustomSSHPort(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	if err := os.WriteFile(config, []byte("security:\n  ssh_on_tailscale: true\n  firewall: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := fakeKernel(t)
	useSSHConfig(t, "Port 2222\n", nil)
	useProcNetTCP(t, "  sl  local_address rem_address   st\n   0: 00000000:08AE 00000000:0000 0A 00000000:00000000\n")

	closed := firewallRules(SecurityConfig{SSHOnTailscale: true, Firewall: true}, false)
	if err := setFirewall(t.Context(), fixedRules(closed), false); err != nil {
		t.Fatal(err)
	}
	if err := unlockSSH(t.Context(), t.TempDir()); err != nil {
		t.Fatalf("unlockSSH: %v", err)
	}
	table := readFile(filepath.Join(bin, "table"))
	if !strings.Contains(table, "policy drop") || !strings.Contains(table, "\t\ttcp dport 2222 accept") || strings.Contains(table, "\t\ttcp dport 22 accept") {
		t.Fatalf("unlock did not open custom port 2222:\n%s", table)
	}
	if log := readFile(filepath.Join(bin, "log")); strings.Contains(log, "systemctl enable --now ssh.service") {
		t.Fatalf("unlock restarted sshd even though port 2222 is already listening:\n%s", log)
	}

	if err := os.WriteFile(config, []byte("security:\n  ssh_on_tailscale: true\ntypo: yes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := unlockSSH(t.Context(), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "Port 2222 is open now") {
		t.Fatalf("unreadable config unlock err = %v, want Port 2222 message", err)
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
	tailnet, err := JoinTailnetOnServer(context.Background(), key, new(strings.Builder))
	if err != nil || tailnet != (Tailnet{IP: "100.64.0.7", Name: "prod.tail0000.ts.net"}) {
		t.Fatalf("JoinTailnetOnServer = %+v, %v", tailnet, err)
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
	_, err := SecureOnServer(t.Context(), t.TempDir(), Secure{CloseSSH: true}, new(strings.Builder))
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
	useSSHConfig(t, "", nil)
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
	if got, _, err := loadSecurity(); err != nil || got != (SecurityConfig{Firewall: true}) {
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
	if err := putBackSecurity(t.Context(), newApps(dir)); err != nil {
		t.Fatalf("a server that closed nothing: %v", err)
	}
	if err := os.WriteFile(config, []byte("security:\n  firewall: true\ntypo: yes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := putBackSecurity(t.Context(), newApps(dir)); err == nil {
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
	if _, err := SecureOnServer(t.Context(), t.TempDir(), Secure{Firewall: true}, new(strings.Builder)); err == nil {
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
	if _, err := ConfirmOnServer(t.Context(), dir); err == nil || stopped() {
		t.Fatalf("rules not loaded: err %v, stopped %v", err, stopped())
	}
	os.WriteFile(config, []byte("security:\n  firewall: true\ntypo: yes\n"), 0o600)
	if _, err := ConfirmOnServer(t.Context(), dir); err == nil || stopped() {
		t.Fatalf("a config that can't be read: err %v, stopped %v", err, stopped())
	}
	os.WriteFile(config, []byte("security:\n  ssh_on_tailscale: true\n  firewall: true\n"), 0o600)
	if err := setFirewall(t.Context(), fixedRules(firewallRules(SecurityConfig{SSHOnTailscale: true, Firewall: true}, false)), false); err != nil {
		t.Fatal(err)
	}
	if _, err := ConfirmOnServer(t.Context(), dir); err != nil || !stopped() {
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

func TestWaitTunnelRequiresCurrentRunningLogs(t *testing.T) {
	oldWait, oldPoll := tunnelWait, tunnelPoll
	tunnelWait, tunnelPoll = 40*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { tunnelWait, tunnelPoll = oldWait, oldPoll })

	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
case "$1" in
inspect) cat "$dir/inspect" ;;
logs)
	echo "$*" >> "$dir/logs-args"
	if [ "$2" = "--since" ] && [ -f "$dir/fresh-$3" ]; then
		echo "INF Registered tunnel connection"
	elif [ "$2" != "--since" ]; then
		echo "INF Registered tunnel connection"
	fi
	;;
esac
`)

	started := "2026-12-26T10:00:00.123456789Z"
	if err := os.WriteFile(filepath.Join(bin, "inspect"), []byte("false "+started+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := waitTunnel(context.Background()); err == nil {
		t.Fatal("stopped tunnel with old logs counted as connected")
	}

	if err := os.WriteFile(filepath.Join(bin, "inspect"), []byte("true "+started+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := waitTunnel(context.Background()); err == nil {
		t.Fatal("running tunnel with only pre-start logs counted as connected")
	}
	args := readFile(filepath.Join(bin, "logs-args"))
	if !strings.Contains(args, "logs --since "+started+" "+tunnelName) {
		t.Fatalf("docker logs args = %q, want --since %s", args, started)
	}

	if err := os.WriteFile(filepath.Join(bin, "fresh-"+started), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := waitTunnel(context.Background()); err != nil {
		t.Fatalf("running tunnel with fresh logs failed: %v", err)
	}
}

func TestSecureTunnelLockAndCanceledRollback(t *testing.T) {
	oldWait, oldPoll := tunnelWait, tunnelPoll
	tunnelWait, tunnelPoll = 5*time.Second, 20*time.Millisecond
	t.Cleanup(func() { tunnelWait, tunnelPoll = oldWait, oldPoll })

	dir := t.TempDir()
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	bin := fakeFirewall(t)
	token := base64.StdEncoding.EncodeToString([]byte(`{"t":"tunnel-id"}`))
	docker := `#!/bin/sh
dir=$(dirname "$0")
echo "docker $*" >> "$dir/docker.log"
case "$1" in
inspect)
	case "$*" in
	*StartedAt*)
		if [ ! -f "$dir/signaled" ]; then
			touch "$dir/signaled"
			echo x > "$dir/waiting.fifo"
		fi
		[ -f "$dir/running" ] || exit 1
		echo "true 2026-12-26T10:00:00Z"
		;;
	*)
		[ -f "$dir/running" ] || exit 1
		cat "$dir/running"
		;;
	esac
	;;
run)
	echo "true ` + tunnelImage + ` ` + tokenLabel(token) + `" > "$dir/running"
	;;
rm)
	rm -f "$dir/running"
	;;
logs)
	exit 0
	;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(docker), 0o755); err != nil {
		t.Fatal(err)
	}

	fifo := filepath.Join(bin, "waiting.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	pipe, err := os.OpenFile(fifo, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer pipe.Close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	lockHeld := make(chan bool, 1)
	go func() {
		var buf [1]byte
		_, _ = pipe.Read(buf[:])
		unlock, ok := tryFileLock(newApps(dir).lockFile(".tunnel"))
		if ok {
			unlock()
		}
		lockHeld <- !ok
		cancel()
	}()

	_, err = SecureOnServer(ctx, dir, Secure{TunnelToken: token}, io.Discard)
	_, _ = pipe.Write([]byte("e"))
	held := <-lockHeld
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if !held {
		t.Fatal("SecureOnServer did not hold tunnel lock during waitTunnel")
	}
	if unlock, ok := tryFileLock(newApps(dir).lockFile(".tunnel")); !ok {
		t.Fatal("tunnel lock was not released after rollback")
	} else {
		unlock()
	}
	if _, statErr := os.Stat(filepath.Join(bin, "running")); !os.IsNotExist(statErr) {
		t.Fatalf("unsaved tunnel container still running after canceled rollback:\n%s", readFile(filepath.Join(bin, "docker.log")))
	}
	if log := readFile(filepath.Join(bin, "docker.log")); !strings.Contains(log, "docker rm -f "+tunnelName) {
		t.Fatalf("rollback did not remove tunnel container:\n%s", log)
	}
}

func TestSyncTunnelHoldsLockAndRereadsConfig(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("MOIN_CONFIG", config)
	if err := os.WriteFile(config, []byte("security:\n  firewall: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	token := base64.StdEncoding.EncodeToString([]byte(`{"t":"tunnel-id"}`))
	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
case "$1" in
inspect)
	echo "true `+tunnelImage+` `+tokenLabel(token)+`"
	echo x > "$dir/entered.fifo"
	read -r _ < "$dir/release.fifo"
	;;
rm) echo "$*" >> "$dir/rm" ;;
run) echo "$*" >> "$dir/run" ;;
esac
`)
	entered := filepath.Join(bin, "entered.fifo")
	release := filepath.Join(bin, "release.fifo")
	for _, path := range []string{entered, release} {
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	enteredPipe, err := os.OpenFile(entered, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer enteredPipe.Close()
	releasePipe, err := os.OpenFile(release, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer releasePipe.Close()

	s := &security{apps: newApps(dir), config: SecurityConfig{Firewall: true}}
	unlock, err := fileLock(s.tunnelLockFile())
	if err != nil {
		t.Fatal(err)
	}
	syncErr := make(chan error, 1)
	go func() {
		err := s.syncTunnel(t.Context())
		syncErr <- err
		_, _ = enteredPipe.Write([]byte("e"))
	}()

	if err := os.WriteFile(config, []byte("security:\n  firewall: true\n  tunnel_token: "+token+"\n"), 0o600); err != nil {
		unlock()
		t.Fatal(err)
	}
	unlock()

	var buf [1]byte
	if _, err := enteredPipe.Read(buf[:]); err != nil {
		t.Fatal(err)
	}
	if buf[0] != 'x' {
		t.Fatalf("syncTunnel exited before docker inspect: %v", <-syncErr)
	}
	if other, ok := tryFileLock(s.tunnelLockFile()); ok {
		other()
		t.Error("syncTunnel did not hold tunnel lock during ensureTunnel")
	}
	if _, err := releasePipe.Write([]byte("x\n")); err != nil {
		t.Fatal(err)
	}
	if err := <-syncErr; err != nil {
		t.Fatalf("syncTunnel: %v", err)
	}
	if rm := readFile(filepath.Join(bin, "rm")); rm != "" {
		t.Fatalf("syncTunnel removed new tunnel using stale config: %s", rm)
	}
}

func TestParseSSHPortsQuotesListenAddressAndSocket(t *testing.T) {
	got := parseSSHPorts("Port \"2222\"\nListenAddress 0.0.0.0:2223\nListenAddress [::]:2224\nMatch User root\nPort 9999\n")
	if !slices.Equal(got, []int{2222, 2223, 2224}) {
		t.Fatalf("parseSSHPorts = %v, want [2222 2223 2224]", got)
	}
	sock := parseSocketSSHPorts("[::]:2225 0.0.0.0:2226 2227 (Stream)")
	if !slices.Equal(sock, []int{2225, 2226, 2227}) {
		t.Fatalf("parseSocketSSHPorts = %v, want [2225 2226 2227]", sock)
	}
}

func TestEnsureTunnelHardeningAndImageParity(t *testing.T) {
	composeTunnel, err := os.ReadFile(filepath.Join("..", "..", "cloud", "deploy", "compose.tunnel.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(composeTunnel), "image: "+tunnelImage) {
		t.Fatalf("cloud/deploy/compose.tunnel.yml does not match tunnelImage %q", tunnelImage)
	}

	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
case "$1" in
inspect) exit 1 ;;
run) echo "$*" > "$dir/run" ;;
esac
`)
	s := &security{apps: newApps(t.TempDir())}
	token := base64.StdEncoding.EncodeToString([]byte(`{"t":"tunnel-id"}`))
	if err := s.ensureTunnel(t.Context(), token); err != nil {
		t.Fatalf("ensureTunnel: %v", err)
	}
	got := readFile(filepath.Join(bin, "run"))
	for _, want := range []string{
		"--read-only",
		"--cap-drop ALL",
		"--security-opt no-new-privileges:true",
		tunnelImage,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("ensureTunnel docker run missing %q: %s", want, got)
		}
	}
}

func TestSSHPortsIgnoresInactiveSocket(t *testing.T) {
	cases := []struct {
		name   string
		output string
		want   []int
	}{
		{
			name:   "inactive socket does not add port 22",
			output: "Listen=[::]:22 (Stream)\nActiveState=inactive\n",
			want:   []int{2222},
		},
		{
			name:   "active socket adds port 22",
			output: "Listen=[::]:22 (Stream)\nActiveState=active\n",
			want:   []int{22, 2222},
		},
		{
			name:   "active socket with multiple listen lines",
			output: "ActiveState=active\nListen=[::]:2225 (Stream)\nListen=0.0.0.0:2226 (Stream)\n",
			want:   []int{2222, 2225, 2226},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			useSSHConfig(t, "Port 2222\n", nil)
			probeSystemSSH = true
			fakeCommand(t, "sshd", "exit 1\n")
			fakeCommand(t, "systemctl", `case "$*" in
"show -p ActiveState -p Listen ssh.socket")
	printf '%s' '`+tc.output+`'
	;;
*)
	echo "unexpected systemctl call: $*" >&2
	exit 1
	;;
esac
`)
			if got := sshPorts(); !slices.Equal(got, tc.want) {
				t.Fatalf("sshPorts() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestOutsidePortsRangesAndSingle(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  []string
	}{
		{
			name:  "contiguous host port range stays single entry",
			input: "0.0.0.0:8000-8002->8000-8002/tcp",
			want:  []string{"8000-8002/tcp"},
		},
		{
			name:  "equal range collapses to single port",
			input: "0.0.0.0:8000-8000->8000-8000/tcp",
			want:  []string{"8000/tcp"},
		},
		{
			name:  "mixed ipv4 ipv6 ranges single loopback and exposed",
			input: "0.0.0.0:8000-8002->8000-8002/tcp, [::]:8000-8002->8000-8002/tcp, 0.0.0.0:9000->9000/tcp, 127.0.0.1:5432->5432/tcp, [::1]:8000-8002->8000-8002/tcp, 3000/tcp",
			want:  []string{"8000-8002/tcp", "9000/tcp"},
		},
		{
			name:  "single tcp and udp ports",
			input: "0.0.0.0:5353->5353/udp, 0.0.0.0:8080->80/tcp",
			want:  []string{"5353/udp", "8080/tcp"},
		},
		{
			name:  "wide webrtc range stays single entry under cloud limit",
			input: "0.0.0.0:10000-10059->10000-10059/udp, [::]:10000-10059->10000-10059/udp",
			want:  []string{"10000-10059/udp"},
		},
		{
			name:  "reversed range ignored",
			input: "0.0.0.0:8005-8000->8005-8000/tcp",
			want:  []string{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := outsidePorts(tc.input); !slices.Equal(got, tc.want) {
				t.Fatalf("outsidePorts(%q) = %v, want %v", tc.input, got, tc.want)
			}
		})
	}
}

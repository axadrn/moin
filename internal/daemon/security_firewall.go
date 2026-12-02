package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/build"
)

// The firewall is one nftables table of moin's, inet moin, with two
// chains. input guards the server itself. forward guards the ports apps
// publish, which Docker's rules let in from everywhere: they pass through
// forward, never through input.

const (
	tailscalePort = "41641"
	// tailnetInterface is the network card Tailscale makes. What comes in
	// on it comes from the tailnet.
	tailnetInterface = "tailscale0"
	// newConnection matches the first packet of a TCP connection: a knock
	// counts connection attempts, not packets.
	newConnection = "tcp flags & (syn | ack) == syn"
)

// The rules live in a file too, and a small unit loads it at boot.
var (
	firewallFile     = "/etc/" + build.Name + "/firewall.nft"
	firewallUnitFile = "/etc/systemd/system/" + build.Name + "-firewall.service"
)

// firewallUnit is the boot unit that loads the rules with nft at path.
func firewallUnit(nft string) string {
	return `[Unit]
Description=` + build.Name + ` firewall, before the network comes up
DefaultDependencies=no
Before=network-pre.target
Wants=network-pre.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=` + nft + ` -f ` + firewallFile + `

[Install]
WantedBy=sysinit.target
`
}

// openPorts are the ports the firewall lets in from everywhere. web
// opens 80 and 443 (security.web).
func openPorts(config SecurityConfig, web bool) []string {
	ports := []string{}
	if !config.SSHOnTailscale {
		ports = append(ports, "22/tcp")
	}
	if web {
		ports = append(ports, "80/tcp", "443/tcp")
	}
	// Tailscale's direct connections. Closed, it still works, through
	// its relays.
	return append(ports, tailscalePort+"/udp")
}

// firewallRules is moin's nftables table for config, "" when nothing is
// closed. web opens 80 and 443 (security.web). Each connection attempt it
// drops on a well-known port counts under that port's name (knockPorts).
func firewallRules(config SecurityConfig, web bool) string {
	if !config.SSHOnTailscale && !config.Firewall {
		return ""
	}
	var rules strings.Builder
	fmt.Fprintf(&rules, "table inet %s {\n", firewallTable)
	for _, knock := range knockNames() {
		fmt.Fprintf(&rules, "\tcounter %s {\n\t}\n", knockCounter(knock))
	}
	rule := func(text string) { rules.WriteString("\t\t" + text + "\n") }
	rules.WriteString("\tchain input {\n")
	if !config.Firewall {
		// Only SSH closes. Everything else comes in as before.
		rule("type filter hook input priority filter; policy accept;")
		rule("ct state established,related accept")
		rule("iif lo accept")
		rule(fmt.Sprintf("iifname != %q tcp dport 22 %s counter name %s drop", tailnetInterface, newConnection, knockCounter("ssh")))
		rule(fmt.Sprintf("iifname != %q tcp dport 22 drop", tailnetInterface))
		rules.WriteString("\t}\n}\n")
		return rules.String()
	}
	rule("type filter hook input priority filter; policy drop;")
	rule("ct state established,related accept")
	rule("ct state invalid drop")
	rule("iif lo accept")
	rule("ip protocol icmp accept")
	rule("ip6 nexthdr icmpv6 accept")
	// The answer of the provider's DHCP server, for the address.
	rule("udp sport 67 udp dport 68 accept")
	if config.SSHOnTailscale {
		// Your tailnet is yours: SSH on any port, and what else you run
		// for it.
		rule(fmt.Sprintf("iifname %q accept", tailnetInterface))
	}
	open := openPorts(config, web)
	for _, port := range open {
		number, protocol, _ := strings.Cut(port, "/")
		rule(fmt.Sprintf("%s dport %s accept", protocol, number))
	}
	for _, knock := range knockPorts {
		closed := slices.DeleteFunc(slices.Clone(knock.Ports), func(port int) bool { return slices.Contains(open, fmt.Sprintf("%d/tcp", port)) })
		if len(closed) > 0 {
			rule(fmt.Sprintf("tcp dport %s %s counter name %s drop", portSet(closed), newConnection, knockCounter(knock.Name)))
		}
	}
	rule(fmt.Sprintf("%s counter name %s drop", newConnection, knockCounter(knockOther)))
	rules.WriteString("\t}\n")
	// A port an app publishes reaches it through Docker's forward rules.
	// This chain comes first and lets in only what comes from the
	// tailnet or from the containers themselves, and the web.
	rules.WriteString("\tchain forward {\n")
	rule("type filter hook forward priority filter - 1; policy accept;")
	rule(fmt.Sprintf("ct status dnat iifname %q accept", tailnetInterface))
	rule(`ct status dnat iifname "docker0" accept`)
	rule(`ct status dnat iifname "br-*" accept`)
	if web {
		rule("ct status dnat ct original proto-dst { 80, 443 } accept")
	}
	rule("ct status dnat drop")
	rules.WriteString("\t}\n}\n")
	return rules.String()
}

// portSet writes ports for nftables: 22, or { 23, 2323 }.
func portSet(ports []int) string {
	if len(ports) == 1 {
		return fmt.Sprint(ports[0])
	}
	words := make([]string, len(ports))
	for i, port := range ports {
		words[i] = fmt.Sprint(port)
	}
	return "{ " + strings.Join(words, ", ") + " }"
}

// errNoNft is the firewall's problem on a server without nftables.
var errNoNft = errors.New("nftables is not installed. Install the package nftables")

// installNft installs nftables on a server that lacks it, with apt.
func installNft(ctx context.Context, out io.Writer) error {
	if _, err := exec.LookPath("nft"); err == nil {
		return nil
	}
	if _, err := exec.LookPath("apt-get"); err != nil {
		return errNoNft
	}
	fmt.Fprintln(out, "installing nftables, the firewall of Linux")
	command := exec.CommandContext(ctx, "apt-get", "install", "-y", "-q", "nftables")
	command.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("install nftables: %s", lastLine(string(output)))
	}
	return nil
}

// setFirewall makes the rules that rules gives the kernel's firewall, or
// takes moin's table away when it gives "". It holds a lock across every
// moin process on the server, so two never mix their rules, and rules
// runs under it: what it reads of the config is what is saved right then.
// When the kernel has the rules loaded already, they stay: a reload would
// lose the knocks counted since the last read. Anything else loads them
// again: other rules, a table someone changed or removed, or a boot copy
// that is not theirs. force loads them in any case.
func setFirewall(ctx context.Context, rules func() (string, error), force bool) error {
	unlock, err := fileLock(firewallFile + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	text, err := rules()
	if err != nil {
		return err
	}
	if text == "" {
		return dropFirewall(ctx)
	}
	nft, err := exec.LookPath("nft")
	if err != nil {
		return errNoNft
	}
	if force || !firewallLoaded(ctx, text) {
		command := exec.CommandContext(ctx, nft, "-f", "-")
		command.Stdin = strings.NewReader(firewallScript(text))
		if output, err := command.CombinedOutput(); err != nil {
			return fmt.Errorf("firewall: %s", strings.TrimSpace(string(output)))
		}
		loaded, err := listFirewall(ctx)
		if err != nil {
			return err
		}
		if err := writeWhole(firewallFile, []byte(bootCopy(text, loaded))); err != nil {
			return err
		}
	}
	return installFirewallUnit(ctx, nft)
}

// firewallScript loads rules in one step: it makes moin's table, takes it
// away and adds it again with rules. No packet ever sees half of it.
func firewallScript(rules string) string {
	return "table inet " + firewallTable + "\ndelete table inet " + firewallTable + "\n" + rules
}

// bootCopy is firewallFile, the copy of rules the boot unit loads. After
// them come, as comments nft skips, the rules as the kernel showed them
// right after it loaded them: nft writes them in its own words.
func bootCopy(rules, loaded string) string {
	var file strings.Builder
	file.WriteString(firewallScript(rules))
	file.WriteString("\n# What `nft list table inet " + firewallTable + "` showed right after these rules loaded.\n")
	file.WriteString("# The daemon compares it with the kernel each round, and loads the rules again when they differ.\n")
	for line := range strings.Lines(loaded) {
		file.WriteString("# " + line)
	}
	return file.String()
}

// firewallLoaded says whether the kernel has rules loaded now, and
// nothing else in moin's table: the boot copy holds rules, and what the
// kernel shows now is what it showed right after it loaded them.
func firewallLoaded(ctx context.Context, rules string) bool {
	loaded, err := listFirewall(ctx)
	if err != nil {
		return false
	}
	body, _ := os.ReadFile(firewallFile)
	return string(body) == bootCopy(rules, loaded)
}

// listFirewall is moin's table as the kernel has it now, in nft's words.
// -s leaves out what changes by itself, like what the counters counted.
func listFirewall(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "nft", "-s", "list", "table", "inet", firewallTable).Output()
	if err != nil {
		return "", fmt.Errorf("list the firewall: %w", err)
	}
	return string(out), nil
}

// installFirewallUnit writes the boot unit once and enables it.
func installFirewallUnit(ctx context.Context, nft string) error {
	unit := firewallUnit(nft)
	if body, _ := os.ReadFile(firewallUnitFile); string(body) == unit {
		return nil
	}
	if err := writeWhole(firewallUnitFile, []byte(unit)); err != nil {
		return err
	}
	if err := os.Chmod(firewallUnitFile, 0o644); err != nil {
		return err
	}
	name := filepath.Base(firewallUnitFile)
	for _, args := range [][]string{{"daemon-reload"}, {"enable", name}} {
		if output, err := exec.CommandContext(ctx, "systemctl", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl %s: %s", strings.Join(args, " "), strings.TrimSpace(string(output)))
		}
	}
	return nil
}

// removeFirewall takes moin's table away, and the boot unit and the
// rules file with it. Without nft it can't tell whether the table is
// loaded: where moin loaded one, that is an error, never "no firewall".
func removeFirewall(ctx context.Context) error {
	unlock, err := fileLock(firewallFile + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	return dropFirewall(ctx)
}

// dropFirewall is removeFirewall, for setFirewall, which holds the lock.
func dropFirewall(ctx context.Context) error {
	nft, err := exec.LookPath("nft")
	if err != nil {
		if exists(firewallFile) || exists(firewallUnitFile) {
			return fmt.Errorf("take the firewall down: %w", errNoNft)
		}
		return nil
	}
	if exists(firewallUnitFile) {
		_ = exec.CommandContext(ctx, "systemctl", "disable", filepath.Base(firewallUnitFile)).Run()
		_ = os.Remove(firewallUnitFile)
		_ = exec.CommandContext(ctx, "systemctl", "daemon-reload").Run()
	}
	_ = os.Remove(firewallFile)
	if exec.CommandContext(ctx, nft, "list", "table", "inet", firewallTable).Run() != nil {
		return nil
	}
	if output, err := exec.CommandContext(ctx, nft, "delete", "table", "inet", firewallTable).CombinedOutput(); err != nil {
		return fmt.Errorf("firewall: %s", strings.TrimSpace(string(output)))
	}
	return nil
}

// tableLoaded says whether moin's rules are loaded now: its input chain,
// not just an empty table.
func tableLoaded(ctx context.Context) bool {
	return exec.CommandContext(ctx, "nft", "list", "chain", "inet", firewallTable, "input").Run() == nil
}

// publishedPort is one port in what `docker ps` says, like
// 0.0.0.0:5432->5432/tcp or [::1]:5432->5432/tcp: the host's address and
// port.
var publishedPort = regexp.MustCompile(`(\S+):(\d+)->\d+/(tcp|udp)`)

// publishedPorts are the ports the containers publish on the server, like
// 5432/tcp.
func publishedPorts(ctx context.Context) []string {
	out, err := exec.CommandContext(ctx, "docker", "ps", "--format", "{{.Ports}}").Output()
	if err != nil {
		return []string{}
	}
	return outsidePorts(string(out))
}

// PublishedPort is a port a service of an app publishes, like 8000/tcp.
type PublishedPort struct {
	Service string `json:"service"`
	Port    string `json:"port"`
}

// Text says what the port lets in, and how to keep it to the server.
func (p PublishedPort) Text() string {
	number, _, _ := strings.Cut(p.Port, "/")
	return fmt.Sprintf("%s publishes port %s to the internet, without HTTPS. Use expose: in compose.yml instead, or bind it to 127.0.0.1", p.Service, number)
}

// published are the ports the services of each app publish to the
// internet, past the proxy: without HTTPS and without the app's password.
// Behind moin's firewall only the tailnet reaches them, so there are none.
func (a *apps) published(ctx context.Context) map[string][]PublishedPort {
	found := map[string][]PublishedPort{}
	if config, _, _ := loadSecurity(filepath.Dir(a.dir)); config.Firewall && tableLoaded(ctx) {
		return found
	}
	out, err := a.output(ctx, "docker", "ps", "--filter", "label=com.docker.compose.project", "--format", `{{.Label "com.docker.compose.project"}} {{.Label "com.docker.compose.service"}} {{.Ports}}`)
	if err != nil {
		return found
	}
	apps := map[string]string{}
	for _, app := range a.names() {
		apps[a.projectOf(app)] = app
	}
	for line := range strings.Lines(out) {
		fields := strings.SplitN(strings.TrimSpace(line), " ", 3)
		if len(fields) < 3 || apps[fields[0]] == "" {
			continue
		}
		for _, port := range outsidePorts(fields[2]) {
			found[apps[fields[0]]] = append(found[apps[fields[0]]], PublishedPort{Service: fields[1], Port: port})
		}
	}
	return found
}

// outsidePorts are the ports in what `docker ps` says that others can
// reach: on every address or a public one. A port on loopback, like
// 127.0.0.1:8090, only the server itself reaches.
func outsidePorts(dockerPorts string) []string {
	ports := []string{}
	for _, match := range publishedPort.FindAllStringSubmatch(dockerPorts, -1) {
		ip, err := netip.ParseAddr(strings.Trim(match[1], "[]"))
		if err == nil && ip.IsLoopback() {
			continue
		}
		port := match[2] + "/" + match[3]
		if !slices.Contains(ports, port) {
			ports = append(ports, port)
		}
	}
	slices.Sort(ports)
	return ports
}

// listening says whether something listens on the TCP port, IPv4 or IPv6,
// from /proc/net.
func listening(port int) bool {
	local := fmt.Sprintf(":%04X", port)
	for _, file := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		body, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		for line := range strings.SplitSeq(string(body), "\n") {
			fields := strings.Fields(line)
			// 0A is LISTEN.
			if len(fields) > 3 && strings.HasSuffix(fields[1], local) && fields[3] == "0A" {
				return true
			}
		}
	}
	return false
}

// startSSHD starts sshd, now and at boot, when it does not listen.
func startSSHD(ctx context.Context) error {
	if listening(22) {
		return nil
	}
	for _, unit := range []string{"ssh.service", "sshd.service"} {
		if exec.CommandContext(ctx, "systemctl", "enable", "--now", unit).Run() == nil {
			return nil
		}
	}
	return errors.New("sshd did not start: start it with systemctl start ssh")
}

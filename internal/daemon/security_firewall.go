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

const (
	tailscalePort    = "41641"
	tailnetInterface = "tailscale0"
	newConnection    = "tcp flags & (syn | ack) == syn"
)

var (
	firewallFile     = "/etc/" + build.Name + "/firewall.nft"
	firewallUnitFile = "/etc/systemd/system/" + build.Name + "-firewall.service"
)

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

func openPorts(config SecurityConfig, web bool) []string {
	ports := []string{}
	if !config.SSHOnTailscale {
		ports = append(ports, "22/tcp")
	}
	if web {
		ports = append(ports, "80/tcp", "443/tcp")
	}
	return append(ports, tailscalePort+"/udp")
}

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
	rule("udp sport 67 udp dport 68 accept")
	if config.SSHOnTailscale {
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

var errNoNft = errors.New("nftables is not installed. Install the package nftables")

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

func firewallScript(rules string) string {
	return "table inet " + firewallTable + "\ndelete table inet " + firewallTable + "\n" + rules
}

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

func firewallLoaded(ctx context.Context, rules string) bool {
	loaded, err := listFirewall(ctx)
	if err != nil {
		return false
	}
	body, _ := os.ReadFile(firewallFile)
	return string(body) == bootCopy(rules, loaded)
}

func listFirewall(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "nft", "-s", "list", "table", "inet", firewallTable).Output()
	if err != nil {
		return "", fmt.Errorf("list the firewall: %w", err)
	}
	return string(out), nil
}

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

func removeFirewall(ctx context.Context) error {
	unlock, err := fileLock(firewallFile + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	return dropFirewall(ctx)
}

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

func tableLoaded(ctx context.Context) bool {
	return exec.CommandContext(ctx, "nft", "list", "chain", "inet", firewallTable, "input").Run() == nil
}

var publishedPort = regexp.MustCompile(`(\S+):(\d+)->\d+/(tcp|udp)`)

func publishedPorts(ctx context.Context) []string {
	out, err := exec.CommandContext(ctx, "docker", "ps", "--format", "{{.Ports}}").Output()
	if err != nil {
		return []string{}
	}
	return outsidePorts(string(out))
}

type PublishedPort struct {
	Service string `json:"service"`
	Port    string `json:"port"`
}

func (p PublishedPort) Text() string {
	number, _, _ := strings.Cut(p.Port, "/")
	return fmt.Sprintf("%s publishes port %s to the internet, without HTTPS. Use expose: in compose.yml instead, or bind it to 127.0.0.1", p.Service, number)
}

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

func listening(port int) bool {
	local := fmt.Sprintf(":%04X", port)
	for _, file := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		body, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		for line := range strings.SplitSeq(string(body), "\n") {
			fields := strings.Fields(line)
			if len(fields) > 3 && strings.HasSuffix(fields[1], local) && fields[3] == "0A" {
				return true
			}
		}
	}
	return false
}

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

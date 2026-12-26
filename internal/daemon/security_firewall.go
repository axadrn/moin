package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/axadrn/moin/internal/build"
)

const (
	tailscalePort    = "41641"
	tailnetInterface = "tailscale0"
)

var (
	firewallFile     = "/etc/" + build.Name + "/firewall.nft"
	firewallUnitFile = "/etc/systemd/system/" + build.Name + "-firewall.service"
	sshdConfigFile   = "/etc/ssh/sshd_config"
	sshdConfigDir    = "/etc/ssh/sshd_config.d"
	probeSystemSSH   = true
	procNetTCPFiles  = []string{"/proc/net/tcp", "/proc/net/tcp6"}
)

func sshPorts() []int {
	var ports []int
	if probeSystemSSH {
		if out, err := exec.Command("sshd", "-T").Output(); err == nil {
			ports = append(ports, parseSSHPorts(string(out))...)
		}
		if out, err := exec.Command("systemctl", "show", "-p", "ActiveState", "-p", "Listen", "ssh.socket").Output(); err == nil {
			ports = append(ports, parseSocketShow(string(out))...)
		}
	}
	var files []string
	if matches, err := filepath.Glob(filepath.Join(sshdConfigDir, "*.conf")); err == nil {
		files = append(files, matches...)
	}
	files = append(files, sshdConfigFile)
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		ports = append(ports, parseSSHPorts(string(body))...)
	}
	if len(ports) == 0 {
		return []int{22}
	}
	slices.Sort(ports)
	return slices.Compact(ports)
}

func parseSSHPorts(text string) []int {
	var ports []int
	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, value, ok := splitSSHDirective(trimmed)
		if !ok {
			continue
		}
		if strings.EqualFold(key, "match") {
			break
		}
		if port, ok := sshDirectivePort(key, value); ok {
			ports = append(ports, port)
		}
	}
	return ports
}

func sshDirectivePort(key, value string) (int, bool) {
	value = strings.Trim(value, "\"")
	if strings.EqualFold(key, "port") {
		return validPort(value)
	}
	if strings.EqualFold(key, "listenaddress") {
		_, portText, err := net.SplitHostPort(value)
		if err == nil {
			return validPort(portText)
		}
	}
	return 0, false
}

func parseSocketShow(text string) []int {
	active := false
	var listens []string
	for line := range strings.SplitSeq(text, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		if key == "ActiveState" {
			active = value == "active"
		}
		if key == "Listen" {
			listens = append(listens, value)
		}
	}
	if !active {
		return nil
	}
	var ports []int
	for _, listen := range listens {
		ports = append(ports, parseSocketSSHPorts(listen)...)
	}
	return ports
}

func parseSocketSSHPorts(text string) []int {
	var ports []int
	for field := range strings.FieldsSeq(text) {
		if port, ok := validPort(field); ok {
			ports = append(ports, port)
			continue
		}
		_, portText, err := net.SplitHostPort(field)
		if err == nil {
			if port, ok := validPort(portText); ok {
				ports = append(ports, port)
			}
		}
	}
	return ports
}

func validPort(raw string) (int, bool) {
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1 || port > 65535 {
		return 0, false
	}
	return port, true
}

func splitSSHDirective(line string) (string, string, bool) {
	i := strings.IndexAny(line, " \t=")
	if i <= 0 {
		return "", "", false
	}
	key := line[:i]
	rest := strings.TrimLeft(line[i:], " \t")
	rest = strings.TrimPrefix(rest, "=")
	rest = strings.TrimLeft(rest, " \t")
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return "", "", false
	}
	return key, fields[0], true
}

func SSHPorts() []int {
	return sshPorts()
}

func NormalizeSSHPorts(ports []int) []int {
	var clean []int
	for _, port := range ports {
		if port >= 1 && port <= 65535 {
			clean = append(clean, port)
		}
	}
	if len(clean) == 0 {
		return []int{22}
	}
	slices.Sort(clean)
	return slices.Compact(clean)
}

func SSHPortLabel(ports []int) string {
	ports = NormalizeSSHPorts(ports)
	if len(ports) == 1 {
		return fmt.Sprintf("port %d", ports[0])
	}
	parts := make([]string, len(ports))
	for i, port := range ports {
		parts[i] = strconv.Itoa(port)
	}
	return "ports " + strings.Join(parts, ", ")
}

func SSHPortPhrase(ports []int, singular, plural string) string {
	ports = NormalizeSSHPorts(ports)
	if len(ports) == 1 {
		return SSHPortLabel(ports) + " " + singular
	}
	return SSHPortLabel(ports) + " " + plural
}

func SSHPortOpenText(ports []int) string {
	return SSHPortPhrase(ports, "is", "are") + " open to the internet."
}

func SSHPortSubject(ports []int) string {
	phrase := SSHPortPhrase(ports, "is", "are")
	return "P" + phrase[1:]
}

func sshPortLabel() string {
	return SSHPortLabel(sshPorts())
}

func sshListening() bool {
	for _, port := range sshPorts() {
		if listening(port) {
			return true
		}
	}
	return false
}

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
		for _, port := range sshPorts() {
			ports = append(ports, strconv.Itoa(port)+"/tcp")
		}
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
	rule := func(text string) { rules.WriteString("\t\t" + text + "\n") }
	rules.WriteString("\tchain input {\n")
	if !config.Firewall {
		rule("type filter hook input priority filter; policy accept;")
		rule("ct state established,related accept")
		rule("iif lo accept")
		for _, port := range sshPorts() {
			rule(fmt.Sprintf("iifname != %q tcp dport %d drop", tailnetInterface, port))
		}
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
	rule("ip6 saddr fe80::/10 udp sport 547 udp dport 546 accept")
	if config.SSHOnTailscale {
		rule(fmt.Sprintf("iifname %q accept", tailnetInterface))
	}
	open := openPorts(config, web)
	for _, port := range open {
		number, protocol, _ := strings.Cut(port, "/")
		rule(fmt.Sprintf("%s dport %s accept", protocol, number))
	}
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
		return fmt.Errorf("install nftables: %s", cmp.Or(lastLine(string(output)), err.Error()))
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
			return fmt.Errorf("firewall: %s", cmp.Or(lastLine(string(output)), err.Error()))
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
			return fmt.Errorf("systemctl %s: %s", strings.Join(args, " "), cmp.Or(lastLine(string(output)), err.Error()))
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
		return fmt.Errorf("firewall: %s", cmp.Or(lastLine(string(output)), err.Error()))
	}
	return nil
}

func tableLoaded(ctx context.Context) bool {
	return exec.CommandContext(ctx, "nft", "list", "chain", "inet", firewallTable, "input").Run() == nil
}

var publishedPort = regexp.MustCompile(`([^\s,]+):(\d+)(?:-(\d+))?->\d+(?:-\d+)?/(tcp|udp)`)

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
	if config, _, _ := loadSecurity(); config.Firewall && tableLoaded(ctx) {
		return found
	}
	out, err := a.output(ctx, "docker", "ps", "--filter", "label=com.docker.compose.project", "--format", `{{.Label "com.docker.compose.project"}} {{.Label "com.docker.compose.service"}} {{.Ports}}`)
	if err != nil {
		return found
	}
	apps := map[string]bool{}
	for _, app := range a.names() {
		apps[app] = true
	}
	for line := range strings.Lines(out) {
		fields := strings.SplitN(strings.TrimSpace(line), " ", 3)
		if len(fields) < 3 || !apps[fields[0]] {
			continue
		}
		for _, port := range outsidePorts(fields[2]) {
			found[fields[0]] = append(found[fields[0]], PublishedPort{Service: fields[1], Port: port})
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
		if port, ok := formatPublishedPort(match[2], match[3], match[4]); ok {
			ports = append(ports, port)
		}
	}
	slices.Sort(ports)
	return slices.Compact(ports)
}

func formatPublishedPort(startText, endText, proto string) (string, bool) {
	start, ok := validPort(startText)
	if !ok {
		return "", false
	}
	if endText == "" {
		return strconv.Itoa(start) + "/" + proto, true
	}
	end, ok := validPort(endText)
	if !ok || end < start {
		return "", false
	}
	if end == start {
		return strconv.Itoa(start) + "/" + proto, true
	}
	return fmt.Sprintf("%d-%d/%s", start, end, proto), true
}

func listening(port int) bool {
	local := fmt.Sprintf(":%04X", port)
	for _, file := range procNetTCPFiles {
		if procTableListening(file, local) {
			return true
		}
	}
	return false
}

func procTableListening(file, local string) bool {
	body, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	for line := range strings.SplitSeq(string(body), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 3 && strings.HasSuffix(fields[1], local) && fields[3] == "0A" {
			return true
		}
	}
	return false
}

func startSSHD(ctx context.Context) error {
	if sshListening() {
		return nil
	}
	for _, unit := range []string{"ssh.service", "sshd.service"} {
		if exec.CommandContext(ctx, "systemctl", "enable", "--now", unit).Run() == nil {
			return nil
		}
	}
	return errors.New("sshd did not start: start it with systemctl start ssh")
}

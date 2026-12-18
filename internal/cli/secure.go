package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var secureThing = Thing{Name: "secure", Does: "Lock a server down", Actions: []Action{
	{Does: "SSH only over Tailscale. A firewall for the rest", Flags: []Flag{
		{"tunnel", "off", "off: the web on ports 80 and 443 again, not through the tunnel"},
		flagServer,
	}, Run: secure},
}}

var unlockThing = Thing{Name: "unlock", Does: "Open port 22 again, on the server", Actions: []Action{
	{Does: "Open port 22 again from your provider's console", Run: unlock},
}}

func offerClose(ctx context.Context, server string, stdin io.Reader, stdout io.Writer) error {
	status, err := serverStatus(ctx, server)
	if err != nil || !status.PublicSSH {
		return nil
	}
	fmt.Fprintln(stdout)
	if err := laptopTailnet(ctx); err != nil {
		fmt.Fprintln(stdout, terminal.Warn("Port 22 of "+server+" is open to the internet. To close it, "+commands(stdout, err.Error())))
		hint(stdout, "Then:", build.Name+" secure --server "+server)
		return nil
	}
	on, ok := onTerminal(ctx)
	if !ok {
		hint(stdout, "Port 22 of "+server+" is open to the internet. Close it, SSH only over Tailscale:", build.Name+" secure --server "+server)
		return nil
	}
	closeSSH := &terminal.Confirm{Question: "Close public SSH, only Tailscale from now on?"}
	if err := on.ask(ctx, closeSSH); err != nil && ctx.Err() != nil {
		return err
	}
	if !closeSSH.Yes {
		hint(stdout, "Port 22 stays open to the internet. Close it later with", build.Name+" secure --server "+server)
		return nil
	}
	return lockDown(ctx, server, daemon.Secure{CloseSSH: true}, stdin, stdout)
}

func secure(ctx context.Context, c *Call) error {
	stdin, stdout := c.Stdin, c.Stdout
	tunnel := c.Flag("tunnel")
	server, _, err := serverFlags(ctx, c, 0)
	if err != nil {
		return err
	}
	if tunnel != "" && tunnel != "off" {
		return fmt.Errorf("--tunnel takes only off: %s", c.usage())
	}
	status, err := serverStatus(ctx, server)
	if err != nil {
		return err
	}
	if tunnel == "off" {
		if status.Tunnel != nil && !*status.Tunnel {
			done(stdout, "%s has no tunnel: the web is on ports 80 and 443 already", server)
			return nil
		}
		return lockDown(ctx, server, daemon.Secure{TunnelOff: true}, stdin, stdout)
	}
	token := ""
	if len(status.Apps) == 0 {
		fmt.Fprintln(stdout, terminal.Muted.Render(server+" has no apps yet, so ports 80 and 443 stay closed. Its first deploy opens them."))
	} else if status.Tunnel != nil && *status.Tunnel {
		fmt.Fprintln(stdout, terminal.Muted.Render(server+" keeps its Cloudflare Tunnel."))
	} else if token, err = askTunnelToken(ctx, stdin, stdout); err != nil {
		return err
	}
	return lockDown(ctx, server, daemon.Secure{CloseSSH: true, Firewall: true, TunnelToken: token}, stdin, stdout)
}

func askTunnelToken(ctx context.Context, stdin io.Reader, stdout io.Writer) (string, error) {
	if _, ok := onTerminal(ctx); ok {
		fmt.Fprintln(stdout, terminal.Muted.Render("A Cloudflare Tunnel brings the web to the server, so ports 80 and 443 can close too."))
		fmt.Fprintln(stdout, terminal.Muted.Render("Make one at https://one.dash.cloudflare.com: Networks, Tunnels, Create a tunnel, Cloudflared."))
	}
	return readSecret(ctx, stdin, "Its token, the long text after --token, or Enter to keep the web on 80 and 443:")
}

func lockDown(ctx context.Context, server string, change daemon.Secure, stdin io.Reader, stdout io.Writer) error {
	public, err := sshHostname(ctx, server)
	if err != nil {
		return err
	}
	tailnet, err := joinTailnet(ctx, server, stdin, stdout)
	if err != nil {
		return err
	}
	viaTailnet := reachesTailnet(public, tailnet)
	reach := public
	if !viaTailnet {
		step(stdout, "trying a new SSH session to %s over Tailscale", server)
		reach, err = tryTailnet(ctx, server, public, tailnet)
		if err != nil {
			return err
		}
	}
	step(stdout, "closing the ports")
	body, err := json.Marshal(change)
	if err != nil {
		return err
	}
	var ignored daemon.Security
	failed := sshJSON(ctx, server, []string{"secure"}, strings.NewReader(string(body)), &ignored)
	step(stdout, "trying one more new SSH session over Tailscale, with the ports closed")
	now, err := confirmTailnet(ctx, server, reach)
	if err != nil {
		fmt.Fprintln(stdout, terminal.Warn("No new SSH session over Tailscale came through. Within 2 minutes "+server+" opens port 22 again by itself."))
		return errors.Join(failed, err)
	}
	now.Tailnet.Name = tailnet.Name
	printSecurity(stdout, server, change, now)
	if !viaTailnet && now.SSHOnTailscale {
		return errors.Join(failed, pointAt(stdout, server, public, reach))
	}
	return failed
}

func reachesTailnet(public string, tailnet daemon.Tailnet) bool {
	if public == tailnet.Name || public == tailnet.IP {
		return true
	}
	addresses, _ := net.LookupHost(public)
	return tailnet.IP != "" && slices.Contains(addresses, tailnet.IP)
}

func printSecurity(stdout io.Writer, server string, change daemon.Secure, now daemon.Security) {
	switch {
	case now.PublicSSH && change.CloseSSH:
		fmt.Fprintln(stdout, terminal.Warn("Port 22 of "+server+" is still open to the internet."))
	case now.PublicSSH:
	default:
		if address := answersSSH(now.PublicAddresses); address != "" {
			fmt.Fprintln(stdout, terminal.Warn(address+" still answers on port 22 from here. Check it with `"+build.Name+"`."))
		} else if now.SSHOnTailscale {
			done(stdout, "Public port 22 is closed. %s answers SSH only over Tailscale", server)
		}
	}
	apps := slices.DeleteFunc(slices.Clone(now.Published), func(port string) bool { return port == "80/tcp" || port == "443/tcp" })
	if now.Firewall {
		ports := slices.DeleteFunc(slices.Clone(now.OpenPorts), func(port string) bool { return port == "41641/udp" })
		open := "none"
		if len(ports) > 0 {
			open = strings.Join(ports, ", ")
		}
		done(stdout, "The firewall is on. Open to the internet: %s", open)
		if len(apps) > 0 {
			note(stdout, "Apps publish "+strings.Join(apps, ", ")+". Only your tailnet reaches them.")
		}
	} else if len(apps) > 0 {
		fmt.Fprintln(stdout, terminal.Warn("Apps publish "+strings.Join(apps, ", ")+" to the internet. Close them with `"+build.Name+" secure --server "+server+"`."))
	}
	if now.Tunnel {
		note(stdout, "In the tunnel's Public Hostnames, send each domain to http://"+build.Name+"-traefik:8080.")
	}
	if !now.SSHOnTailscale {
		return
	}
	if !now.Tailnet.KeyExpiry.IsZero() {
		note(stdout, "Its Tailscale key expires on "+now.Tailnet.KeyExpiry.Local().Format("January 2")+", then SSH stops. "+daemon.KeyExpiryHint(now.Tailnet.Name))
	}
	hint(stdout, "Locked out one day? In your provider's web console:", remoteBinary+" unlock")
}

func joinTailnet(ctx context.Context, server string, stdin io.Reader, stdout io.Writer) (daemon.Tailnet, error) {
	var tailnet daemon.Tailnet
	if err := sshJSON(ctx, server, []string{"tailnet"}, nil, &tailnet); err != nil {
		return tailnet, err
	}
	if tailnet.IP != "" {
		return checkTailnet(server, tailnet)
	}
	if err := laptopTailnet(ctx); err != nil {
		return tailnet, fmt.Errorf("%w. Then `%s secure --server %s`. Nothing changed on %s", err, build.Name, server, server)
	}
	key := ""
	if on, ok := onTerminal(ctx); ok {
		fmt.Fprintln(stdout, terminal.Muted.Render(server+" joins your tailnet, your own private network. Keys: https://login.tailscale.com/admin/settings/keys"))
		var err error
		if key, err = on.secret(ctx, "A Tailscale auth key, or Enter to log in with a link:"); err != nil {
			return tailnet, err
		}
	}
	step(stdout, "putting %s in your tailnet", server)
	if err := sshJSON(ctx, server, []string{"tailnet", "up"}, strings.NewReader(key), &tailnet); err != nil {
		return tailnet, err
	}
	return checkTailnet(server, tailnet)
}

var (
	tailnetIPv4 = netip.MustParsePrefix("100.64.0.0/10")
	tailnetIPv6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

func checkTailnet(server string, tailnet daemon.Tailnet) (daemon.Tailnet, error) {
	ip, err := netip.ParseAddr(tailnet.IP)
	if err != nil || !(tailnetIPv4.Contains(ip) || tailnetIPv6.Contains(ip)) {
		return daemon.Tailnet{}, fmt.Errorf("%s answered a tailnet address that is not one. Public SSH stays open", server)
	}
	if !plainHostname(tailnet.Name) {
		tailnet.Name = ""
	}
	return tailnet, nil
}

func plainHostname(name string) bool {
	if name == "" || name[0] == '-' {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-') {
			return false
		}
	}
	return true
}

const tailnetWait = 60 * time.Second

func tailnetSSH(ctx context.Context, server, reach, line string, options ...string) *exec.Cmd {
	ssh := sshCommand(ctx, server, line, false)
	options = append([]string{"-o", "BatchMode=yes", "-o", "ControlPath=none", "-o", "HostName=" + reach}, options...)
	ssh.Args = slices.Insert(ssh.Args, 1, options...)
	return ssh
}

func untilTailnetWait(ctx context.Context, try func() bool) bool {
	deadline := time.Now().Add(tailnetWait)
	for {
		if try() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(3 * time.Second):
		}
	}
}

func tryTailnet(ctx context.Context, server, public string, tailnet daemon.Tailnet) (string, error) {
	if !untilTailnetWait(ctx, func() bool { return sameServerAt(ctx, server, public, tailnet.IP) }) {
		return "", tailnetBlocked(ctx, server, tailnet)
	}
	return tailnet.IP, nil
}

func sameServerAt(ctx context.Context, server, public, address string) bool {
	return tailnetSSH(ctx, server, address, asRoot("true"), "-o", "HostKeyAlias="+public).Run() == nil &&
		tailnetSSH(ctx, server, address, "true", "-o", "StrictHostKeyChecking=accept-new").Run() == nil
}

func tailnetAddress(ctx context.Context, server string) string {
	public, err := sshHostname(ctx, server)
	if err != nil || net.ParseIP(public) != nil {
		return ""
	}
	found, _ := net.LookupHost(public)
	for _, ranges := range []netip.Prefix{tailnetIPv4, tailnetIPv6} {
		for _, address := range found {
			if ip, err := netip.ParseAddr(address); err == nil && ranges.Contains(ip) && sameServerAt(ctx, server, public, ip.String()) {
				return ip.String()
			}
		}
	}
	return ""
}

func confirmTailnet(ctx context.Context, server, reach string) (daemon.Security, error) {
	var now daemon.Security
	var err error
	untilTailnetWait(ctx, func() bool {
		var out []byte
		out, err = tailnetSSH(ctx, server, reach, asRoot(hereLine("secure", "confirm"))).Output()
		if err == nil {
			err = readAnswer(server, out, &now)
		}
		return err == nil
	})
	return now, err
}

type thisComputer struct {
	BackendState string
	Self         struct {
		Tags   []string
		UserID int64
	}
	User map[string]struct{ LoginName string }
}

func laptopTailnet(ctx context.Context) error {
	var self thisComputer
	out, err := exec.CommandContext(ctx, "tailscale", "status", "--self", "--peers=false", "--json").Output()
	if err != nil || json.Unmarshal(out, &self) != nil || self.BackendState != "Running" {
		return errors.New("this computer needs Tailscale first, logged in, with its `tailscale` command. Get it at https://tailscale.com/download. On a Mac, the Tailscale app adds the command: Settings, CLI integration, Install Now")
	}
	return nil
}

func tailnetBlocked(ctx context.Context, server string, tailnet daemon.Tailnet) error {
	var self thisComputer
	out, err := exec.CommandContext(ctx, "tailscale", "status", "--self", "--peers=false", "--json").Output()
	if err != nil || json.Unmarshal(out, &self) != nil || self.BackendState != "Running" {
		return fmt.Errorf("this computer does not reach %s over Tailscale. Turn Tailscale on here, in the same tailnet, then `%s secure --server %s`. Public SSH stays open", server, build.Name, server)
	}
	return errors.New(tailnetRulesFix(server, tailnet, self))
}

func tailnetRulesFix(server string, tailnet daemon.Tailnet, self thisComputer) string {
	source := "autogroup:member"
	if len(self.Self.Tags) > 0 {
		source = strings.Join(self.Self.Tags, `", "`)
	} else if user, ok := self.User[strconv.FormatInt(self.Self.UserID, 10)]; ok && user.LoginName != "" {
		source = user.LoginName
	}
	machine, _, _ := strings.Cut(tailnet.Name, ".")
	if machine == "" {
		machine = server
	}
	return fmt.Sprintf(`this computer is in your tailnet, but the tailnet's rules do not let it reach %s on port 22. Public SSH stays open.
  Fix it in the Tailscale admin console, Access controls. Add a tag for servers and let this computer reach it:
    "tagOwners": {"tag:server": ["autogroup:admin"]},
    "grants": [{"src": ["%s"], "dst": ["tag:server"], "ip": ["tcp:22"]}]
  Then give the server the tag: Machines, %s, the ⋯ menu, Edit ACL tags, tag:server.
  Then run %s secure --server %s again`, server, source, machine, build.Name, server)
}

func pointAt(stdout io.Writer, server, public, reach string) error {
	target, _ := sshTarget(server)
	if err := setAddress(server, reach); err != nil {
		return err
	}
	host := target
	if _, after, found := strings.Cut(target, "@"); found {
		host = after
	}
	note(stdout, build.Name+" reaches "+server+" at "+reach+" from now on.")
	if host == public {
		fmt.Fprintln(stdout, terminal.Hint("For ssh of your own:", command(stdout, strings.TrimSuffix(target, host)+reach)))
		return nil
	}
	note(stdout, "For ssh of your own, point "+host+" at the tailnet. In ~/.ssh/config, set:")
	fmt.Fprintln(stdout, "    Host "+host)
	fmt.Fprintln(stdout, "      HostName "+reach)
	return nil
}

func sshHostname(ctx context.Context, server string) (string, error) {
	target, address := sshTarget(server)
	if address != "" {
		return address, nil
	}
	out, err := exec.CommandContext(ctx, "ssh", "-G", "--", target).Output()
	if err != nil {
		return "", fmt.Errorf("ssh -G %s: %w", target, err)
	}
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	for scanner.Scan() {
		if name, ok := strings.CutPrefix(scanner.Text(), "hostname "); ok {
			return name, nil
		}
	}
	return "", fmt.Errorf("ssh -G %s names no host", target)
}

func answersSSH(addresses []string) string {
	for _, address := range addresses {
		if portAnswers(address, "22") {
			return address
		}
	}
	return ""
}

func portAnswers(host, port string) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 5*time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func unlock(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	if len(c.Args) > 0 {
		return c.wrong()
	}
	if !daemon.ServerHere(ctx) {
		return fmt.Errorf("%s unlock runs on the server, not here: type `sudo %s unlock` in your provider's web console of the server", build.Name, remoteBinary)
	}
	if err := daemon.UnlockHere(ctx, daemon.StateDir()); err != nil {
		return err
	}
	done(stdout, "Port 22 is open to the internet again. SSH works as on day one")
	hint(stdout, "Close it again from your laptop with", build.Name+" secure --server <server>")
	return nil
}

func hereTailnet(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	switch {
	case len(args) == 0:
		return printJSON(stdout, daemon.TailnetHere(ctx))
	case len(args) == 1 && args[0] == "up":
		key, err := readLine(stdin)
		if err != nil {
			return err
		}
		tailnet, err := daemon.JoinTailnetHere(ctx, key, os.Stderr)
		return respond(stdout, tailnet, err)
	}
	return usageError("usage: here tailnet [up]")
}

func hereSecure(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	switch {
	case len(args) == 1 && args[0] == "confirm":
		now, err := daemon.ConfirmHere(ctx, daemon.StateDir())
		return respond(stdout, now, err)
	case len(args) > 0:
		return usageError("usage: here secure [confirm]")
	}
	var change daemon.Secure
	if err := json.NewDecoder(stdin).Decode(&change); err != nil {
		return fmt.Errorf("read what to close: %w", err)
	}
	now, err := daemon.SecureHere(ctx, daemon.StateDir(), change, os.Stderr)
	return respond(stdout, now, err)
}

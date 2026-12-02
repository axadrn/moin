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
	"github.com/axadrn/moin/internal/style"
)

// Closing a server. A fresh server answers SSH on public port 22, so the
// first deploy goes that way. Right after it moin offers to close it:
// the server joins your tailnet, moin tries a new SSH session over
// Tailscale, and only when that works does port 22 close to the rest of
// the internet. `moin secure` closes the rest too.
//
// Before the server closes anything, it sets a guard: in two minutes it
// opens port 22 again by itself. moin then opens one more new SSH session
// over Tailscale, and only that session stops the guard. So a change that
// would lock you out undoes itself. `moin unlock`, typed in your
// provider's web console, opens port 22 again too.

// offerClose is the question after the first deploy to a server.
func offerClose(ctx context.Context, server string, stdin io.Reader, stdout io.Writer) error {
	status, err := serverStatus(ctx, server)
	if err != nil || !status.PublicSSH {
		return nil
	}
	fmt.Fprintln(stdout)
	if err := laptopTailnet(ctx); err != nil {
		fmt.Fprintln(stdout, style.Warning.Render("!")+" Port 22 of "+server+" is open to the internet. To close it, "+commands(stdout, err.Error()))
		hint(stdout, "Then:", build.Name+" secure --server "+server)
		return nil
	}
	if !isTerminal(stdin) {
		hint(stdout, "Port 22 of "+server+" is open to the internet. Close it, SSH only over Tailscale:", build.Name+" secure --server "+server)
		return nil
	}
	yes, err := askYes(stdin, stdout, "Close public SSH, only Tailscale from now on?")
	if err != nil {
		return err
	}
	if !yes {
		hint(stdout, "Port 22 stays open to the internet. Close it later with", build.Name+" secure --server "+server)
		return nil
	}
	return lockDown(ctx, server, daemon.Secure{CloseSSH: true}, stdin, stdout)
}

// secure is `moin secure --server <server>`: public SSH closes, the web goes
// through a Cloudflare Tunnel when you paste its token (a server that
// runs one keeps it, without asking), and a firewall
// closes every other port. With --tunnel off the web leaves the tunnel
// and comes on ports 80 and 443 again.
func secure(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("secure", "secure --server <server> [--tunnel off]").withServer()
	tunnel := flags.String("tunnel", "", flags.does("tunnel"))
	if err := flags.parse(args); err != nil {
		return err
	}
	server, _, err := serverFlags(flags, 0)
	if err != nil {
		return err
	}
	if *tunnel != "" && *tunnel != "off" {
		return fmt.Errorf("--tunnel takes only off: %s", flags.usage)
	}
	status, err := serverStatus(ctx, server)
	if err != nil {
		return err
	}
	if *tunnel == "off" {
		// A server that does not say whether it has a tunnel is older:
		// it decides itself.
		if status.Tunnel != nil && !*status.Tunnel {
			done(stdout, "%s has no tunnel: the web is on ports 80 and 443 already", server)
			return nil
		}
		return lockDown(ctx, server, daemon.Secure{TunnelOff: true}, stdin, stdout)
	}
	// A server without apps serves no web, so there is no tunnel to ask
	// for: 80 and 443 stay closed until its first deploy.
	token := ""
	if len(status.Apps) == 0 {
		fmt.Fprintln(stdout, style.Muted.Render(server+" has no apps yet, so ports 80 and 443 stay closed. Its first deploy opens them."))
	} else if status.Tunnel != nil && *status.Tunnel {
		// An empty token leaves the running tunnel as it is.
		fmt.Fprintln(stdout, style.Muted.Render(server+" keeps its Cloudflare Tunnel."))
	} else if token, err = askTunnelToken(stdin, stdout); err != nil {
		return err
	}
	return lockDown(ctx, server, daemon.Secure{CloseSSH: true, Firewall: true, TunnelToken: token}, stdin, stdout)
}

// askTunnelToken asks for the token of a Cloudflare Tunnel on a terminal,
// and reads it from stdin without one. Empty keeps the web on ports 80
// and 443.
func askTunnelToken(stdin io.Reader, stdout io.Writer) (string, error) {
	if !isTerminal(stdin) {
		return readLine(stdin)
	}
	fmt.Fprintln(stdout, style.Muted.Render("A Cloudflare Tunnel brings the web to the server, so ports 80 and 443 can close too."))
	fmt.Fprintln(stdout, style.Muted.Render("Make one at https://one.dash.cloudflare.com: Networks, Tunnels, Create a tunnel, Cloudflared."))
	fmt.Fprint(stdout, style.Warning.Render("?")+" Its token, the long text after --token, or Enter to keep the web on 80 and 443: ")
	token, err := readSecret(stdin)
	fmt.Fprintln(stdout)
	return token, err
}

// lockDown makes change on the server. It first makes sure a new SSH
// session over Tailscale works. After the change, one more new session
// over Tailscale stops the guard, so a change that locks you out undoes
// itself within two minutes.
func lockDown(ctx context.Context, server string, change daemon.Secure, stdin io.Reader, stdout io.Writer) error {
	public, err := sshHostname(ctx, server)
	if err != nil {
		return err
	}
	tailnet, err := joinTailnet(ctx, server, stdin, stdout)
	if err != nil {
		return err
	}
	// Already reached through the tailnet: nothing to point elsewhere.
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
	// The server may fail after it closed something: what closed still
	// has to prove it lets you in.
	var ignored daemon.Security
	failed := sshJSON(ctx, server, []string{"secure"}, strings.NewReader(string(body)), &ignored)
	step(stdout, "trying one more new SSH session over Tailscale, with the ports closed")
	now, err := confirmTailnet(ctx, server, reach)
	if err != nil {
		fmt.Fprintln(stdout, style.Warning.Render("!")+" No new SSH session over Tailscale came through. Within 2 minutes "+server+" opens port 22 again by itself.")
		return errors.Join(failed, err)
	}
	// The name checked above, not the one of a second answer.
	now.Tailnet.Name = tailnet.Name
	printSecurity(stdout, server, change, now)
	if !viaTailnet && now.SSHOnTailscale {
		return errors.Join(failed, pointAt(stdout, server, public, reach))
	}
	return failed
}

// reachesTailnet says whether ssh dials the server through the tailnet
// already: public is its tailnet name or address, or a name that
// resolves to it, like the short name MagicDNS answers.
func reachesTailnet(public string, tailnet daemon.Tailnet) bool {
	if public == tailnet.Name || public == tailnet.IP {
		return true
	}
	addresses, _ := net.LookupHost(public)
	return tailnet.IP != "" && slices.Contains(addresses, tailnet.IP)
}

// printSecurity says what is closed on the server now. Whether port 22
// still answers it tries on the server's public addresses, never through
// the tailnet, where SSH always answers.
func printSecurity(stdout io.Writer, server string, change daemon.Secure, now daemon.Security) {
	switch {
	case now.PublicSSH && change.CloseSSH:
		fmt.Fprintln(stdout, style.Warning.Render("!")+" Port 22 of "+server+" is still open to the internet.")
	case now.PublicSSH:
	default:
		if address := answersSSH(now.PublicAddresses); address != "" {
			fmt.Fprintln(stdout, style.Warning.Render("!")+" "+address+" still answers on port 22 from here. Check it with `"+build.Name+"`.")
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
			fmt.Fprintln(stdout, "  "+style.Muted.Render("Apps publish "+strings.Join(apps, ", ")+". Only your tailnet reaches them."))
		}
	} else if len(apps) > 0 {
		fmt.Fprintln(stdout, style.Warning.Render("!")+" Apps publish "+strings.Join(apps, ", ")+" to the internet. Close them with `"+build.Name+" secure --server "+server+"`.")
	}
	if now.Tunnel {
		fmt.Fprintln(stdout, "  "+style.Muted.Render("In the tunnel's Public Hostnames, send each domain to http://"+build.Name+"-traefik:8080."))
	}
	if !now.SSHOnTailscale {
		return
	}
	if !now.Tailnet.KeyExpiry.IsZero() {
		fmt.Fprintln(stdout, "  "+style.Muted.Render("Its Tailscale key expires on "+now.Tailnet.KeyExpiry.Local().Format("January 2")+", then SSH stops. "+daemon.KeyExpiryHint(now.Tailnet.Name)))
	}
	hint(stdout, "Locked out one day? In your provider's web console:", remoteBinary+" unlock")
}

// joinTailnet puts the server in your tailnet when it is in none: with
// an auth key you paste, or with a link to log in that Tailscale shows.
func joinTailnet(ctx context.Context, server string, stdin io.Reader, stdout io.Writer) (daemon.Tailnet, error) {
	var tailnet daemon.Tailnet
	if err := sshJSON(ctx, server, []string{"tailnet"}, nil, &tailnet); err != nil {
		return tailnet, err
	}
	if tailnet.IP != "" {
		return checkTailnet(server, tailnet)
	}
	// Once the server is in a tailnet and port 22 closes, only a computer
	// in that tailnet reaches it.
	if err := laptopTailnet(ctx); err != nil {
		return tailnet, fmt.Errorf("%w. Then `%s secure --server %s`. Nothing changed on %s", err, build.Name, server, server)
	}
	key := ""
	if isTerminal(stdin) {
		fmt.Fprintln(stdout, style.Muted.Render(server+" joins your tailnet, your own private network. Keys: https://login.tailscale.com/admin/settings/keys"))
		fmt.Fprint(stdout, style.Warning.Render("?")+" A Tailscale auth key, or Enter to log in with a link: ")
		var err error
		if key, err = readSecret(stdin); err != nil {
			return tailnet, err
		}
		fmt.Fprintln(stdout)
	}
	step(stdout, "putting %s in your tailnet", server)
	if err := sshJSON(ctx, server, []string{"tailnet", "up"}, strings.NewReader(key), &tailnet); err != nil {
		return tailnet, err
	}
	return checkTailnet(server, tailnet)
}

// Tailscale gives its machines addresses from these ranges.
var (
	tailnetIPv4 = netip.MustParsePrefix("100.64.0.0/10")
	tailnetIPv6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

// checkTailnet checks what the server answered before ssh dials it and
// the terminal shows it: the address must be one of Tailscale's, the name
// only letters, digits, dots and dashes. A name that is not one is
// dropped, so ssh dials the address.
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

// plainHostname reports whether name is only letters, digits, dots and
// dashes, and does not start with a dash.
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

// tailnetWait is how long moin tries to reach a server over Tailscale.
// A server that just joined takes a few seconds to show up.
const tailnetWait = 60 * time.Second

// tailnetSSH is ssh to server at reach, its tailnet address, in a
// new session of its own: never through a connection ssh keeps open to
// the public address, and with nothing to ask.
func tailnetSSH(ctx context.Context, server, reach, line string, options ...string) *exec.Cmd {
	ssh := sshCommand(ctx, server, line, false)
	options = append([]string{"-o", "BatchMode=yes", "-o", "ControlPath=none", "-o", "HostName=" + reach}, options...)
	ssh.Args = slices.Insert(ssh.Args, 1, options...)
	return ssh
}

// untilTailnetWait runs try every few seconds until it works or
// tailnetWait is over.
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

// tryTailnet opens a new SSH session to the server at its tailnet
// address, for up to tailnetWait: a server that just joined takes a few
// seconds to show up. It returns the address.
func tryTailnet(ctx context.Context, server, public string, tailnet daemon.Tailnet) (string, error) {
	if !untilTailnetWait(ctx, func() bool { return sameServerAt(ctx, server, public, tailnet.IP) }) {
		return "", tailnetBlocked(ctx, server, tailnet)
	}
	return tailnet.IP, nil
}

// sameServerAt opens one new SSH session to the server at address, its
// tailnet address. That address stays when the server gets a new name,
// its tailnet name does not. The server must show the host key it shows
// at public, so it is the same machine. Then ssh keeps that key under the
// address too, as it does for any new host.
func sameServerAt(ctx context.Context, server, public, address string) bool {
	return tailnetSSH(ctx, server, address, asRoot("true"), "-o", "HostKeyAlias="+public).Run() == nil &&
		tailnetSSH(ctx, server, address, "true", "-o", "StrictHostKeyChecking=accept-new").Run() == nil
}

// tailnetAddress is the tailnet address of server, when ssh dials it by a
// name in the tailnet, like its tailnet name: a new name of the server
// changes that name, the address stays. An IPv4 address comes first, like
// 100.64.0.7. It is "" when ssh dials no such name, and err says so when
// none of its addresses answers.
func tailnetAddress(ctx context.Context, server string) (string, error) {
	public, err := sshHostname(ctx, server)
	if err != nil || net.ParseIP(public) != nil {
		return "", nil
	}
	found, _ := net.LookupHost(public)
	var addresses []string
	for _, ranges := range []netip.Prefix{tailnetIPv4, tailnetIPv6} {
		for _, address := range found {
			if ip, err := netip.ParseAddr(address); err == nil && ranges.Contains(ip) {
				addresses = append(addresses, ip.String())
			}
		}
	}
	for _, address := range addresses {
		if sameServerAt(ctx, server, public, address) {
			return address, nil
		}
	}
	if len(addresses) > 0 {
		return "", fmt.Errorf("%s does not answer at its tailnet address %s", server, addresses[0])
	}
	return "", nil
}

// confirmTailnet stops the guard on the server over a new session through
// the tailnet, and says what is closed now.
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

// thisComputer is this computer in Tailscale: whether it runs, its tags
// and the login it runs as.
type thisComputer struct {
	BackendState string
	Self         struct {
		Tags   []string
		UserID int64
	}
	User map[string]struct{ LoginName string }
}

// laptopTailnet checks that this computer is in a tailnet, before the
// server joins one: without it nothing could reach the server once port
// 22 closes.
func laptopTailnet(ctx context.Context) error {
	var self thisComputer
	out, err := exec.CommandContext(ctx, "tailscale", "status", "--self", "--peers=false", "--json").Output()
	if err != nil || json.Unmarshal(out, &self) != nil || self.BackendState != "Running" {
		return errors.New("this computer needs Tailscale first, logged in, with its `tailscale` command. Get it at https://tailscale.com/download")
	}
	return nil
}

// tailnetBlocked says why this computer does not reach the server over
// Tailscale, and how to fix it. When both are in the tailnet, the
// tailnet's rules keep them apart.
func tailnetBlocked(ctx context.Context, server string, tailnet daemon.Tailnet) error {
	var self thisComputer
	out, err := exec.CommandContext(ctx, "tailscale", "status", "--self", "--peers=false", "--json").Output()
	if err != nil || json.Unmarshal(out, &self) != nil || self.BackendState != "Running" {
		return fmt.Errorf("this computer does not reach %s over Tailscale. Turn Tailscale on here, in the same tailnet, then `%s secure --server %s`. Public SSH stays open", server, build.Name, server)
	}
	return errors.New(tailnetRulesFix(server, tailnet, self))
}

// tailnetRulesFix is what to add to the tailnet's rules, so this computer
// reaches the server on port 22: a tag for servers, and a grant from
// this computer to it.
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

// pointAt has moin reach the server, which ssh dials at public, at reach
// in the tailnet from now on:
// the servers file keeps that address beside its name, which stays the
// same everywhere. ssh of your own is yours to point: moin does not edit
// your ssh config, where the alias may live in an Include, a Match block
// or your dotfiles, and a wrong edit locks you out of more than moin.
func pointAt(stdout io.Writer, server, public, reach string) error {
	target, _ := sshTarget(server)
	if err := setAddress(server, reach); err != nil {
		return err
	}
	host := target
	if _, after, found := strings.Cut(target, "@"); found {
		host = after
	}
	fmt.Fprintln(stdout, "  "+style.Muted.Render(build.Name+" reaches "+server+" at "+reach+" from now on."))
	// A target that is the address itself is no alias of your ssh config.
	if host == public {
		fmt.Fprintln(stdout, "  "+style.Muted.Render("For ssh of your own: ")+command(stdout, strings.TrimSuffix(target, host)+reach))
		return nil
	}
	fmt.Fprintln(stdout, "  "+style.Muted.Render("For ssh of your own, point "+host+" at the tailnet. In ~/.ssh/config, set:"))
	fmt.Fprintln(stdout, "    Host "+host)
	fmt.Fprintln(stdout, "      HostName "+reach)
	return nil
}

// sshHostname is the address ssh dials for server, from `ssh -G` of its
// target, or the one the servers file has for it.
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

// answersSSH is the first of addresses that takes a connection on port
// 22, "" when none does or none is known.
func answersSSH(addresses []string) string {
	for _, address := range addresses {
		if portAnswers(address, "22") {
			return address
		}
	}
	return ""
}

// portAnswers says whether host takes a TCP connection on port.
func portAnswers(host, port string) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 5*time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// askYes asks a question that Enter answers with yes.
func askYes(stdin io.Reader, stdout io.Writer, question string) (bool, error) {
	fmt.Fprint(stdout, style.Warning.Render("?")+" "+question+" "+style.Muted.Render("[Y/n]")+" ")
	answer, err := readLine(stdin)
	if err != nil {
		return false, err
	}
	switch strings.ToLower(answer) {
	case "", "y", "yes":
		return true, nil
	}
	return false, nil
}

// unlock is `moin unlock`, typed on the server in your provider's web
// console: public port 22 opens again.
func unlock(ctx context.Context, args []string, stdout io.Writer) error {
	if err := noArguments("unlock", args); err != nil {
		return err
	}
	if _, err := os.Stat(daemon.StateDir()); err != nil {
		return fmt.Errorf("%s unlock runs on the server, not here: type `sudo %s unlock` in your provider's web console of the server", build.Name, remoteBinary)
	}
	if err := daemon.UnlockHere(ctx, daemon.StateDir()); err != nil {
		return err
	}
	done(stdout, "Port 22 is open to the internet again. SSH works as on day one")
	hint(stdout, "Close it again from your laptop with", build.Name+" secure --server <server>")
	return nil
}

// hereTailnet is `here tailnet`, where the server is in a tailnet, and
// `here tailnet up` with an auth key, or none, on stdin.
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

// hereSecure is `here secure`, with what to close as JSON on stdin, and
// `here secure confirm`, which stops the guard.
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

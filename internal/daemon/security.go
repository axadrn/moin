package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
)

// How a server is closed to the internet. Two switches in the security
// block of config.yml, turned on only from your laptop:
//
//	ssh_on_tailscale  Public port 22 is closed. SSH works only through the
//	                  tailnet. The question after the first deploy turns it on.
//	firewall          Every other port is closed too, but 80 and 443 for the
//	                  web, or none of them behind a Cloudflare Tunnel.
//	                  `moin secure` turns it on.
//
// Before a change closes anything, the server sets a guard: in two
// minutes it runs `moin unlock` by itself. The CLI stops the guard over a
// new SSH session through the tailnet. So a change that locks you out
// opens port 22 again, and one that works stays.
//
// Otherwise only `moin unlock`, typed on the server, opens port 22 again.
// Each round the daemon compares the rules the kernel has with the ones
// the config asks for, and loads them again when they differ. A boot unit
// loads them before the network comes up.
const (
	// guardUnit runs `moin unlock` when the CLI does not stop it in time.
	guardUnit  = build.Name + "-unlock-guard"
	guardAfter = 2 * time.Minute
)

// SecurityConfig is the security block of config.yml: what is closed on
// this server. The json names are those of server.json, where an older
// moin kept it (moveServerJSON).
type SecurityConfig struct {
	// SSHOnTailscale: public port 22 is closed.
	SSHOnTailscale bool `yaml:"ssh_on_tailscale,omitempty" json:"ssh_on_tailscale,omitempty"`
	// Firewall: every port is closed but the ones the server needs.
	Firewall bool `yaml:"firewall,omitempty" json:"firewall,omitempty"`
	// TunnelToken runs cloudflared. The web comes through it while
	// there is one.
	TunnelToken string `yaml:"tunnel_token,omitempty" json:"tunnel_token,omitempty"`
}

// loadSecurity reads the security block of the config. set is false when
// the server never closed anything. An error says the config cannot be
// read, or an older moin's server.json is not moved yet: then nobody
// knows what is closed, and nothing may act on it.
func loadSecurity(dir string) (config SecurityConfig, set bool, err error) {
	if exists(serverJSON(dir)) {
		return SecurityConfig{}, false, fmt.Errorf("%s is not moved into %s yet: the daemon moves it when it starts", serverJSON(dir), ConfigFile())
	}
	whole, err := readConfig()
	if err != nil || whole.Security == nil {
		return SecurityConfig{}, false, err
	}
	return *whole.Security, true, nil
}

// What follows moves server.json, where moin kept what is closed until
// this release, into the security block of config.yml. It can go after
// the next release.

// moveServerJSON moves server.json into the config, then deletes it. The
// daemon runs it when it starts and before each round, and so does `moin
// secure`. Running it twice changes nothing.
func moveServerJSON(dir string) error {
	if !exists(serverJSON(dir)) {
		return nil
	}
	return changeSecurity(dir, func(*Config) {})
}

// changeSecurity runs change on the config under its lock, with what is
// still in server.json moved in first, and deletes server.json after.
// One write, so no other command ever sees half of it.
func changeSecurity(dir string, change func(*Config)) error {
	err := changeConfig(func(config *Config) error {
		// A block that is there already was moved before, and may have
		// changed since: it wins over a leftover server.json.
		if config.Security == nil {
			old, err := readServerJSON(dir)
			if err != nil {
				return err
			}
			config.Security = old
		}
		change(config)
		return nil
	})
	if err != nil {
		return err
	}
	if err := os.Remove(serverJSON(dir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// readServerJSON is what server.json says is closed, nil without one.
func readServerJSON(dir string) (*SecurityConfig, error) {
	body, err := os.ReadFile(serverJSON(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var old SecurityConfig
	if err := json.Unmarshal(body, &old); err != nil {
		return nil, fmt.Errorf("%s is broken, so nothing closes or opens until it is gone: %w. Fix the JSON in it: deleting it forgets the tunnel", serverJSON(dir), err)
	}
	return &old, nil
}

// serverJSON is where an older moin kept what is closed.
func serverJSON(dir string) string {
	return filepath.Join(dir, "server.json")
}

// ServerHere says whether this machine is a server moin may have closed:
// it has a server config, moin's firewall, or the server.json of an older
// moin. A machine that is only a watcher has none of them.
func ServerHere(ctx context.Context, dir string) bool {
	return exists(ConfigFile()) || exists(firewallFile) || tableLoaded(ctx) || exists(serverJSON(dir))
}

// security is what is closed on this server, and the apps it closes
// around.
type security struct {
	apps   *apps
	config SecurityConfig
}

// proxyMode is "tunnel" while a tunnel token is set, else "direct".
func (s *security) proxyMode() string {
	if s.config.TunnelToken != "" {
		return "tunnel"
	}
	return "direct"
}

// Security is what is closed on this server, for the CLI.
type Security struct {
	// PublicSSH: port 22 is open to the internet.
	PublicSSH bool `json:"public_ssh"`
	// SSHOnTailscale: moin closed port 22, SSH goes only through the
	// tailnet. Without sshd on port 22 it is not open, but not closed by
	// moin either.
	SSHOnTailscale bool `json:"ssh_on_tailscale"`
	Firewall       bool `json:"firewall"`
	Tunnel         bool `json:"tunnel"`
	// OpenPorts are the ports the firewall lets in from everywhere.
	// Without the firewall every port is open.
	OpenPorts []string `json:"open_ports"`
	// Published are the ports apps publish on the server. Behind the
	// firewall the internet does not reach them, but 80 and 443.
	Published []string `json:"published"`
	// Tailnet is where the server is in the tailnet.
	Tailnet Tailnet `json:"tailnet"`
	// PublicAddresses are the server's own addresses on the internet,
	// none behind NAT. The CLI knocks there to see that port 22 closed.
	PublicAddresses []string `json:"public_addresses"`
}

// now says what is closed now: what the config asks for and whether the
// rules are really loaded.
func (s *security) now(ctx context.Context) Security {
	now := Security{
		PublicSSH:       publicSSH(ctx, s.config),
		SSHOnTailscale:  s.config.SSHOnTailscale && tableLoaded(ctx),
		Firewall:        s.config.Firewall && tableLoaded(ctx),
		Tunnel:          s.config.TunnelToken != "",
		OpenPorts:       []string{},
		Published:       publishedPorts(ctx),
		Tailnet:         TailnetHere(ctx),
		PublicAddresses: publicAddresses(),
	}
	if now.Firewall {
		now.OpenPorts = openPorts(s.config, s.web())
	}
	return now
}

// web reports whether ports 80 and 443 are open to everyone: the server
// has an app, and no Cloudflare Tunnel brings the web. A server without
// apps runs no proxy and keeps them closed, until its first deploy.
func (s *security) web() bool {
	return s.config.TunnelToken == "" && s.apps.hasApps()
}

// PublicSSHHere says whether port 22 of this server is open to the
// internet, for the red line in `moin`.
func PublicSSHHere(ctx context.Context, dir string) bool {
	config, _, _ := loadSecurity(dir)
	return publicSSH(ctx, config)
}

// publicSSH says whether port 22 is open to the internet: sshd listens,
// and config does not close it, or its rules are not loaded.
func publicSSH(ctx context.Context, config SecurityConfig) bool {
	return listening(22) && !(config.SSHOnTailscale && tableLoaded(ctx))
}

// Secure is what the CLI changes. CloseSSH shuts public port 22,
// Firewall every other port, a TunnelToken brings the web through a
// Cloudflare Tunnel, and TunnelOff takes the tunnel away again: the web
// is back on ports 80 and 443.
type Secure struct {
	CloseSSH    bool   `json:"close_ssh,omitempty"`
	Firewall    bool   `json:"firewall,omitempty"`
	TunnelToken string `json:"tunnel_token,omitempty"`
	TunnelOff   bool   `json:"tunnel_off,omitempty"`
}

// SecureHere makes change. SSH closes only when the server is in a
// tailnet. Whether SSH over Tailscale lets you in, through sshd or
// Tailscale SSH, the CLI tries with a new session, before and after. A
// tunnel only takes the web when cloudflared reaches Cloudflare. Before
// anything closes, the guard is set: the CLI stops it with ConfirmHere.
func SecureHere(ctx context.Context, dir string, change Secure, out io.Writer) (Security, error) {
	if change.CloseSSH && TailnetHere(ctx).IP == "" {
		return Security{}, errors.New("this server is in no tailnet, so public SSH stays open")
	}
	if change.TunnelToken != "" && !validTunnelToken(change.TunnelToken) {
		return Security{}, errors.New("that is not a Cloudflare Tunnel token. Copy it from the tunnel's install command: the long text after --token")
	}
	if err := installNft(ctx, out); err != nil {
		return Security{}, err
	}
	if err := moveServerJSON(dir); err != nil {
		return Security{}, err
	}
	config, _, err := loadSecurity(dir)
	if err != nil {
		return Security{}, err
	}
	s := &security{apps: newApps(dir), config: config}
	if change.TunnelToken != "" {
		fmt.Fprintln(out, "starting the Cloudflare Tunnel")
		if err := s.ensureTunnel(ctx, change.TunnelToken); err != nil {
			return s.now(ctx), err
		}
		if err := waitTunnel(ctx); err != nil {
			// The web stays where it was.
			_ = s.ensureTunnel(ctx, s.config.TunnelToken)
			return s.now(ctx), err
		}
	}
	if err := armGuard(ctx); err != nil {
		return s.now(ctx), fmt.Errorf("set the guard that opens port 22 again: %w. Nothing closed", err)
	}
	// The change goes on the config as it is now: another command may
	// have changed it since it was read above.
	before := s.config
	err = changeConfig(func(whole *Config) error {
		if whole.Security == nil {
			whole.Security = &SecurityConfig{}
		}
		closed := whole.Security
		if change.TunnelToken != "" {
			closed.TunnelToken = change.TunnelToken
		}
		if change.TunnelOff {
			closed.TunnelToken = ""
		}
		closed.SSHOnTailscale = closed.SSHOnTailscale || change.CloseSSH
		closed.Firewall = closed.Firewall || change.Firewall
		s.config = *closed
		return nil
	})
	if err != nil {
		// The guard stays: the file may be saved already, though the
		// save failed after it, and the daemon would close what it says.
		s.config = before
		return s.now(ctx), err
	}
	s.apps.proxyMode = s.proxyMode
	err = s.apply(ctx)
	return s.now(ctx), err
}

// armGuard sets the guard: in guardAfter, `moin unlock` runs by itself.
func armGuard(ctx context.Context) error {
	_ = exec.CommandContext(ctx, "systemctl", "stop", guardUnit+".timer").Run()
	_ = exec.CommandContext(ctx, "systemctl", "reset-failed", guardUnit+".service").Run()
	output, err := exec.CommandContext(ctx, "systemd-run", "--quiet", "--unit="+guardUnit,
		"--on-active="+fmt.Sprint(int(guardAfter.Seconds())), "--timer-property=AccuracySec=1s",
		installedPath, "unlock").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s", lastLine(string(output)))
	}
	return nil
}

// ConfirmHere stops the guard and says what is closed now. The CLI runs
// it over a new SSH session through the tailnet: what closed lets you in,
// so it may stay. It proves only what the kernel has loaded now, and the
// daemon puts back what the config says. So the guard stops only when the
// two are the same: not when the config can't be read, or says more than
// is loaded, as after a save that failed. When the guard ran out already,
// port 22 is open again, and the answer says so.
func ConfirmHere(ctx context.Context, dir string) (Security, error) {
	config, _, err := loadSecurity(dir)
	if err != nil {
		return Security{}, fmt.Errorf("%w. The guard stays: within 2 minutes port 22 opens again", err)
	}
	s := &security{apps: newApps(dir), config: config}
	if rules := firewallRules(s.config, s.web()); rules != "" && !firewallLoaded(ctx, rules) {
		return Security{}, fmt.Errorf("the firewall is not what %s says. The guard stays: within 2 minutes port 22 opens again", ConfigFile())
	}
	if exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", guardUnit+".timer").Run() == nil {
		if output, err := exec.CommandContext(ctx, "systemctl", "stop", guardUnit+".timer").CombinedOutput(); err != nil {
			return Security{}, fmt.Errorf("stop the guard: %s", lastLine(string(output)))
		}
	}
	return s.now(ctx), nil
}

// UnlockHere opens public port 22 again, and starts sshd if it is off.
// It is the way back in, typed in your provider's web console.
func UnlockHere(ctx context.Context, dir string) error {
	if os.Geteuid() != 0 {
		return errors.New("run it as root: sudo " + installedPath + " unlock")
	}
	return unlockSSH(ctx, dir)
}

// unlockSSH is UnlockHere. Port 22 opens first, from the config read
// without its lock: also when it cannot be read, then moin does not know
// what else is closed and takes its firewall down whole. Only then it
// saves.
func unlockSSH(ctx context.Context, dir string) error {
	s := &security{apps: newApps(dir)}
	// server.json first: a move writes the config, then deletes it, so
	// one of the two always holds what is closed.
	old, oldErr := readServerJSON(dir)
	whole, read := readConfig()
	if read == nil && whole.Security == nil {
		whole.Security = old
	}
	if read == nil && whole.Security != nil {
		s.config = *whole.Security
	}
	s.config.SSHOnTailscale = false
	// Always a load, never "loaded already": port 22 must open, whatever
	// the boot copy says.
	rules := func() (string, error) { return firewallRules(s.config, s.web()), nil }
	opened := errors.Join(setFirewall(ctx, rules, true), startSSHD(ctx))

	saved := read
	// Nothing to save on a server that never closed anything.
	if saved == nil && (whole.Security != nil || oldErr != nil) {
		saved = changeSecurity(dir, func(whole *Config) {
			if whole.Security != nil {
				whole.Security.SSHOnTailscale = false
			}
		})
	}
	if saved != nil {
		saved = fmt.Errorf("save %s: %w. Port 22 is open now, but moin may close it again while the file still says so: fix it, then run %s unlock once more", ConfigFile(), saved, installedPath)
	}
	return errors.Join(opened, saved)
}

// keepSecurity puts back what is closed, now and every securityEvery:
// after a reboot, or when someone changed or removed the rules.
func keepSecurity(ctx context.Context, dir string, a *apps) {
	ticker := time.NewTicker(securityEvery)
	defer ticker.Stop()
	for {
		if err := putBackSecurity(ctx, dir, a); err != nil {
			slog.Error("security", "problem", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// putBackSecurity makes the server match the security block once. A
// server that never closed anything is left alone. So is one whose config
// cannot be read this round: it acts on nothing it does not know.
func putBackSecurity(ctx context.Context, dir string, a *apps) error {
	if err := moveServerJSON(dir); err != nil {
		return err
	}
	config, set, err := loadSecurity(dir)
	if err != nil || !set {
		return err
	}
	s := &security{apps: a, config: config}
	return s.apply(ctx)
}

// apply makes the server match the config: the proxy in its mode, once
// the server has an app, the tunnel, and the firewall rules, now and at
// boot. A part that fails does not stop the others.
func (s *security) apply(ctx context.Context) error {
	var proxy error
	if s.apps.hasApps() {
		proxy = s.apps.ensureProxy(ctx, "", func(string, ...any) {})
	}
	return errors.Join(
		proxy,
		s.ensureTunnel(ctx, s.config.TunnelToken),
		setFirewall(ctx, s.rulesNow, false),
	)
}

// rulesNow reads the config again and gives its firewall rules. It runs
// under the firewall's lock: what `moin secure` or `moin unlock` saved
// while this round started the proxy and the tunnel counts.
func (s *security) rulesNow() (string, error) {
	config, _, err := loadSecurity(filepath.Dir(s.apps.dir))
	if err != nil {
		return "", err
	}
	s.config = config
	return firewallRules(s.config, s.web()), nil
}

// resetNetwork takes down the firewall and the tunnel, for an uninstall
// with the apps. What was closed goes with the config.
func resetNetwork(ctx context.Context) error {
	if err := removeFirewall(ctx); err != nil {
		return err
	}
	if _, err := exec.LookPath("docker"); err == nil {
		_ = exec.CommandContext(ctx, "docker", "rm", "-f", tunnelName).Run()
	}
	return nil
}

// OpenSSHHere opens port 22 for an uninstall that keeps the apps: moin
// and its unlock go, so nothing may stay closed behind them. The tunnel
// keeps carrying the web.
func OpenSSHHere(ctx context.Context) error {
	return errors.Join(removeFirewall(ctx), startSSHD(ctx))
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return lines[len(lines)-1]
}

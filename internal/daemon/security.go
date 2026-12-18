package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
)

const (
	guardUnit  = build.Name + "-unlock-guard"
	guardAfter = 2 * time.Minute
)

type SecurityConfig struct {
	SSHOnTailscale bool   `yaml:"ssh_on_tailscale,omitempty"`
	Firewall       bool   `yaml:"firewall,omitempty"`
	TunnelToken    string `yaml:"tunnel_token,omitempty"`
}

func loadSecurity() (config SecurityConfig, set bool, err error) {
	whole, err := readConfig()
	if err != nil || whole.Security == nil {
		return SecurityConfig{}, false, err
	}
	return *whole.Security, true, nil
}

func ServerHere(ctx context.Context) bool {
	return exists(ConfigFile()) || exists(firewallFile) || tableLoaded(ctx)
}

type security struct {
	apps   *apps
	config SecurityConfig
}

func (s *security) proxyMode() string {
	if s.config.TunnelToken != "" {
		return "tunnel"
	}
	return "direct"
}

type Security struct {
	PublicSSH       bool     `json:"public_ssh"`
	SSHOnTailscale  bool     `json:"ssh_on_tailscale"`
	Firewall        bool     `json:"firewall"`
	Tunnel          bool     `json:"tunnel"`
	OpenPorts       []string `json:"open_ports"`
	Published       []string `json:"published"`
	Tailnet         Tailnet  `json:"tailnet"`
	PublicAddresses []string `json:"public_addresses"`
}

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

func (s *security) web() bool {
	return s.config.TunnelToken == "" && s.apps.hasApps()
}

func PublicSSHHere(ctx context.Context) bool {
	config, _, _ := loadSecurity()
	return publicSSH(ctx, config)
}

func publicSSH(ctx context.Context, config SecurityConfig) bool {
	return listening(22) && !(config.SSHOnTailscale && tableLoaded(ctx))
}

type Secure struct {
	CloseSSH    bool   `json:"close_ssh,omitempty"`
	Firewall    bool   `json:"firewall,omitempty"`
	TunnelToken string `json:"tunnel_token,omitempty"`
	TunnelOff   bool   `json:"tunnel_off,omitempty"`
}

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
	config, _, err := loadSecurity()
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
			_ = s.ensureTunnel(ctx, s.config.TunnelToken)
			return s.now(ctx), err
		}
	}
	if err := armGuard(ctx); err != nil {
		return s.now(ctx), fmt.Errorf("set the guard that opens port 22 again: %w. Nothing closed", err)
	}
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
		s.config = before
		return s.now(ctx), err
	}
	s.apps.proxyMode = s.proxyMode
	err = s.apply(ctx)
	return s.now(ctx), err
}

func armGuard(ctx context.Context) error {
	_ = exec.CommandContext(ctx, "systemctl", "stop", guardUnit+".timer").Run()
	_ = exec.CommandContext(ctx, "systemctl", "reset-failed", guardUnit+".service").Run()
	output, err := exec.CommandContext(ctx, "systemd-run", "--quiet", "--unit="+guardUnit,
		"--on-active="+fmt.Sprint(int(guardAfter.Seconds())), "--timer-property=AccuracySec=1s",
		installedPath, "daemon", "unlock").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s", lastLine(string(output)))
	}
	return nil
}

func ConfirmHere(ctx context.Context, dir string) (Security, error) {
	config, _, err := loadSecurity()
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

func UnlockHere(ctx context.Context, dir string) error {
	if os.Geteuid() != 0 {
		return errors.New("run it as root: sudo " + installedPath + " daemon unlock")
	}
	return unlockSSH(ctx, dir)
}

func unlockSSH(ctx context.Context, dir string) error {
	s := &security{apps: newApps(dir)}
	whole, read := readConfig()
	if read == nil && whole.Security != nil {
		s.config = *whole.Security
	}
	s.config.SSHOnTailscale = false
	rules := func() (string, error) { return firewallRules(s.config, s.web()), nil }
	opened := errors.Join(setFirewall(ctx, rules, true), startSSHD(ctx))

	saved := read
	if saved == nil && whole.Security != nil {
		saved = changeConfig(func(whole *Config) error {
			if whole.Security != nil {
				whole.Security.SSHOnTailscale = false
			}
			return nil
		})
	}
	if saved != nil {
		saved = fmt.Errorf("save %s: %w. Port 22 is open now, but %s may close it again while the file still says so: fix it, then run %s daemon unlock once more", ConfigFile(), saved, build.Name, installedPath)
	}
	return errors.Join(opened, saved)
}

func keepSecurity(ctx context.Context, a *apps) {
	ticker := time.NewTicker(securityEvery)
	defer ticker.Stop()
	for {
		if err := putBackSecurity(ctx, a); err != nil {
			slog.Error("security", "problem", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func putBackSecurity(ctx context.Context, a *apps) error {
	config, set, err := loadSecurity()
	if err != nil || !set {
		return err
	}
	s := &security{apps: a, config: config}
	return s.apply(ctx)
}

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

func (s *security) rulesNow() (string, error) {
	config, _, err := loadSecurity()
	if err != nil {
		return "", err
	}
	s.config = config
	return firewallRules(s.config, s.web()), nil
}

func resetNetwork(ctx context.Context) error {
	if err := removeFirewall(ctx); err != nil {
		return err
	}
	if _, err := exec.LookPath("docker"); err == nil {
		_ = exec.CommandContext(ctx, "docker", "rm", "-f", tunnelName).Run()
	}
	return nil
}

func OpenSSHHere(ctx context.Context) error {
	return errors.Join(removeFirewall(ctx), startSSHD(ctx))
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return lines[len(lines)-1]
}

package daemon

import (
	"cmp"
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

func ServerHere(ctx context.Context) bool {
	return exists(ConfigFile()) || exists(firewallFile) || tableLoaded(ctx)
}

type security struct {
	apps   *apps
	config SecurityConfig
}

type Security struct {
	PublicSSH       bool     `json:"public_ssh"`
	SSHPorts        []int    `json:"ssh_ports,omitempty"`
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
		SSHPorts:        sshPorts(),
		SSHOnTailscale:  s.config.SSHOnTailscale && tableLoaded(ctx),
		Firewall:        s.config.Firewall && tableLoaded(ctx),
		Tunnel:          s.config.TunnelToken != "",
		OpenPorts:       []string{},
		Published:       publishedPorts(ctx),
		Tailnet:         TailnetOnServer(ctx),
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

func PublicSSHOnServer(ctx context.Context) bool {
	config, _, _ := loadSecurity()
	return publicSSH(ctx, config)
}

func publicSSH(ctx context.Context, config SecurityConfig) bool {
	return sshListening() && !(config.SSHOnTailscale && tableLoaded(ctx))
}

type Secure struct {
	CloseSSH    bool   `json:"close_ssh,omitempty"`
	Firewall    bool   `json:"firewall,omitempty"`
	TunnelToken string `json:"tunnel_token,omitempty"`
	TunnelOff   bool   `json:"tunnel_off,omitempty"`
}

func SecureOnServer(ctx context.Context, dir string, change Secure, out io.Writer) (Security, error) {
	if change.CloseSSH && TailnetOnServer(ctx).IP == "" {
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
	if err := s.saveWithTunnel(ctx, change, out); err != nil {
		return s.now(ctx), err
	}
	err = s.apply(ctx)
	return s.now(ctx), err
}

func (s *security) saveWithTunnel(ctx context.Context, change Secure, out io.Writer) error {
	if change.TunnelToken != "" {
		unlock, err := fileLock(s.tunnelLockFile())
		if err != nil {
			return err
		}
		defer unlock()
		config, _, err := loadSecurity()
		if err != nil {
			return err
		}
		s.config = config
		if err := s.startNewTunnel(ctx, change.TunnelToken, out); err != nil {
			return err
		}
	}
	if err := armGuard(ctx); err != nil {
		err = fmt.Errorf("set the guard that opens %s again: %w. Nothing closed", sshPortLabel(), err)
		if change.TunnelToken != "" {
			err = errors.Join(err, s.rollbackTunnel(ctx))
		}
		return err
	}
	if err := s.saveSecurityChange(change); err != nil {
		if change.TunnelToken != "" {
			return errors.Join(err, s.rollbackTunnel(ctx))
		}
		return err
	}
	return nil
}

func (s *security) startNewTunnel(ctx context.Context, token string, out io.Writer) error {
	fmt.Fprintln(out, "starting the Cloudflare Tunnel")
	if err := s.ensureTunnel(ctx, token); err != nil {
		return err
	}
	if err := waitTunnel(ctx); err != nil {
		return errors.Join(err, s.rollbackTunnel(ctx))
	}
	return nil
}

func (s *security) rollbackTunnel(ctx context.Context) error {
	rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return s.ensureTunnel(rollbackCtx, s.config.TunnelToken)
}

func (s *security) saveSecurityChange(change Secure) error {
	before := s.config
	err := changeConfig(func(whole *Config) error {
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
	}
	return err
}

func armGuard(ctx context.Context) error {
	_ = exec.CommandContext(ctx, "systemctl", "stop", guardUnit+".timer").Run()
	_ = exec.CommandContext(ctx, "systemctl", "reset-failed", guardUnit+".service").Run()
	output, err := exec.CommandContext(ctx, "systemd-run", "--quiet", "--unit="+guardUnit,
		"--on-active="+fmt.Sprint(int(guardAfter.Seconds())), "--timer-property=AccuracySec=1s",
		installedPath, "daemon", "unlock").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s", cmp.Or(lastLine(string(output)), err.Error()))
	}
	return nil
}

func ConfirmOnServer(ctx context.Context, dir string) (Security, error) {
	config, _, err := loadSecurity()
	if err != nil {
		return Security{}, fmt.Errorf("%w. The guard stays: within 2 minutes %s again", err, SSHPortPhrase(sshPorts(), "opens", "open"))
	}
	s := &security{apps: newApps(dir), config: config}
	if rules := firewallRules(s.config, s.web()); rules != "" && !firewallLoaded(ctx, rules) {
		return Security{}, fmt.Errorf("the firewall is not what %s says. The guard stays: within 2 minutes %s again", ConfigFile(), SSHPortPhrase(sshPorts(), "opens", "open"))
	}
	if exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", guardUnit+".timer").Run() == nil {
		if output, err := exec.CommandContext(ctx, "systemctl", "stop", guardUnit+".timer").CombinedOutput(); err != nil {
			return Security{}, fmt.Errorf("stop the guard: %s", cmp.Or(lastLine(string(output)), err.Error()))
		}
	}
	return s.now(ctx), nil
}

func UnlockOnServer(ctx context.Context, dir string) error {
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
		saved = clearSSHOnTailscale()
	}
	if saved != nil {
		saved = fmt.Errorf("save %s: %w. %s open now, but %s may close it again while the file still says so: fix it, then run %s daemon unlock once more", ConfigFile(), saved, SSHPortSubject(sshPorts()), build.Name, installedPath)
	}
	return errors.Join(opened, saved)
}

func clearSSHOnTailscale() error {
	return changeConfig(func(whole *Config) error {
		if whole.Security != nil {
			whole.Security.SSHOnTailscale = false
		}
		return nil
	})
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
		s.syncTunnel(ctx),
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

func openSSHOnServer(ctx context.Context) error {
	return errors.Join(removeFirewall(ctx), startSSHD(ctx))
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return lines[len(lines)-1]
}

package daemon

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"

	"github.com/axadrn/moin/internal/build"
)

var daemonUnit = `[Unit]
Description=` + build.Name + ` daemon
After=network-online.target docker.service
Wants=network-online.target docker.service

[Service]
ExecStart=` + installedPath + ` daemon
Restart=always
RestartSec=2

[Install]
WantedBy=multi-user.target
`

func SetUpHere(ctx context.Context, name string) error {
	if err := checkDocker(ctx); err != nil {
		return err
	}
	if err := nameServer(name); err != nil {
		return err
	}
	if body, _ := os.ReadFile(unitFile); string(body) != daemonUnit {
		if err := writeWhole(unitFile, []byte(daemonUnit)); err != nil {
			return err
		}
		if err := os.Chmod(unitFile, 0o644); err != nil {
			return err
		}
		if out, err := exec.CommandContext(ctx, "systemctl", "daemon-reload").CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl daemon-reload: %w: %s", err, out)
		}
	}
	out, err := exec.CommandContext(ctx, "systemctl", "enable", "--now", build.Name+"-daemon").CombinedOutput()
	if err != nil {
		return fmt.Errorf("start the %s daemon: %w: %s", build.Name, err, out)
	}
	return nil
}

var serverName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

var newServerName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func CheckServerName(name string) error {
	if !newServerName.MatchString(name) {
		return fmt.Errorf("%q cannot name a server: lowercase letters, digits and dashes, at most 63, starting and ending with a letter or digit", name)
	}
	return nil
}

func nameServer(name string) error {
	config, err := readConfig()
	if err != nil || config.Name != "" {
		return err
	}
	if err := CheckServerName(name); err != nil {
		return err
	}
	return changeConfig(func(config *Config) error {
		if config.Name == "" {
			config.Name = name
		}
		return nil
	})
}

package daemon

import (
	"context"
	"fmt"
	"os"
	"os/exec"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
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

func SetUpOnServer(ctx context.Context, name string) error {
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

func nameServer(name string) error {
	config, err := readConfig()
	if err != nil {
		return err
	}
	if config.Name != "" {
		return protocol.CheckName(config.Name)
	}
	if err := protocol.CheckName(name); err != nil {
		return err
	}
	return changeConfig(func(config *Config) error {
		if config.Name == "" {
			config.Name = name
		}
		return nil
	})
}

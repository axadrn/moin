package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

var (
	unitFile      = "/etc/systemd/system/" + build.Name + "-daemon.service"
	installedPath = "/usr/local/bin/" + build.Name
)

func Uninstall(ctx context.Context, dir string, withApps bool, logf func(string, ...any)) ([]string, error) {
	if _, err := os.Stat(unitFile); err == nil {
		if os.Geteuid() != 0 {
			return nil, errors.New("run it as root, or put sudo in front: sudo " + build.Name + " daemon uninstall")
		}
		unit := build.Name + "-daemon"
		logf("stopping the %s service", unit)
		_ = exec.CommandContext(ctx, "systemctl", "disable", "--now", unit).Run()
		if err := os.Remove(unitFile); err != nil {
			return nil, err
		}
		_ = exec.CommandContext(ctx, "systemctl", "daemon-reload").Run()
	}

	if withApps {
		if err := removeFirewall(ctx); err != nil {
			return nil, err
		}
		if err := MoveToAppJSON(dir); err != nil {
			return nil, err
		}
	}
	a := newApps(dir)
	appNames := a.names()
	_, err := exec.LookPath("docker")
	hasDocker := err == nil
	if withApps {
		for _, app := range appNames {
			if !hasDocker {
				break
			}
			logf("removing %s with its data", app)
			for _, name := range []string{a.projectOf(app), project(app)} {
				err := a.downProject(ctx, name, "--volumes", "--rmi", "all", "--remove-orphans")
				if err != nil {
					return nil, fmt.Errorf("remove %s: %w", app, err)
				}
			}
			for _, volume := range a.volumeNames(app) {
				_, _ = a.output(ctx, "docker", "volume", "rm", "-f", volume)
			}
			volumes, _ := a.output(ctx, "docker", "volume", "ls", "-q", "--filter", "name="+ourName+"-restore-"+app+"-")
			for _, volume := range strings.Fields(volumes) {
				_, _ = a.output(ctx, "docker", "volume", "rm", "-f", volume)
			}
		}
		logf("removing the proxy, the tunnel and the firewall")
		_, _ = a.output(ctx, "docker", "rm", "-f", proxyName)
		_, _ = a.output(ctx, "docker", "network", "rm", proxyNetwork)
		networks, _ := a.ourNetworks(ctx)
		for _, network := range networks {
			logf("removing the network %s", network)
			_, _ = a.output(ctx, "docker", "network", "rm", network)
		}
		if err := resetNetwork(ctx); err != nil {
			return nil, err
		}
		err = os.RemoveAll(dir)
		if err != nil {
			return nil, err
		}
		logf("removing the config with the keys of the bucket, and the server's backup key, in %s", filepath.Dir(ConfigFile()))
		for _, file := range []string{ConfigFile(), configLockFile(), serverKeyFile(), serverKeyFile() + ".lock"} {
			if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
		_ = os.Remove(filepath.Dir(ConfigFile()))
	} else {
		if _, err := os.Stat(firewallFile); err == nil || tableLoaded(ctx) {
			if err := OpenSSHHere(ctx); err != nil {
				return nil, err
			}
			logf("port 22 is open to the internet again, and the firewall is off")
		}
		whole, err := readConfig()
		if err != nil {
			return nil, fmt.Errorf("%w. Fix the file, then run this again, so it forgets what was closed", err)
		}
		if whole.Security != nil {
			err := changeConfig(func(whole *Config) error {
				if whole.Security == nil || whole.Security.TunnelToken == "" {
					whole.Security = nil
				} else {
					whole.Security = &SecurityConfig{TunnelToken: whole.Security.TunnelToken}
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
		}
		for _, app := range appNames {
			unlock := a.lock(app)
			err := a.stopFollowing(app)
			unlock()
			if err != nil {
				return nil, err
			}
		}
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if entry.Name() == "apps" || entry.Name() == "traefik" || entry.Name() == "routes" {
				continue
			}
			err = os.RemoveAll(filepath.Join(dir, entry.Name()))
			if err != nil {
				return nil, err
			}
		}
	}

	if executable, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(executable); err == nil {
			executable = resolved
		}
		if executable == installedPath {
			logf("removing %s", installedPath)
			err = os.Remove(installedPath)
			if err != nil {
				return nil, err
			}
		}
	}

	var kept []string
	if !withApps && len(appNames) > 0 {
		kept = append(kept, fmt.Sprintf("the apps %s with their data in %s", strings.Join(appNames, ", "), filepath.Join(dir, "apps")))
	}
	if !withApps && hasDocker {
		if _, err := a.output(ctx, "docker", "inspect", proxyName); err == nil {
			kept = append(kept, "the proxy container "+proxyName+", and the tunnel when it was on")
		}
	}
	if _, err := os.Stat(ConfigFile()); err == nil {
		kept = append(kept, "the config in "+ConfigFile()+", which holds the keys of the bucket, and the server's backup key next to it")
	}
	if hasDocker {
		kept = append(kept, "Docker")
	}
	return kept, nil
}

func (a *apps) names() []string {
	entries, _ := os.ReadDir(a.dir)
	var names []string
	for _, entry := range entries {
		if entry.IsDir() && protocol.ValidAppName(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	return names
}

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

// Where moin lives on a server.
var (
	unitFile      = "/etc/systemd/system/" + build.Name + "-daemon.service"
	installedPath = "/usr/local/bin/" + build.Name
)

// Uninstall removes the daemon from this server: its systemd service, its
// binary and its state in dir. The apps keep running with their data, the
// proxy and the tunnel, unless withApps: then it takes all of
// them down too, data included, and the config with the keys of the
// bucket and the server's backup key. It returns what stays on the server.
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
		// The firewall goes first, before anything is deleted: when it
		// can't, moin stays, with its unlock.
		if err := removeFirewall(ctx); err != nil {
			return nil, err
		}
		// The apps' projects and volumes are in app.json. It can go after
		// the next release, like MoveToAppJSON.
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
			// The project it runs as, and the one from before renames
			// with the volumes compose named after it.
			for _, name := range []string{a.projectOf(app), project(app)} {
				err := a.downProject(ctx, name, "--volumes", "--rmi", "all", "--remove-orphans")
				if err != nil {
					return nil, fmt.Errorf("remove %s: %w", app, err)
				}
			}
			for _, volume := range a.volumeNames(app) {
				_, _ = a.output(ctx, "docker", "volume", "rm", "-f", volume)
			}
			// A Postgres a restore switched runs on a volume of moin's,
			// outside the app's own.
			volumes, _ := a.output(ctx, "docker", "volume", "ls", "-q", "--filter", "name="+ourName+"-restore-"+app+"-")
			for _, volume := range strings.Fields(volumes) {
				_, _ = a.output(ctx, "docker", "volume", "rm", "-f", volume)
			}
		}
		logf("removing the proxy, the tunnel and the firewall")
		_, _ = a.output(ctx, "docker", "rm", "-f", proxyName)
		_, _ = a.output(ctx, "docker", "network", "rm", proxyNetwork)
		// The networks of moin's that connected the apps.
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
		// The config holds the keys of the bucket. The copies in the bucket
		// stay, and your own backup key still opens them.
		logf("removing the config with the keys of the bucket, and the server's backup key, in %s", filepath.Dir(ConfigFile()))
		for _, file := range []string{ConfigFile(), configLockFile(), serverKeyFile(), serverKeyFile() + ".lock"} {
			if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
		// The folder goes when nothing else is in it.
		_ = os.Remove(filepath.Dir(ConfigFile()))
	} else {
		// moin unlock goes with moin, so nothing may stay closed behind
		// it: port 22 opens wherever moin's firewall is. The tunnel keeps
		// carrying the web.
		if _, err := os.Stat(firewallFile); err == nil || tableLoaded(ctx) {
			if err := OpenSSHHere(ctx); err != nil {
				return nil, err
			}
			logf("port 22 is open to the internet again, and the firewall is off")
		}
		// The config stays, but a moin installed again later starts with
		// nothing closed. It keeps the tunnel, which still carries the
		// web: that moin keeps the proxy behind it, off ports 80 and 443.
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
		// What the apps follow goes with moin, with the deploy keys: a
		// moin installed again later does not deploy a push by itself.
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
			// The apps keep their data, and the proxy its certificates
			// and routes.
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

// names lists the apps this server has a directory for.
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

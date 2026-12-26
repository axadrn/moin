package daemon

import (
	"cmp"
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
	if err := stopDaemonUnit(ctx, logf); err != nil {
		return nil, err
	}
	_ = exec.CommandContext(ctx, "systemctl", "stop", guardUnit+".timer").Run()
	a := newApps(dir)
	appNames, err := a.readNames()
	if err != nil {
		return nil, err
	}
	_, dockerErr := exec.LookPath("docker")
	hasDocker := dockerErr == nil
	if withApps {
		if err := uninstallWithApps(ctx, a, dir, appNames, hasDocker, logf); err != nil {
			return nil, err
		}
	} else {
		if err := uninstallKeepApps(ctx, a, dir, appNames, logf); err != nil {
			return nil, err
		}
	}
	if err := removeInstalledBinary(logf); err != nil {
		return nil, err
	}
	return keptAfterUninstall(ctx, a, dir, appNames, withApps, hasDocker), nil
}

func stopDaemonUnit(ctx context.Context, logf func(string, ...any)) error {
	if _, err := os.Stat(unitFile); err != nil {
		return nil
	}
	if os.Geteuid() != 0 {
		return errors.New("run it as root, or put sudo in front: sudo " + build.Name + " daemon uninstall")
	}
	unit := build.Name + "-daemon"
	logf("stopping the %s service", unit)
	if output, err := exec.CommandContext(ctx, "systemctl", "disable", "--now", unit).CombinedOutput(); err != nil {
		return fmt.Errorf("stop the %s service: %s", unit, cmp.Or(lastLine(string(output)), err.Error()))
	}
	if err := os.Remove(unitFile); err != nil {
		return err
	}
	_ = exec.CommandContext(ctx, "systemctl", "daemon-reload").Run()
	return nil
}

func uninstallWithApps(ctx context.Context, a *apps, dir string, appNames []string, hasDocker bool, logf func(string, ...any)) error {
	if err := removeFirewall(ctx); err != nil {
		return err
	}
	if err := removeAllApps(ctx, a, appNames, hasDocker, logf); err != nil {
		return err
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
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	logf("removing the config with the keys of the bucket, and the server's backup key, in %s", filepath.Dir(ConfigFile()))
	for _, file := range []string{ConfigFile(), configLockFile(), serverKeyFile(), serverKeyFile() + ".lock", firewallFile + ".lock"} {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	_ = os.Remove(filepath.Dir(ConfigFile()))
	return nil
}

func removeAllApps(ctx context.Context, a *apps, appNames []string, hasDocker bool, logf func(string, ...any)) error {
	if !hasDocker {
		return nil
	}
	for _, app := range appNames {
		if err := removeAppAndVolumes(ctx, a, app, logf); err != nil {
			return err
		}
	}
	return nil
}

func removeAppAndVolumes(ctx context.Context, a *apps, app string, logf func(string, ...any)) error {
	logf("removing %s with its data", app)
	if err := a.downProject(ctx, app, "--volumes", "--rmi", "all", "--remove-orphans"); err != nil {
		return fmt.Errorf("remove %s: %w", app, err)
	}
	volumes, err := a.output(ctx, "docker", "volume", "ls", "--filter", "label=com.docker.compose.project="+app, "--format", "{{.Name}}")
	if err != nil {
		return fmt.Errorf("list volumes of %s: %w", app, err)
	}
	var errs []error
	for _, volume := range strings.Fields(volumes) {
		if _, err := a.output(ctx, "docker", "volume", "rm", "-f", volume); err != nil {
			errs = append(errs, fmt.Errorf("remove volume %s of %s: %w", volume, app, err))
		}
	}
	return errors.Join(errs...)
}

func uninstallKeepApps(ctx context.Context, a *apps, dir string, appNames []string, logf func(string, ...any)) error {
	if _, err := os.Stat(firewallFile); err == nil || tableLoaded(ctx) {
		if err := openSSHOnServer(ctx); err != nil {
			return err
		}
		logf("%s open to the internet again, and the firewall is off", SSHPortPhrase(sshPorts(), "is", "are"))
	}
	if err := clearClosedSecurityConfig(); err != nil {
		return err
	}
	for _, app := range appNames {
		unlock, err := a.lockApp(app)
		if err != nil {
			return err
		}
		_, err = a.stopFollowing(app)
		if err == nil {
			err = a.removeDeployKey(app)
		}
		unlock()
		if err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == "apps" || entry.Name() == "traefik" || entry.Name() == "routes" {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func clearClosedSecurityConfig() error {
	whole, err := readConfig()
	if err != nil {
		return fmt.Errorf("%w. Fix the file, then run this again, so it forgets what was closed", err)
	}
	if whole.Security == nil {
		return nil
	}
	return changeConfig(func(whole *Config) error {
		if whole.Security == nil || whole.Security.TunnelToken == "" {
			whole.Security = nil
			return nil
		}
		whole.Security = &SecurityConfig{TunnelToken: whole.Security.TunnelToken}
		return nil
	})
}

func removeInstalledBinary(logf func(string, ...any)) error {
	executable, err := os.Executable()
	if err != nil {
		return nil
	}
	if resolved, err := filepath.EvalSymlinks(executable); err == nil {
		executable = resolved
	}
	if executable != installedPath {
		return nil
	}
	logf("removing %s", installedPath)
	return os.Remove(installedPath)
}

func keptAfterUninstall(ctx context.Context, a *apps, dir string, appNames []string, withApps, hasDocker bool) []string {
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
	return kept
}

func (a *apps) readNames() ([]string, error) {
	entries, err := os.ReadDir(a.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() && protocol.ValidName(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

func (a *apps) names() []string {
	names, _ := a.readNames()
	return names
}

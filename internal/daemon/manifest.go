package daemon

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

func manifestFileName() string {
	return build.Name + ".yml"
}

func (a *apps) syncManifest(ctx context.Context, d *deployRun, src string) error {
	path := filepath.Join(src, manifestFileName())
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", manifestFileName(), err)
	}
	manifest, err := protocol.ParseManifest(body)
	if err != nil {
		return fmt.Errorf("%s: %w", manifestFileName(), err)
	}
	if manifest.App != d.start.App {
		return fmt.Errorf("%s names app %q, not %q", manifestFileName(), manifest.App, d.start.App)
	}
	if err := a.syncManifestDomains(d, manifest); err != nil {
		return err
	}
	if err := a.syncManifestNetworks(ctx, d, manifest); err != nil {
		return err
	}
	if err := a.syncManifestBackups(d, manifest); err != nil {
		return err
	}
	return a.syncManifestFollow(d, manifest)
}

func (a *apps) syncManifestDomains(d *deployRun, m protocol.Manifest) error {
	services, _ := d.config["services"].(map[string]any)
	serviceNames := slices.Sorted(maps.Keys(services))
	want, err := buildManifestDomains(m, d.detected.Service, serviceNames)
	if err != nil {
		return err
	}
	for _, line := range want {
		owner, err := a.findDomainOwner(line.Domain)
		if err != nil {
			return err
		}
		if owner != "" && owner != d.start.App {
			return fmt.Errorf("%s belongs to %s already", line.Domain, owner)
		}
	}
	if err := a.change(d.start.App, func(state *App) error {
		state.Domains = want
		state.PendingChanges = slices.DeleteFunc(state.PendingChanges, func(k string) bool { return k == "domains" })
		if len(state.PendingChanges) == 0 {
			state.PendingCount = 0
			state.NeedsRestart = false
		}
		return nil
	}); err != nil {
		return err
	}
	d.start.Domains = a.domains(d.start.App)
	return nil
}

func buildManifestDomains(m protocol.Manifest, mainService string, services []string) ([]Domain, error) {
	list := make([]Domain, 0, len(m.Domains))
	for _, domain := range m.Domains {
		list = append(list, Domain{Domain: domain})
	}
	for _, svc := range slices.Sorted(maps.Keys(m.ServiceDomains)) {
		if len(services) > 0 && !slices.Contains(services, svc) {
			return nil, fmt.Errorf("%s: service_domains references unknown service %s (have: %s)", manifestFileName(), svc, strings.Join(services, ", "))
		}
		target := svc
		if target == mainService {
			target = ""
		}
		for _, domain := range m.ServiceDomains[svc] {
			list = append(list, Domain{Domain: domain, Service: target})
		}
	}
	return list, nil
}

func (a *apps) syncManifestNetworks(ctx context.Context, d *deployRun, m protocol.Manifest) error {
	old := a.networkList(d.start.App)
	want := make([]Network, 0, len(m.Networks))
	for _, name := range m.Networks {
		line := Network{Name: name}
		if err := a.checkManifestNetwork(d.start.App, line); err != nil {
			return err
		}
		want = append(want, line)
	}
	if slices.Equal(old, want) {
		return nil
	}
	unlock, err := fileLock(a.networksLockFile())
	if err != nil {
		return err
	}
	defer unlock()
	if err := a.ensureManifestNetworks(ctx, want); err != nil {
		return err
	}
	if err := a.saveNetworks(d.start.App, want); err != nil {
		return err
	}
	d.removedNetworks = diffRemovedNetworks(old, want)
	return nil
}

func (a *apps) checkManifestNetwork(app string, line Network) error {
	if err := protocol.CheckName(line.Name); err != nil {
		return err
	}
	answers := answersTo(app, line)
	switch {
	case line.Name == proxyNetwork:
		return fmt.Errorf("%s is the proxy's network: pick another name", line.Name)
	case containerLike.MatchString(answers):
		return fmt.Errorf("%s ends like the name of a container, so it cannot be a name on a network", answers)
	}
	if owner := a.networkAliasOwner(line.Name, answers); owner != "" && owner != app {
		return fmt.Errorf("%s answers to %s on %s already", owner, answers, line.Name)
	}
	return nil
}

func (a *apps) ensureManifestNetworks(ctx context.Context, want []Network) error {
	if len(want) == 0 {
		return nil
	}
	ours, err := a.ourNetworks(ctx)
	if err != nil {
		return err
	}
	for _, line := range want {
		if slices.Contains(ours, line.Name) {
			continue
		}
		if _, err := a.output(ctx, "docker", "network", "create", "--label", labelNetwork+"=true", line.Name); err != nil {
			return fmt.Errorf("make the network %s: %w", line.Name, err)
		}
	}
	return nil
}

func diffRemovedNetworks(old, want []Network) []Network {
	var removed []Network
	for _, line := range old {
		if !slices.Contains(want, line) {
			removed = append(removed, line)
		}
	}
	return removed
}

func (a *apps) syncManifestBackups(d *deployRun, m protocol.Manifest) error {
	every, off := protocol.ManifestBackupEvery(m.Backups)
	want := Schedule{Every: every, Keep: m.Keep, Files: m.Files, Off: off}
	have := d.server.Backups.Apps[d.start.App]
	if have == want {
		return nil
	}
	err := changeConfig(func(c *Config) error {
		if want == (Schedule{}) {
			delete(c.Backups.Apps, d.start.App)
			return nil
		}
		if c.Backups.Apps == nil {
			c.Backups.Apps = map[string]Schedule{}
		}
		c.Backups.Apps[d.start.App] = want
		return nil
	})
	if err != nil {
		return err
	}
	server, err := LoadConfig()
	if err != nil {
		return err
	}
	d.server = server
	return nil
}

func (a *apps) syncManifestFollow(d *deployRun, m protocol.Manifest) error {
	if m.Follow == nil {
		return a.clearManifestFollow(d.start.App)
	}
	if m.Follow.Image != "" {
		return a.setManifestFollowImage(d.start.App, m.Follow.Image)
	}
	return a.setManifestFollowRepo(d, m.Follow)
}

func (a *apps) clearManifestFollow(app string) error {
	if _, ok := a.following(app); !ok {
		return nil
	}
	if err := a.change(app, func(state *App) error {
		state.Follow = nil
		return nil
	}); err != nil {
		return err
	}
	return a.removeDeployKey(app)
}

func (a *apps) setManifestFollowImage(app, image string) error {
	if err := a.change(app, func(state *App) error {
		if old := state.Follow; old == nil || old.Image != image || old.Repo != "" {
			state.Follow = &Follow{Image: image}
		}
		return nil
	}); err != nil {
		return err
	}
	return a.removeDeployKey(app)
}

func (a *apps) setManifestFollowRepo(d *deployRun, f *protocol.ManifestFollow) error {
	if err := CheckRepo(f.Repo); err != nil {
		return err
	}
	if !validBranch(f.Branch) {
		return fmt.Errorf("%q is not a branch name", f.Branch)
	}
	repo := SSHRepo(f.Repo)
	publicKey, err := a.ensureDeployKey(d.start.App)
	if err != nil {
		return err
	}
	err = a.change(d.start.App, func(state *App) error {
		old := state.Follow
		if old == nil || old.Image != "" || old.Repo != repo || old.Branch != f.Branch || old.Path != f.Path {
			state.Follow = &Follow{Repo: repo, Branch: f.Branch, Path: f.Path}
		}
		return nil
	})
	if err != nil {
		return err
	}
	d.deployKey = publicKey
	d.followRepo = repo
	return nil
}

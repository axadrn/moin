package daemon

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

func manifestFileName() string {
	return build.Name + ".yml"
}

type preparedManifest struct {
	domains  []Domain
	networks []Network
	schedule Schedule
	follow   *Follow
}

func (a *apps) domainsLockFile() string {
	return a.lockFile(".domains")
}

func resolveManifestPath(src, rel string) (string, string, error) {
	name := manifestFileName()
	if rel != "" {
		if strings.Contains(rel, "\\") || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "-") {
			return "", "", fmt.Errorf("manifest path %q must be a relative path inside the repository", rel)
		}
		cleaned := path.Clean(rel)
		if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
			return "", "", fmt.Errorf("manifest path %q must stay inside the repository", rel)
		}
		name = cleaned
	}
	full := filepath.Join(src, filepath.FromSlash(name))
	info, err := os.Lstat(full)
	if errors.Is(err, os.ErrNotExist) {
		if rel != "" {
			return "", name, fmt.Errorf("%s not found in deployed commit", name)
		}
		return "", name, nil
	}
	if err != nil {
		return "", name, err
	}
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
		return "", name, fmt.Errorf("%s must be a regular file", name)
	}
	return full, name, nil
}

func (a *apps) prepareManifest(d *deployRun, src string) error {
	full, name, err := resolveManifestPath(src, d.start.Manifest)
	if err != nil || full == "" {
		return err
	}
	body, err := os.ReadFile(full)
	if err != nil {
		return fmt.Errorf("read %s: %w", name, err)
	}
	manifest, err := protocol.ParseManifest(body)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if manifest.App != d.start.App {
		return fmt.Errorf("%s names app %q, not %q", name, manifest.App, d.start.App)
	}
	prepared, err := a.buildPreparedManifest(d, manifest, name)
	if err != nil {
		return err
	}
	d.manifest = prepared
	d.start.Domains = domainsFromList(prepared.domains)
	return nil
}

func (a *apps) buildPreparedManifest(d *deployRun, m protocol.Manifest, name string) (*preparedManifest, error) {
	services, _ := d.config["services"].(map[string]any)
	serviceNames := slices.Sorted(maps.Keys(services))
	domains, err := buildManifestDomains(m, d.detected.Service, serviceNames, name)
	if err != nil {
		return nil, err
	}
	if err := a.checkManifestDomains(d.start.App, domains); err != nil {
		return nil, err
	}
	networks, err := a.prepareManifestNetworks(d.start.App, m.Networks)
	if err != nil {
		return nil, err
	}
	every, off := protocol.ManifestBackupEvery(m.Backups)
	schedule := Schedule{Every: every, Keep: m.Keep, Files: m.Files, Off: off}
	follow, err := prepareManifestFollow(d.start.Folder, m.Follow)
	if err != nil {
		return nil, err
	}
	return &preparedManifest{
		domains:  domains,
		networks: networks,
		schedule: schedule,
		follow:   follow,
	}, nil
}

func domainsFromList(list []Domain) *protocol.Domains {
	domains := &protocol.Domains{Instant: "sslip.io", InstantIP: firstIPv4()}
	for _, line := range list {
		if line.Service == "" {
			domains.Domains = append(domains.Domains, line.Domain)
			continue
		}
		if domains.Services == nil {
			domains.Services = map[string][]string{}
		}
		domains.Services[line.Service] = append(domains.Services[line.Service], line.Domain)
	}
	return domains
}

func (a *apps) checkManifestDomains(app string, want []Domain) error {
	unlock, err := fileLock(a.domainsLockFile())
	if err != nil {
		return err
	}
	defer unlock()
	for _, line := range want {
		owner, err := a.findDomainOwner(line.Domain)
		if err != nil {
			return err
		}
		if owner != "" && owner != app {
			return fmt.Errorf("%s belongs to %s already", line.Domain, owner)
		}
	}
	return nil
}

func buildManifestDomains(m protocol.Manifest, mainService string, services []string, name string) ([]Domain, error) {
	list := make([]Domain, 0, len(m.Domains))
	for _, domain := range m.Domains {
		list = append(list, Domain{Domain: domain})
	}
	for _, svc := range slices.Sorted(maps.Keys(m.ServiceDomains)) {
		if len(services) > 0 && !slices.Contains(services, svc) {
			return nil, fmt.Errorf("%s: service_domains references unknown service %s (have: %s)", name, svc, strings.Join(services, ", "))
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

func (a *apps) prepareManifestNetworks(app string, names []string) ([]Network, error) {
	want := make([]Network, 0, len(names))
	for _, name := range names {
		line := Network{Name: name}
		if err := a.checkManifestNetwork(app, line); err != nil {
			return nil, err
		}
		want = append(want, line)
	}
	return want, nil
}

func prepareManifestFollow(folder string, f *protocol.ManifestFollow) (*Follow, error) {
	if f == nil {
		return nil, nil
	}
	if f.Image != "" {
		return &Follow{Image: f.Image}, nil
	}
	if err := CheckRepo(f.Repo); err != nil {
		return nil, err
	}
	if !validBranch(f.Branch) {
		return nil, fmt.Errorf("%q is not a branch name", f.Branch)
	}
	followPath := f.Path
	if followPath == "" && folder != "" && folder != "." {
		followPath = folder
	}
	return &Follow{Repo: SSHRepo(f.Repo), Branch: f.Branch, Path: followPath}, nil
}

func (a *apps) commitManifest(ctx context.Context, d *deployRun) error {
	if d.manifest == nil {
		return nil
	}
	if err := a.commitManifestDomains(d.start.App, d.manifest.domains); err != nil {
		return err
	}
	if err := a.commitManifestNetworks(ctx, d, d.manifest.networks); err != nil {
		return err
	}
	if err := a.commitManifestBackups(d, d.manifest.schedule); err != nil {
		return err
	}
	return a.commitManifestFollow(d, d.manifest.follow)
}

func (a *apps) commitManifestDomains(app string, want []Domain) error {
	unlock, err := fileLock(a.domainsLockFile())
	if err != nil {
		return err
	}
	defer unlock()
	for _, line := range want {
		owner, err := a.findDomainOwner(line.Domain)
		if err != nil {
			return err
		}
		if owner != "" && owner != app {
			return fmt.Errorf("%s belongs to %s already", line.Domain, owner)
		}
	}
	return a.change(app, func(state *App) error {
		state.Domains = want
		return nil
	})
}

func (a *apps) commitManifestNetworks(ctx context.Context, d *deployRun, want []Network) error {
	old := a.networkList(d.start.App)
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
	if err := a.joinLocked(ctx, d.start.App, d.detected.Service); err != nil {
		return err
	}
	if removed := diffRemovedNetworks(old, want); len(removed) > 0 {
		a.pruneLocked(ctx, removed)
	}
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

func (a *apps) commitManifestBackups(d *deployRun, want Schedule) error {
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

func (a *apps) commitManifestFollow(d *deployRun, want *Follow) error {
	if want == nil {
		return a.clearManifestFollow(d.start.App)
	}
	if want.Image != "" {
		return a.setManifestFollowImage(d.start.App, want.Image)
	}
	return a.setManifestFollowRepo(d, want)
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

func (a *apps) setManifestFollowRepo(d *deployRun, want *Follow) error {
	publicKey, err := a.ensureDeployKey(d.start.App)
	if err != nil {
		return err
	}
	err = a.change(d.start.App, func(state *App) error {
		old := state.Follow
		if old == nil || old.Image != "" || old.Repo != want.Repo || old.Branch != want.Branch || old.Path != want.Path {
			state.Follow = &Follow{Repo: want.Repo, Branch: want.Branch, Path: want.Path}
		}
		return nil
	})
	if err != nil {
		return err
	}
	d.deployKey = publicKey
	d.followRepo = want.Repo
	return nil
}

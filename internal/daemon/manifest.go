package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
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
	schedule Schedule
	follow   *Follow
}

func (a *apps) domainsLockFile() string {
	return a.lockFile(".domains")
}

func readManifest(src, rel string) (protocol.Manifest, string, error) {
	name, err := protocol.CleanSubpath(cmp.Or(rel, manifestFileName()))
	if err != nil {
		return protocol.Manifest{}, "", fmt.Errorf("manifest path: %w", err)
	}
	root, err := os.OpenRoot(src)
	if err != nil {
		return protocol.Manifest{}, name, err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return protocol.Manifest{}, name, fmt.Errorf("%s is not in the deployed commit: run `%s init` and commit it", name, build.Name)
	}
	if err != nil {
		return protocol.Manifest{}, name, err
	}
	if !info.Mode().IsRegular() {
		return protocol.Manifest{}, name, fmt.Errorf("%s must be a regular file", name)
	}
	file, err := root.Open(name)
	if err != nil {
		return protocol.Manifest{}, name, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, protocol.MaxManifestBytes+1))
	if err != nil {
		return protocol.Manifest{}, name, fmt.Errorf("read %s: %w", name, err)
	}
	manifest, err := protocol.ParseManifest(body)
	if err != nil {
		return protocol.Manifest{}, name, fmt.Errorf("%s: %w", name, err)
	}
	return manifest, name, nil
}

func (a *apps) prepareManifest(d *deployRun, src string) error {
	manifest, name, err := readManifest(src, d.start.Manifest)
	if err != nil {
		return err
	}
	if manifest.App != d.start.App {
		return fmt.Errorf("%s names app %q, not %q", name, manifest.App, d.start.App)
	}
	services, _ := d.config["services"].(map[string]any)
	domains, err := manifestDomains(manifest, d.detected.Service, slices.Sorted(maps.Keys(services)), name)
	if err != nil {
		return err
	}
	if err := a.checkDomainsFree(d.start.App, domains); err != nil {
		return err
	}
	networks, err := a.manifestNetworks(d.start.App, manifest.Networks)
	if err != nil {
		return err
	}
	follow, err := manifestFollow(d.start, manifest.Follow)
	if err != nil {
		return err
	}
	every, off := protocol.ManifestBackupEvery(manifest.Backups)
	d.manifest = &preparedManifest{
		domains:  domains,
		schedule: Schedule{Every: every, Keep: manifest.Keep, Files: manifest.Files, Off: off},
		follow:   follow,
	}
	d.networks = networks
	d.start.Domains = domainsFromList(domains)
	return nil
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

func (a *apps) checkDomainsFree(app string, want []Domain) error {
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

func manifestDomains(m protocol.Manifest, mainService string, services []string, name string) ([]Domain, error) {
	list := make([]Domain, 0, len(m.Domains))
	for _, domain := range m.Domains {
		list = append(list, Domain{Domain: domain})
	}
	for _, svc := range slices.Sorted(maps.Keys(m.ServiceDomains)) {
		if !slices.Contains(services, svc) {
			return nil, fmt.Errorf("%s: service_domains names the service %s, but the app only has %s", name, svc, strings.Join(services, ", "))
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

func (a *apps) manifestNetworks(app string, names []string) ([]Network, error) {
	want := make([]Network, 0, len(names))
	for _, name := range names {
		line := Network{Name: name}
		if err := a.checkNetworkFree(app, line); err != nil {
			return nil, err
		}
		want = append(want, line)
	}
	return want, nil
}

func manifestFollow(start protocol.DeployStart, want *protocol.ManifestFollow) (*Follow, error) {
	if want == nil {
		return nil, nil
	}
	if want.Image != "" {
		if !validImage(want.Image) {
			return nil, fmt.Errorf("follow.image: %q is not an image", want.Image)
		}
		return &Follow{Image: want.Image}, nil
	}
	if err := CheckRepo(want.Repo); err != nil {
		return nil, err
	}
	if !validBranch(want.Branch) {
		return nil, fmt.Errorf("%q is not a branch name", want.Branch)
	}
	folder := want.Path
	if folder == "" && start.Folder != "." {
		folder = start.Folder
	}
	return &Follow{Repo: SSHRepo(want.Repo), Branch: want.Branch, Path: folder, Manifest: start.Manifest}, nil
}

func (a *apps) commitManifest(ctx context.Context, d *deployRun) error {
	if d.manifest == nil {
		return nil
	}
	return errors.Join(
		a.commitManifestDomains(d.start.App, d.manifest.domains),
		a.commitManifestNetworks(ctx, d.start.App, d.networks),
		a.commitManifestBackups(d, d.manifest.schedule),
		a.commitManifestFollow(d.start.App, d.manifest.follow),
	)
}

func (a *apps) commitManifestDomains(app string, want []Domain) error {
	unlock, err := fileLock(a.domainsLockFile())
	if err != nil {
		return err
	}
	defer unlock()
	if err := a.checkDomainsFree(app, want); err != nil {
		return err
	}
	return a.change(app, func(state *App) error {
		state.Domains = want
		return nil
	})
}

func (a *apps) commitManifestNetworks(ctx context.Context, app string, want []Network) error {
	old := a.networkList(app)
	if slices.Equal(old, want) {
		return nil
	}
	unlock, err := fileLock(a.networksLockFile())
	if err != nil {
		return err
	}
	defer unlock()
	err = a.change(app, func(state *App) error {
		state.Networks = want
		return nil
	})
	if err != nil {
		return err
	}
	a.pruneLocked(ctx, old)
	return nil
}

func (a *apps) checkNetworkFree(app string, line Network) error {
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

func (a *apps) commitManifestFollow(app string, want *Follow) error {
	err := a.change(app, func(state *App) error {
		if want == nil || !want.sameTarget(state.Follow) {
			state.Follow = want
		}
		return nil
	})
	if err != nil {
		return err
	}
	if want == nil || want.Image != "" {
		return a.removeDeployKey(app)
	}
	_, err = a.ensureDeployKey(app)
	return err
}

package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/axadrn/moin/protocol"
)

type Domain struct {
	Domain  string `json:"domain"`
	Service string `json:"service,omitempty"`
}

func (a *apps) domainList(app string) ([]Domain, error) {
	state, err := a.load(app)
	if err != nil {
		return nil, err
	}
	return append([]Domain{}, state.Domains...), nil
}

func (a *apps) domains(app string) *protocol.Domains {
	domains := &protocol.Domains{Instant: "sslip.io", InstantIP: firstIPv4()}
	list, _ := a.domainList(app)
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

func DomainsOnServer(dir, app string) ([]Domain, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return nil, err
	}
	return a.domainList(app)
}

func cleanDomain(raw string) (string, error) {
	domain := strings.ToLower(strings.TrimSpace(raw))
	if !protocol.ValidDomain(domain) {
		return "", fmt.Errorf("%q is not a domain name, like my-app.example.com", domain)
	}
	return domain, nil
}

func AddDomainOnServer(dir, app, domain, service string) (Result, error) {
	a := newApps(dir)
	if err := protocol.CheckName(app); err != nil {
		return Result{}, err
	}
	domain, err := cleanDomain(domain)
	if err != nil {
		return Result{}, err
	}
	unlock, err := a.lockApp(app)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	if err := a.mustHave(app); err != nil {
		return Result{}, err
	}
	owner, err := a.findDomainOwner(domain)
	if err != nil {
		return Result{}, err
	}
	if owner != "" {
		return Result{}, fmt.Errorf("%s belongs to %s already", domain, owner)
	}
	if service != "" {
		detected := a.live(app)
		services := a.services(app)
		if !slices.Contains(services, service) {
			return Result{}, fmt.Errorf("%s has no service %s, only %s", app, service, strings.Join(services, ", "))
		}
		if service == detected.Service {
			service = ""
		}
	}
	if err := a.addDomain(app, Domain{Domain: domain, Service: service}); err != nil {
		return Result{}, err
	}
	result, err := a.applyDomains(app, func() error {
		_, err := a.removeDomain(app, domain)
		return err
	})
	result.PublicAddresses = publicAddresses()
	return result, err
}

func (a *apps) addDomainLine(app, domain string) error {
	domain, err := cleanDomain(domain)
	if err != nil {
		return err
	}
	owner, err := a.findDomainOwner(domain)
	if err != nil {
		return err
	}
	if owner == app {
		return nil
	}
	if owner != "" {
		return fmt.Errorf("%s belongs to %s already", domain, owner)
	}
	return a.addDomain(app, Domain{Domain: domain})
}

func RemoveDomainOnServer(dir, app, domain string) (Result, error) {
	a := newApps(dir)
	if err := protocol.CheckName(app); err != nil {
		return Result{}, err
	}
	unlock, err := a.lockApp(app)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	if err := a.mustHave(app); err != nil {
		return Result{}, err
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	removed, err := a.removeDomain(app, domain)
	if err != nil {
		return Result{}, err
	}
	return a.applyDomains(app, func() error { return a.addDomain(app, removed) })
}

func (a *apps) addDomain(app string, line Domain) error {
	return a.change(app, func(state *App) error {
		if slices.ContainsFunc(state.Domains, func(have Domain) bool { return have.Domain == line.Domain }) {
			return fmt.Errorf("%s belongs to %s already", line.Domain, app)
		}
		state.Domains = append(state.Domains, line)
		return nil
	})
}

func (a *apps) removeDomain(app, domain string) (Domain, error) {
	var removed Domain
	err := a.change(app, func(state *App) error {
		i := slices.IndexFunc(state.Domains, func(line Domain) bool { return line.Domain == domain })
		if i < 0 {
			return fmt.Errorf("%s has no domain %s", app, domain)
		}
		removed = state.Domains[i]
		state.Domains = slices.Delete(state.Domains, i, i+1)
		return nil
	})
	return removed, err
}

func (a *apps) applyDomains(app string, undo func() error) (Result, error) {
	oldEnv, readErr := os.ReadFile(a.envFile(app))
	hadEnv := readErr == nil
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return Result{}, errors.Join(readErr, undo())
	}
	current := a.current(app)
	catalogApp := a.record(app, current).Catalog != ""
	rollback := func() error {
		var envErr error
		if catalogApp {
			envErr = a.restoreEnvFile(app, oldEnv, hadEnv)
		}
		return errors.Join(undo(), envErr)
	}
	if catalogApp {
		if err := a.catalogEnv(app, a.domains(app)); err != nil {
			return Result{}, errors.Join(err, rollback())
		}
	}
	if current > 0 {
		if err := a.markAppPending(app, "domains"); err != nil {
			return Result{}, errors.Join(err, rollback())
		}
	}
	return Result{App: app, Deploy: current}, nil
}

func (a *apps) markAppPending(app, kind string) error {
	return a.change(app, func(state *App) error {
		markPending(state, kind)
		return nil
	})
}

func (a *apps) findDomainOwner(domain string) (string, error) {
	names, err := a.readNames()
	if err != nil {
		return "", err
	}
	for _, app := range names {
		list, err := a.domainList(app)
		if err != nil {
			return "", err
		}
		if slices.ContainsFunc(list, func(line Domain) bool { return line.Domain == domain }) {
			return app, nil
		}
	}
	return "", nil
}

func (a *apps) domainOwner(domain string) string {
	owner, _ := a.findDomainOwner(domain)
	return owner
}

func (a *apps) services(app string) []string {
	body, _ := os.ReadFile(a.composeJSON(app))
	var config struct {
		Services map[string]json.RawMessage `json:"services"`
	}
	_ = json.Unmarshal(body, &config)
	return slices.Sorted(maps.Keys(config.Services))
}

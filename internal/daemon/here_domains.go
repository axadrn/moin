package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

func (a *apps) domainList(app string) []Domain {
	state, _ := a.load(app)
	return append([]Domain{}, state.Domains...)
}

func (a *apps) domains(app string) *protocol.Domains {
	domains := &protocol.Domains{Instant: "sslip.io", InstantIP: firstIPv4()}
	for _, line := range a.domainList(app) {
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

func DomainsHere(dir, app string) ([]Domain, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return nil, err
	}
	return a.domainList(app), nil
}

func AddDomainHere(_ context.Context, dir, app, domain, service string, _ io.Writer) (Result, error) {
	a := newApps(dir)
	if err := protocol.CheckName(app); err != nil {
		return Result{}, err
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	if !domainPattern.MatchString(domain) {
		return Result{}, fmt.Errorf("%q is not a domain name, like my-app.example.com", domain)
	}
	defer a.lock(app)()
	if err := a.mustHave(app); err != nil {
		return Result{}, err
	}
	if owner := a.domainOwner(domain); owner != "" {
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
	domain = strings.ToLower(strings.TrimSpace(domain))
	if !domainPattern.MatchString(domain) {
		return fmt.Errorf("%q is not a domain name, like my-app.example.com", domain)
	}
	owner := a.domainOwner(domain)
	if owner == app {
		return nil
	}
	if owner != "" {
		return fmt.Errorf("%s belongs to %s already", domain, owner)
	}
	return a.addDomain(app, Domain{Domain: domain})
}

func RemoveDomainHere(_ context.Context, dir, app, domain string, _ io.Writer) (Result, error) {
	a := newApps(dir)
	if err := protocol.CheckName(app); err != nil {
		return Result{}, err
	}
	defer a.lock(app)()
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
		for _, have := range state.Domains {
			if have.Domain == line.Domain {
				return fmt.Errorf("%s belongs to %s already", line.Domain, app)
			}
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
		_ = undo()
		return Result{}, readErr
	}
	catalogApp := a.record(app, a.current(app)).Catalog != ""
	if catalogApp {
		if err := a.catalogEnv(app, a.domains(app)); err != nil {
			_ = undo()
			a.restoreEnvFile(app, oldEnv, hadEnv)
			return Result{}, err
		}
	}
	if a.current(app) > 0 {
		err := a.change(app, func(state *App) error {
			markPending(state, "domains")
			return nil
		})
		if err != nil {
			_ = undo()
			if catalogApp {
				a.restoreEnvFile(app, oldEnv, hadEnv)
			}
			return Result{}, err
		}
	}
	return Result{App: app, Deploy: a.current(app)}, nil
}

func (a *apps) domainOwner(domain string) string {
	for _, app := range a.names() {
		for _, line := range a.domainList(app) {
			if line.Domain == domain {
				return app
			}
		}
	}
	return ""
}

func (a *apps) services(app string) []string {
	body, _ := os.ReadFile(a.composeJSON(app))
	var config struct {
		Services map[string]json.RawMessage `json:"services"`
	}
	_ = json.Unmarshal(body, &config)
	return slices.Sorted(maps.Keys(config.Services))
}

package daemon

import (
	"context"
	"encoding/json"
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

func AddDomainHere(ctx context.Context, dir, app, domain, service string, out io.Writer) (Result, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Result{}, err
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	if !domainPattern.MatchString(domain) {
		return Result{}, fmt.Errorf("%q is not a domain name, like my-app.example.com", domain)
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
	result, err := a.applyDomains(ctx, app, out, func() error {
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

func RemoveDomainHere(ctx context.Context, dir, app, domain string, out io.Writer) (Result, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Result{}, err
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	removed, err := a.removeDomain(app, domain)
	if err != nil {
		return Result{}, err
	}
	return a.applyDomains(ctx, app, out, func() error { return a.addDomain(app, removed) })
}

func (a *apps) addDomain(app string, line Domain) error {
	defer a.lock(app)()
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
	defer a.lock(app)()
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

func (a *apps) applyDomains(_ context.Context, app string, _ io.Writer, undo func() error) (Result, error) {
	oldEnv, _ := os.ReadFile(a.envFile(app))
	catalogApp := a.record(app, a.current(app)).Catalog != ""
	if catalogApp {
		if err := a.catalogEnv(app, a.domains(app)); err != nil {
			_ = undo()
			return Result{}, err
		}
	}
	if a.current(app) > 0 {
		if err := a.markPendingChange(app, "domains"); err != nil {
			_ = undo()
			if catalogApp {
				_ = writeWhole(a.envFile(app), oldEnv)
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

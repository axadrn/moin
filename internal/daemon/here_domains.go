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

// An app's domains live on the server in its app.json. Each is a domain,
// and the service it reaches, like api.example.com for api. Without a
// service it reaches the main one. Every deploy reads them; the instant
// address comes on top.

// Domain is one of the app's domains, and the service it reaches, "" for
// the main one.
type Domain struct {
	Domain  string `json:"domain"`
	Service string `json:"service,omitempty"`
}

// domainList are the app's domains, none when it has none.
func (a *apps) domainList(app string) []Domain {
	state, _ := a.load(app)
	return append([]Domain{}, state.Domains...)
}

// routing is what a deploy learns from the domains: the main service's
// domains, and the other services' by service.
func (a *apps) routing(app string) *protocol.Domains {
	routing := &protocol.Domains{Instant: "sslip.io", InstantIP: firstIPv4()}
	for _, line := range a.domainList(app) {
		if line.Service == "" {
			routing.Domains = append(routing.Domains, line.Domain)
			continue
		}
		if routing.Services == nil {
			routing.Services = map[string][]string{}
		}
		routing.Services[line.Service] = append(routing.Services[line.Service], line.Domain)
	}
	return routing
}

// DomainsHere lists the app's domains.
func DomainsHere(dir, app string) ([]Domain, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return nil, err
	}
	return a.domainList(app), nil
}

// AddDomainHere gives the app one more domain and starts it with it, without
// a build. The domain reaches service, "" for the main one. When that
// fails, the domain goes again.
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
		detected, _ := a.live(app)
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

// addDomainLine gives a catalog app a domain before it starts, unless it
// has it already.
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

// RemoveDomainHere takes a domain off the app and starts it without it.
// When that fails, the domain comes back.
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

// addDomain adds one domain to the app's app.json, under the app's lock,
// so a second `domains add` at the same time keeps both.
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

// removeDomain takes one domain off the app's app.json, under the app's
// lock, and says what it was.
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

// applyDomains starts the app with its domains as they are now. A
// catalog app's APP_URL and APP_DOMAIN follow its first domain while
// they are still its instant address. A failed deploy runs undo and puts
// the old env back, as the old release runs again.
func (a *apps) applyDomains(ctx context.Context, app string, out io.Writer, undo func() error) (Result, error) {
	oldEnv, _ := os.ReadFile(a.envFile(app))
	start := a.newStart(app)
	catalogApp := a.record(app, a.current(app)).Catalog != ""
	if catalogApp {
		if err := a.catalogEnv(app, start.Domains); err != nil {
			_ = undo()
			return Result{}, err
		}
	}
	result, err := a.deployHere(ctx, start, out)
	if err != nil {
		_ = undo()
		if catalogApp {
			_ = writeWhole(a.envFile(app), oldEnv)
		}
	}
	return result, err
}

// domainOwner is the app on this server that has domain, "" for none.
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

// services are the names of the services in the app's live compose file,
// sorted.
func (a *apps) services(app string) []string {
	body, _ := os.ReadFile(a.composeJSON(app))
	var config struct {
		Services map[string]json.RawMessage `json:"services"`
	}
	_ = json.Unmarshal(body, &config)
	return slices.Sorted(maps.Keys(config.Services))
}

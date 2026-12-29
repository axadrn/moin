package daemon

import (
	"slices"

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
	list, _ := a.domainList(app)
	return domainsFromList(list)
}

func DomainsOnServer(dir, app string) ([]Domain, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return nil, err
	}
	return a.domainList(app)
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

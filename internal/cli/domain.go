package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var domainsThing = Thing{Name: "domains", Does: "The domains of the apps", Actions: []Action{
	{Does: "The domains of the apps", Flags: []Flag{flagApp, flagServer, flagJSON}, Run: domains},
	{Name: "add", Args: "<domain>", Does: "Add one. The certificate follows by itself. --service api for another service", Flags: []Flag{
		{"service", "<service>", "the service it reaches, the main one when left out"},
		flagApp, flagServer,
	}, Run: addDomain},
	{Name: "rm", Args: "<domain>", Does: "Remove one", Flags: []Flag{flagApp, flagServer, flagYes}, Run: removeDomain},
}}

func domains(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	list := []appDomains{}
	err := eachApp(ctx, c, func(server, app string) error {
		var domains []daemon.Domain
		if err := sshJSON(ctx, server, []string{"domains", app}, nil, &domains); err != nil {
			return err
		}
		list = append(list, appDomains{Server: server, App: app, Domains: domains})
		return nil
	})
	if err != nil {
		return err
	}
	if c.JSON() {
		return printJSON(stdout, list)
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, noApps(c, "domains"))
	}
	for _, each := range list {
		fmt.Fprintln(stdout, terminal.Heading(each.App, " on "+each.Server))
		if len(each.Domains) == 0 {
			note(stdout, "No domains yet, only its instant address.")
		}
		for _, line := range each.Domains {
			if line.Service == "" {
				fmt.Fprintln(stdout, terminal.Item(line.Domain, ""))
				continue
			}
			fmt.Fprintln(stdout, terminal.Item(line.Domain, "to the service "+line.Service))
		}
	}
	if len(list) > 0 {
		hint(stdout, "Add one with", build.Name+" domains add <domain> "+listTarget(list[0].Server, list[0].App, len(list) > 1))
	}
	return nil
}

type appDomains struct {
	Server  string          `json:"server"`
	App     string          `json:"app"`
	Domains []daemon.Domain `json:"domains"`
}

func addDomain(ctx context.Context, c *Call) error {
	return changeDomain(ctx, c, "add")
}

func removeDomain(ctx context.Context, c *Call) error {
	return changeDomain(ctx, c, "rm")
}

func changeDomain(ctx context.Context, c *Call, verb string) error {
	stdout := c.Stdout
	service := c.Flag("service")
	app, rest, err := appFlags(ctx, c, 1)
	if err != nil {
		return err
	}
	var domain string
	on, ok := onTerminal(ctx)
	switch {
	case len(rest) == 1:
		domain = rest[0]
	case !ok:
		return c.wrong()
	default:
		if domain, err = on.input(ctx, "Domain, like "+app+".example.com:", ""); err != nil {
			return err
		}
		if domain == "" {
			return errors.New("no domain, nothing changed")
		}
	}
	if verb == "rm" {
		if err := confirm(ctx, c.Yes(), fmt.Sprintf("Take %s off %s? Visitors there get no answer.", domain, app)); err != nil {
			return err
		}
	}
	return onApp(ctx, c, app, func(server string) error {
		command := []string{"domains", verb, app, domain}
		if service != "" {
			command = append(command, service)
		}
		result, err := runRelease(ctx, server, command, nil, stdout, "starting "+app+" with its domains")
		if err != nil {
			return err
		}
		if verb == "rm" {
			done(stdout, "%s no longer answers on %s", app, domain)
			return nil
		}
		if service != "" {
			done(stdout, "%s answers on https://%s, its service %s", app, domain, service)
		} else {
			done(stdout, "%s answers on https://%s", app, domain)
		}
		note(stdout, dnsLine(domain, server, result.PublicAddresses))
		return nil
	})
}

func dnsLine(domain, server string, addresses []string) string {
	var records []string
	for _, address := range addresses {
		kind := "A"
		if strings.Contains(address, ":") {
			kind = "AAAA"
		}
		records = append(records, "an "+kind+" record to "+address)
	}
	if len(records) == 0 {
		records = []string{"an A record with its IP"}
	}
	return "Point the DNS of " + domain + " to " + server + ": " + strings.Join(records, " and ") + ". The certificate follows by itself."
}

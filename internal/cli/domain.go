package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var domainThing = Thing{Name: "domain", Does: "Manage custom domains for your apps", Actions: []Action{
	{Reads: true, Does: "List custom domains for your apps", Flags: []Flag{flagApp, flagServer, flagJSON}, Run: domains},
	{Name: "add", Args: "<domain>", Asks: []Ask{{"Which domain, like <app>.example.com?", ""}}, Needs: []string{"app", "server"}, Does: "Add a custom domain (HTTPS certificate is automatic; use --service for another service)", Flags: []Flag{
		{"service", "<service>", "compose service to route to (defaults to the main service)"},
		flagApp, flagServer,
	}, Run: changeDomain("add")},
	{Name: "rm", Args: "<domain>", Asks: []Ask{{"Which domain?", ""}}, Needs: []string{"app", "server"}, Confirm: "simple", Does: "Remove a custom domain", Flags: []Flag{flagApp, flagServer, flagYes}, Run: changeDomain("rm")},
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
		printAppDomains(stdout, each)
	}
	if len(list) > 0 {
		hint(stdout, "Add one with", build.Name+" domain add <domain> "+listTarget(list[0].Server, list[0].App, len(list) > 1))
	}
	return nil
}

func printAppDomains(stdout io.Writer, each appDomains) {
	fmt.Fprintln(stdout, terminal.Heading(each.App, " on "+each.Server))
	if len(each.Domains) == 0 {
		note(stdout, "No domains yet, only its instant address.")
		return
	}
	for _, line := range each.Domains {
		if line.Service == "" {
			fmt.Fprintln(stdout, terminal.Item(line.Domain, ""))
			continue
		}
		fmt.Fprintln(stdout, terminal.Item(line.Domain, "to the service "+line.Service))
	}
}

type appDomains struct {
	Server  string          `json:"server"`
	App     string          `json:"app"`
	Domains []daemon.Domain `json:"domains"`
}

func changeDomain(verb string) func(context.Context, *Call) error {
	return func(ctx context.Context, c *Call) error {
		app, domain := c.App(), c.Args[0]
		if verb == "rm" {
			if err := confirm(ctx, c.Yes(), fmt.Sprintf("Take %s off %s? Visitors there get no answer.", domain, app)); err != nil {
				return err
			}
		}
		return onApp(ctx, c, app, func(server string) error {
			return applyDomainChange(ctx, c.Stdout, verb, server, app, domain, c.Flag("service"))
		})
	}
}

func applyDomainChange(ctx context.Context, stdout io.Writer, verb, server, app, domain, service string) error {
	command := []string{"domains", verb, app, domain}
	if service != "" {
		command = append(command, service)
	}
	var result daemon.Result
	if err := sshJSON(ctx, server, command, nil, &result); err != nil {
		return err
	}
	if verb == "rm" {
		done(stdout, "Saved. %s will stop answering on %s", app, domain)
		hint(stdout, "Restart "+app+" to apply:", build.Name+" app restart --app "+app+" --server "+server)
		return nil
	}
	if service != "" {
		done(stdout, "Saved. %s will answer on https://%s (service %s)", app, domain, service)
	} else {
		done(stdout, "Saved. %s will answer on https://%s", app, domain)
	}
	note(stdout, dnsLine(domain, server, result.PublicAddresses))
	hint(stdout, "Restart "+app+" to apply:", build.Name+" app restart --app "+app+" --server "+server)
	return nil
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

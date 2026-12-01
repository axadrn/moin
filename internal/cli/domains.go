package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/style"
)

// domains is `moin domains`, the domains of every app, and `moin domains
// add|rm <domain>`, which start the app again with its new domains,
// without a build. --app and --server narrow the list.
func domains(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) > 0 && (args[0] == "add" || args[0] == "rm") {
		return changeDomain(ctx, args[0], args[1:], stdin, stdout)
	}
	flags := newFlags("domains", "domains [--app <app>] [--server <server>] [--json], or domains add|rm <domain> --app <app> --server <server>").withApp().withJSON()
	if err := flags.parse(args); err != nil {
		return err
	}
	list := []appDomains{}
	err := eachApp(ctx, flags, func(server, app string) error {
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
	if flags.json() {
		return printJSON(stdout, list)
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, "No apps yet, so no domains.")
	}
	for _, each := range list {
		fmt.Fprintln(stdout, style.Bold.Render(each.App)+style.Muted.Render(" on "+each.Server))
		if len(each.Domains) == 0 {
			fmt.Fprintln(stdout, "  "+style.Muted.Render("No domains yet, only its instant address."))
		}
		for _, line := range each.Domains {
			if line.Service == "" {
				fmt.Fprintln(stdout, "  "+line.Domain)
				continue
			}
			fmt.Fprintln(stdout, "  "+line.Domain+"  "+style.Muted.Render("to the service "+line.Service))
		}
	}
	if len(list) > 0 {
		hint(stdout, "Add one with", build.Name+" domains add "+list[0].App+".example.com --app "+list[0].App+" --server "+list[0].Server)
	}
	return nil
}

// appDomains is the domains of one app on one server, for `moin domains`.
type appDomains struct {
	Server  string          `json:"server"`
	App     string          `json:"app"`
	Domains []daemon.Domain `json:"domains"`
}

// changeDomain adds or removes one domain. Left out, it is asked on a
// terminal. --service sends a new domain to another service than the main
// one.
func changeDomain(ctx context.Context, verb string, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("domains "+verb, "domains "+verb+" <domain> --app <app> --server <server>").withApp()
	service := new(string)
	if verb == "add" {
		flags.usage += " [--service <service>]"
		service = flags.String("service", "", flags.does("service"))
	}
	if verb == "rm" {
		flags.usage += " [--yes]"
		flags.withYes()
	}
	if err := flags.parse(args); err != nil {
		return err
	}
	app, rest, err := appFlags(ctx, flags, 1)
	if err != nil {
		return err
	}
	var domain string
	switch {
	case len(rest) == 1:
		domain = rest[0]
	case !isTerminal(stdin):
		return flags.wrong()
	default:
		if domain, err = ask(stdin, stdout, "Domain, like "+app+".example.com:", ""); err != nil {
			return err
		}
		if domain == "" {
			return errors.New("no domain, nothing changed")
		}
	}
	if verb == "rm" {
		if err := confirm(stdin, stdout, flags.yes(), fmt.Sprintf("Take %s off %s? Visitors there get no answer.", domain, app)); err != nil {
			return err
		}
	}
	return onApp(ctx, flags, app, func(server string) error {
		command := []string{"domains", verb, app, domain}
		if *service != "" {
			command = append(command, *service)
		}
		result, err := runRelease(ctx, server, command, nil, stdout, "starting "+app+" with its domains")
		if err != nil {
			return err
		}
		if verb == "rm" {
			done(stdout, "%s no longer answers on %s", app, domain)
			return nil
		}
		if *service != "" {
			done(stdout, "%s answers on https://%s, its service %s", app, domain, *service)
		} else {
			done(stdout, "%s answers on https://%s", app, domain)
		}
		fmt.Fprintln(stdout, "  "+style.Muted.Render(dnsLine(domain, server, result.PublicAddresses)))
		return nil
	})
}

// dnsLine says where to point the DNS of a new domain: an A record to the
// server's IPv4 address, an AAAA record to its IPv6 one.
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

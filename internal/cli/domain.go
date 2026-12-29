package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var domainThing = Thing{Name: "domain", Does: "List custom domains for your apps", Actions: []Action{
	{Reads: true, Does: "List custom domains for your apps", Flags: []Flag{flagApp, flagServer, flagJSON}, Run: domains},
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
		hint(stdout, "Edit domains in "+manifestFileName()+" and run", build.Name+" app deploy")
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

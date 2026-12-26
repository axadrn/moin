package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var networkThing = Thing{Name: "network", Does: "Private networks connecting apps on a server", Actions: []Action{
	{Reads: true, Does: "List private networks and the apps connected to them", Flags: []Flag{flagServer, flagJSON}, Run: networks},
	{Name: "add", Args: "<name>", Asks: []Ask{{"Which network?", ""}}, Needs: []string{"app", "server"}, Does: "Connect an app to a private network so other apps there can reach it by name", Flags: []Flag{
		{"service", "<service>", "compose service to connect (defaults to the main service)"},
		flagApp, flagServer,
	}, Run: changeNetwork("add")},
	{Name: "rm", Args: "<name>", Asks: []Ask{{"Which network?", ""}}, Needs: []string{"app", "server"}, Confirm: "simple", Does: "Disconnect an app from a private network (removes it if it is the last app)", Flags: []Flag{
		{"service", "<service>", "compose service to disconnect (defaults to the main service)"},
		flagApp, flagServer, flagYes,
	}, Run: changeNetwork("rm")},
}}

func networks(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	list := []serverNetworks{}
	err := eachServer(ctx, c, []string{"networks"}, func(server string, networks []daemon.NetworkApps) {
		if networks == nil {
			networks = []daemon.NetworkApps{}
		}
		list = append(list, serverNetworks{Server: server, Networks: networks})
	})
	if err != nil {
		return err
	}
	if c.JSON() {
		return printJSON(stdout, list)
	}
	if len(list) == 0 {
		noServers(stdout)
		return nil
	}
	for _, each := range list {
		printServerNetworks(stdout, each)
	}
	hint(stdout, "Connect two apps with", build.Name+" network add <name> --app <app> --server "+listedServer(list[0].Server, len(list)))
	return nil
}

func printServerNetworks(stdout io.Writer, each serverNetworks) {
	fmt.Fprintln(stdout, terminal.Heading(each.Server, ""))
	if len(each.Networks) == 0 {
		note(stdout, "No networks. Each app is on its own.")
		return
	}
	for _, network := range each.Networks {
		fmt.Fprintln(stdout, terminal.Item(network.Name, ""))
		for _, app := range network.Apps {
			fmt.Fprintln(stdout, "  "+terminal.Item(app.Answers, app.App+", service "+app.Service))
		}
	}
}

type serverNetworks struct {
	Server   string               `json:"server"`
	Networks []daemon.NetworkApps `json:"networks"`
}

func changeNetwork(verb string) func(context.Context, *Call) error {
	return func(ctx context.Context, c *Call) error {
		app, name := c.App(), c.Args[0]
		return onApp(ctx, c, app, func(server string) error {
			return applyNetworkChange(ctx, c, verb, server, app, name, c.Flag("service"))
		})
	}
}

func applyNetworkChange(ctx context.Context, c *Call, verb, server, app, name, service string) error {
	if verb == "rm" {
		if err := confirmNetworkRm(ctx, c, server, app, name); err != nil {
			return err
		}
	}
	command := []string{"networks", verb, app, name}
	if service != "" {
		command = append(command, service)
	}
	var change daemon.NetworkChange
	if err := sshJSON(ctx, server, command, nil, &change); err != nil {
		return err
	}
	if change.Made {
		done(c.Stdout, "Made the network %s on %s", name, server)
	}
	if verb == "add" {
		done(c.Stdout, "%s is on %s, its service %s. The apps there reach it as %s", app, name, change.Service, change.Answers)
	} else {
		done(c.Stdout, "%s is off %s, its service %s", app, name, change.Service)
	}
	if change.Stopped {
		note(c.Stdout, app+" is stopped. The change holds when it starts.")
	}
	if change.Gone {
		done(c.Stdout, "Removed the network %s: no app is on it", name)
	}
	return nil
}

func confirmNetworkRm(ctx context.Context, c *Call, server, app, name string) error {
	if c.Yes() {
		return nil
	}
	list, err := networksOf(ctx, server)
	if err != nil {
		return err
	}
	if !lastOn(list, app, name) {
		return nil
	}
	question := fmt.Sprintf("%s is the last app on %s. Take it off and remove the network %s?", app, name, name)
	return confirm(ctx, false, question)
}

func networksOf(ctx context.Context, server string) ([]daemon.NetworkApps, error) {
	var list []daemon.NetworkApps
	if err := sshJSON(ctx, server, []string{"networks"}, nil, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func lastOn(list []daemon.NetworkApps, app, name string) bool {
	for _, network := range list {
		if network.Name == name {
			return len(network.Apps) == 1 && network.Apps[0].App == app
		}
	}
	return false
}

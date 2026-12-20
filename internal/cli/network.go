package cli

import (
	"context"
	"fmt"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var networkThing = Thing{Name: "network", Does: "The networks that connect apps on a server", Actions: []Action{
	{Reads: true, Does: "The networks that connect apps on a server", Flags: []Flag{flagServer, flagJSON}, Run: networks},
	{Name: "add", Args: "<name>", Asks: []Ask{{"Which network?", ""}}, Needs: []string{"app", "server"}, Does: "Put the app on one. The apps there reach it by its name", Flags: []Flag{
		{"service", "<service>", "the service on it, the main one when left out"},
		flagApp, flagServer,
	}, Run: addNetwork},
	{Name: "rm", Args: "<name>", Asks: []Ask{{"Which network?", ""}}, Needs: []string{"app", "server"}, Does: "Take the app off one. For the last app it asks first: the network goes", Flags: []Flag{
		{"service", "<service>", "the service on it, the main one when left out"},
		flagApp, flagServer, flagYes,
	}, Run: removeNetwork},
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
		fmt.Fprintln(stdout, terminal.Heading(each.Server, ""))
		if len(each.Networks) == 0 {
			note(stdout, "No networks. Each app is on its own.")
		}
		for _, network := range each.Networks {
			fmt.Fprintln(stdout, terminal.Item(network.Name, ""))
			for _, app := range network.Apps {
				fmt.Fprintln(stdout, "  "+terminal.Item(app.Answers, app.App+", service "+app.Service))
			}
		}
	}
	hint(stdout, "Connect two apps with", build.Name+" network add <name> --app <app> --server "+listedServer(list[0].Server, len(list)))
	return nil
}

type serverNetworks struct {
	Server   string               `json:"server"`
	Networks []daemon.NetworkApps `json:"networks"`
}

func addNetwork(ctx context.Context, c *Call) error {
	return changeNetwork(ctx, c, "add")
}

func removeNetwork(ctx context.Context, c *Call) error {
	return changeNetwork(ctx, c, "rm")
}

func changeNetwork(ctx context.Context, c *Call, verb string) error {
	stdout := c.Stdout
	service := c.Flag("service")
	app, name := c.App(), c.Args[0]
	return onApp(ctx, c, app, func(server string) error {
		if verb == "rm" && lastOn(networksOf(ctx, server), app, name) {
			if err := confirm(ctx, c.Yes(), fmt.Sprintf("%s is the last app on %s. Take it off and remove the network %s?", app, name, name)); err != nil {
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
			done(stdout, "Made the network %s on %s", name, server)
		}
		if verb == "add" {
			done(stdout, "%s is on %s, its service %s. The apps there reach it as %s", app, name, change.Service, change.Answers)
		} else {
			done(stdout, "%s is off %s, its service %s", app, name, change.Service)
		}
		if change.Stopped {
			note(stdout, app+" is stopped. The change holds when it starts.")
		}
		if change.Gone {
			done(stdout, "Removed the network %s: no app is on it", name)
		}
		return nil
	})
}

func networksOf(ctx context.Context, server string) []daemon.NetworkApps {
	var list []daemon.NetworkApps
	_ = quietJSON(ctx, server, []string{"networks"}, &list)
	return list
}

func lastOn(list []daemon.NetworkApps, app, name string) bool {
	for _, network := range list {
		if network.Name == name {
			return len(network.Apps) == 1 && network.Apps[0].App == app
		}
	}
	return false
}

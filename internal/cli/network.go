package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

func networks(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) > 0 && (args[0] == "add" || args[0] == "rm") {
		return changeNetwork(ctx, args[0], args[1:], stdin, stdout)
	}
	flags := newFlags("networks", "networks [--server <server>] [--json], or networks add|rm <name> --app <app> --server <server> [--service <service>]").withServer().withJSON()
	if err := flags.parse(args); err != nil {
		return err
	}
	list := []serverNetworks{}
	err := eachServer(ctx, flags, []string{"networks"}, func(server string, networks []daemon.NetworkApps) {
		if networks == nil {
			networks = []daemon.NetworkApps{}
		}
		list = append(list, serverNetworks{Server: server, Networks: networks})
	})
	if err != nil {
		return err
	}
	if flags.json() {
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
	hint(stdout, "Connect two apps with", build.Name+" networks add <name> --app <app> --server "+listedServer(list[0].Server, len(list)))
	return nil
}

type serverNetworks struct {
	Server   string               `json:"server"`
	Networks []daemon.NetworkApps `json:"networks"`
}

func changeNetwork(ctx context.Context, verb string, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("networks "+verb, "networks "+verb+" <name> --app <app> --server <server> [--service <service>]").withApp()
	service := flags.String("service", "", flags.does("service"))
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
	if len(rest) != 1 {
		return flags.wrong()
	}
	name := rest[0]
	return onApp(ctx, flags, app, func(server string) error {
		if verb == "rm" && lastOn(networksOf(ctx, server), app, name) {
			if err := confirm(ctx, flags.yes(), fmt.Sprintf("%s is the last app on %s. Take it off and remove the network %s?", app, name, name)); err != nil {
				return err
			}
		}
		command := []string{"networks", verb, app, name}
		if *service != "" {
			command = append(command, *service)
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

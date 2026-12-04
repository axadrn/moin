package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/style"
)

// networks is `moin networks`, the networks of each server with their
// apps, and `moin networks add|rm <name>`, which start the app again on
// its networks, without a build. --server narrows the list.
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
			// JSON says [] for none, never null.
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
		fmt.Fprintln(stdout, "No servers yet.")
		hint(stdout, "Add one:", build.Name+" servers add <user@host>")
		return nil
	}
	for _, each := range list {
		fmt.Fprintln(stdout, style.Bold.Render(each.Server))
		if len(each.Networks) == 0 {
			fmt.Fprintln(stdout, "  "+style.Muted.Render("No networks. Each app is on its own."))
		}
		for _, network := range each.Networks {
			fmt.Fprintln(stdout, "  "+network.Name)
			for _, app := range network.Apps {
				fmt.Fprintln(stdout, "    "+app.Answers+"  "+style.Muted.Render(app.App+", service "+app.Service))
			}
		}
	}
	hint(stdout, "Connect two apps with", build.Name+" networks add <name> --app <app> --server "+listedServer(list[0].Server, len(list)))
	return nil
}

// serverNetworks is the networks of one server, for `moin networks`.
type serverNetworks struct {
	Server   string               `json:"server"`
	Networks []daemon.NetworkApps `json:"networks"`
}

// changeNetwork puts a service of an app on a network, or takes it off,
// right away, without a restart. Without --service it is the main one. It
// says which service it was, and when moin made the network or removed
// it. Taking the last app off removes the network, so that asks first.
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
			if err := confirm(stdin, stdout, flags.yes(), fmt.Sprintf("%s is the last app on %s. Take it off and remove the network %s?", app, name, name)); err != nil {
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
			fmt.Fprintln(stdout, "  "+style.Muted.Render(app+" is stopped. The change holds when it starts."))
		}
		if change.Gone {
			done(stdout, "Removed the network %s: no app is on it", name)
		}
		return nil
	})
}

// networksOf are the networks of a server, none when it does not answer.
func networksOf(ctx context.Context, server string) []daemon.NetworkApps {
	var list []daemon.NetworkApps
	_ = quietJSON(ctx, server, []string{"networks"}, &list)
	return list
}

// lastOn reports whether the app is all there is on a network.
func lastOn(list []daemon.NetworkApps, app, name string) bool {
	for _, network := range list {
		if network.Name == name {
			return len(network.Apps) == 1 && network.Apps[0].App == app
		}
	}
	return false
}

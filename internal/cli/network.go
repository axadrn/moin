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
	hint(stdout, "Edit networks in "+manifestFileName()+" and run", build.Name+" app deploy")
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

func networksOf(ctx context.Context, server string) ([]daemon.NetworkApps, error) {
	var list []daemon.NetworkApps
	if err := sshJSON(ctx, server, []string{"networks"}, nil, &list); err != nil {
		return nil, err
	}
	return list, nil
}

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var registryThing = Thing{Name: "registry", Does: "Container registry logins for private images", Actions: []Action{
	{Reads: true, Does: "List container registries each server is logged into", Flags: []Flag{flagServer, flagJSON}, Run: registry},
	{Name: "add", Args: "<registry> <user>", Asks: []Ask{{"Which registry?", "ghcr.io"}, {"Which user at the registry?", ""}}, Needs: []string{"server"}, Does: "Log a server into a container registry (token is asked or read from stdin)", Flags: []Flag{flagServer}, Run: setRegistry},
	{Name: "rm", Args: "<registry>", Asks: []Ask{{"Which registry?", ""}}, Needs: []string{"server"}, Confirm: "simple", Does: "Log a server out of a container registry", Flags: []Flag{flagServer, flagYes}, Run: removeRegistry},
}}

func registry(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	list := []serverRegistries{}
	err := eachServer(ctx, c, []string{"registry"}, func(server string, registries []daemon.Registry) {
		if registries == nil {
			registries = []daemon.Registry{}
		}
		list = append(list, serverRegistries{Server: server, Registries: registries})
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
		if len(each.Registries) == 0 {
			note(stdout, "Logged in to no registry. It pulls public images only.")
		}
		for _, login := range each.Registries {
			fmt.Fprintln(stdout, terminal.Item(login.Registry, "as "+login.User))
		}
	}
	hint(stdout, "Log one in with", build.Name+" registry add ghcr.io <user> --server "+listedServer(list[0].Server, len(list)))
	return nil
}

type serverRegistries struct {
	Server     string            `json:"server"`
	Registries []daemon.Registry `json:"registries"`
}

func setRegistry(ctx context.Context, c *Call) error {
	stdin, stdout := c.Stdin, c.Stdout
	server := c.Server()
	login := daemon.Registry{Registry: c.Args[0], User: c.Args[1]}
	token, err := readSecret(ctx, stdin, "Token of "+login.User+" at "+login.Registry+":")
	if err != nil {
		return err
	}
	if token == "" {
		return errors.New("no token, nothing changed. Type it when asked, or pipe it in")
	}
	login.Token = token
	if err := sendJSON(ctx, server, login, "registry", "set"); err != nil {
		return err
	}
	done(stdout, "%s pulls from %s as %s now", server, login.Registry, login.User)
	note(stdout, "The token is on "+server+" only, in root's Docker config.")
	return nil
}

func removeRegistry(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	server, name := c.Server(), c.Args[0]
	if err := confirm(ctx, c.Yes(), fmt.Sprintf("Log %s out of %s? It can no longer pull private images from it.", server, name)); err != nil {
		return err
	}
	if _, err := sshOutput(ctx, server, onServerLine("registry", "rm", name), nil); err != nil {
		return err
	}
	done(stdout, "%s is logged out of %s", server, name)
	return nil
}

func onServerRegistry(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	switch {
	case len(args) == 0:
		list, err := daemon.RegistriesOnServer()
		return respond(stdout, list, err)
	case len(args) == 1 && args[0] == "set":
		var login daemon.Registry
		if err := json.NewDecoder(io.LimitReader(stdin, 64<<10)).Decode(&login); err != nil {
			return fmt.Errorf("read the login: %w", err)
		}
		return daemon.SetRegistryOnServer(ctx, login)
	case len(args) == 2 && args[0] == "rm":
		return daemon.RemoveRegistryOnServer(ctx, args[1])
	}
	return usageError("usage: on-server registry [set | rm <registry>]")
}

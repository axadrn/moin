package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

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

func bringImage(ctx context.Context, server, image string, stdout io.Writer) error {
	pull := func() error {
		why, err := pullImage(ctx, server, image)
		if why != "" {
			return fmt.Errorf("the image %s is in no registry %s can pull from, and not on this computer. Docker said: %s. A private registry needs a login: `%s registry add <registry> <user> --server %s`", image, server, why, build.Name, server)
		}
		return err
	}
	here, err := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", daemon.RepoDigests, "--", image).Output()
	if err != nil {
		return task(stdout, "pulling image "+image+" on "+server, pull)
	}
	var remote daemon.Digest
	err = task(stdout, "asking the registry for image "+image, func() error {
		return sshJSON(ctx, server, []string{"registry", "digest", image}, nil, &remote)
	})
	if err != nil {
		return err
	}
	if daemon.InDigests(string(here), remote.Digest) {
		return task(stdout, "pulling image "+image+" on "+server, pull)
	}
	return task(stdout, "sending image "+image, func() error {
		return sendImage(ctx, server, image)
	})
}

func pullImage(ctx context.Context, server, image string) (why string, err error) {
	var said bytes.Buffer
	var pulled daemon.Pulled
	err = sshAnswer(ctx, server, []string{"registry", "pull", image}, nil, &said, &pulled)
	var refused exitCode
	if !errors.As(err, &refused) {
		return "", err
	}
	why = strings.TrimSpace(strings.TrimPrefix(strings.Join(strings.Fields(said.String()), " "), terminal.SymbolFailed))
	return cmp.Or(strings.TrimSuffix(why, "."), err.Error()), nil
}

func startFollowImage(ctx context.Context, server, app, image string, stdout io.Writer) error {
	body, _ := json.Marshal(map[string]string{"image": image})
	var f daemon.Follow
	if err := sshJSON(ctx, server, []string{"follow", "set", app}, bytes.NewReader(body), &f); err != nil {
		return err
	}
	var check struct {
		Head string `json:"head"`
	}
	err := sshJSON(ctx, server, []string{"follow", "check", app}, nil, &check)
	if err != nil {
		var said exitCode
		if !errors.As(err, &said) {
			printError(stdout, err)
		}
		hint(stdout, server+" tries again every minute, and alerts once while it cannot pull it. A private registry needs a login:", build.Name+" registry add <registry> <user> --server "+server)
		return errReported
	}
	id := strings.TrimPrefix(check.Head, "sha256:")
	done(stdout, "%s follows %s. It deploys %s within a minute, then each new image under that tag", app, image, id[:min(len(id), 12)])
	note(stdout, "Whoever can push to "+image+" deploys to "+server+". A deploy that fails alerts.")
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
	case len(args) == 2 && args[0] == "pull":
		pulled, err := daemon.PullOnServer(ctx, args[1])
		return respond(stdout, pulled, err)
	case len(args) == 2 && args[0] == "digest":
		digest, err := daemon.DigestOnServer(ctx, args[1])
		return respond(stdout, digest, err)
	}
	return usageError("usage: on-server registry [set | rm <registry> | pull <image> | digest <image>]")
}

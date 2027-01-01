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

var gitThing = Thing{Name: "git", Does: "Read-only git host tokens for private followed repos", Actions: []Action{
	{Reads: true, Does: "List the git hosts each server has a token for", Flags: []Flag{flagServer, flagJSON}, Run: gitList},
	{Name: "add", Args: "<host>", Asks: []Ask{{"Which git host?", "github.com"}}, Needs: []string{"server"}, Does: "Save a read-only token for a git host on a server (token is asked or read from stdin)", Flags: []Flag{flagServer}, Run: setGitHost},
	{Name: "rm", Args: "<host>", Asks: []Ask{{"Which git host?", ""}}, Needs: []string{"server"}, Confirm: "simple", Does: "Remove a git host token from a server", Flags: []Flag{flagServer, flagYes}, Run: removeGitHost},
}}

type serverGit struct {
	Server string           `json:"server"`
	Hosts  []daemon.GitHost `json:"hosts"`
}

func gitList(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	list := []serverGit{}
	err := eachServer(ctx, c, []string{"git"}, func(server string, hosts []daemon.GitHost) {
		if hosts == nil {
			hosts = []daemon.GitHost{}
		}
		list = append(list, serverGit{Server: server, Hosts: hosts})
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
		if len(each.Hosts) == 0 {
			note(stdout, "No git host tokens. Public repos need none.")
		}
		for _, entry := range each.Hosts {
			fmt.Fprintln(stdout, terminal.Item(entry.Host, "read-only token"))
		}
	}
	hint(stdout, "Add one with", build.Name+" git add github.com --server "+listedServer(list[0].Server, len(list)))
	return nil
}

func setGitHost(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	host := c.Args[0]
	if err := daemon.CheckGitHost(host); err != nil {
		return err
	}
	token, err := readSecret(ctx, c.Stdin, "Read-only token for "+host+":")
	if err != nil {
		return err
	}
	if token == "" {
		return errors.New("no token, nothing changed. Type it when asked, or pipe it in")
	}
	if err := sendJSON(ctx, c.Server(), daemon.GitCredential{Host: host, Token: token}, "git", "set"); err != nil {
		return err
	}
	done(stdout, "%s can read private repos on %s now", c.Server(), host)
	note(stdout, "The token is on "+c.Server()+" only, in root's config.")
	return nil
}

func removeGitHost(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	server, host := c.Server(), c.Args[0]
	if err := daemon.CheckGitHost(host); err != nil {
		return err
	}
	if err := confirm(ctx, c.Yes(), fmt.Sprintf("Remove the git token for %s from %s? Private repos there stop deploying.", host, server)); err != nil {
		return err
	}
	if _, err := sshOutput(ctx, server, onServerLine("git", "rm", host), nil); err != nil {
		return err
	}
	done(stdout, "%s has no token for %s now", server, host)
	return nil
}

func onServerGit(args []string, stdin io.Reader, stdout io.Writer) error {
	switch {
	case len(args) == 0:
		list, err := daemon.GitHostsOnServer()
		return respond(stdout, list, err)
	case len(args) == 1 && args[0] == "set":
		var login daemon.GitCredential
		if err := json.NewDecoder(io.LimitReader(stdin, 64<<10)).Decode(&login); err != nil {
			return fmt.Errorf("read the token: %w", err)
		}
		return daemon.SetGitHostOnServer(login.Host, login.Token)
	case len(args) == 2 && args[0] == "rm":
		return daemon.RemoveGitHostOnServer(args[1])
	}
	return usageError("usage: on-server git [set | rm <host>]")
}

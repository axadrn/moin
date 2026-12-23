package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var passwordThing = Thing{Name: "password", Does: "A password in front of an app", Actions: []Action{
	{Reads: true, Does: "Which apps ask visitors for a password, and the user", Flags: []Flag{flagApp, flagServer, flagJSON}, Run: password},
	{Name: "set", Needs: []string{"app", "server"}, Does: "Ask every visitor for a password. It is asked or read from stdin", Flags: []Flag{
		{"user", "<name>", "the user visitors type with the password; default " + daemon.PasswordUser},
		flagApp, flagServer,
	}, Run: passwordSet},
	{Name: "rm", Needs: []string{"app", "server"}, Confirm: "simple", Does: "Let everyone in again", Flags: []Flag{flagApp, flagServer, flagYes}, Run: passwordRm},
}}

func password(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	list := []appPassword{}
	err := eachApp(ctx, c, func(server, app string) error {
		var answer struct {
			User string `json:"user"`
		}
		if err := sshJSON(ctx, server, []string{"password", "show", app}, nil, &answer); err != nil {
			return err
		}
		list = append(list, appPassword{Server: server, App: app, Password: answer.User != "", User: answer.User})
		return nil
	})
	if err != nil {
		return err
	}
	if c.JSON() {
		return printJSON(stdout, list)
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, noApps(c, "passwords"))
	}
	for _, each := range list {
		fmt.Fprintln(stdout, terminal.Heading(each.App, " on "+each.Server))
		if each.Password {
			fmt.Fprintln(stdout, "  asks every visitor for a password. The user is "+each.User)
		} else {
			note(stdout, "No password. Everyone gets in.")
		}
	}
	if len(list) > 0 {
		hint(stdout, "Ask for one with", build.Name+" password set "+listTarget(list[0].Server, list[0].App, len(list) > 1))
	}
	return nil
}

type appPassword struct {
	Server   string `json:"server"`
	App      string `json:"app"`
	Password bool   `json:"password"`
	User     string `json:"user,omitempty"`
}

func passwordSet(ctx context.Context, c *Call) error {
	stdin, stdout := c.Stdin, c.Stdout
	user := cmp.Or(c.Flag("user"), daemon.PasswordUser)
	app := c.App()
	secret, err := readPassword(ctx, stdin, app)
	if err != nil {
		return err
	}
	return onApp(ctx, c, app, func(server string) error {
		var result daemon.Result
		if err := sshJSON(ctx, server, []string{"password", "set", app, "--user", user}, strings.NewReader(secret), &result); err != nil {
			return err
		}
		done(stdout, "Saved. %s will ask every visitor for a password. The user is %s", app, user)
		note(stdout, "Webhooks and API clients of "+app+" need it too, like https://"+user+":<password>@"+app+".example.com.")
		hint(stdout, "Restart "+app+" to apply:", build.Name+" app restart --app "+app+" --server "+server)
		return nil
	})
}

func passwordRm(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	app := c.App()
	if err := confirm(ctx, c.Yes(), fmt.Sprintf("Let everyone into %s on %s, without a password?", app, c.Server())); err != nil {
		return err
	}
	return onApp(ctx, c, app, func(server string) error {
		var result daemon.Result
		if err := sshJSON(ctx, server, []string{"password", "rm", app}, nil, &result); err != nil {
			return err
		}
		done(stdout, "Saved. %s will let everyone in again", app)
		hint(stdout, "Restart "+app+" to apply:", build.Name+" app restart --app "+app+" --server "+server)
		return nil
	})
}

func readPassword(ctx context.Context, stdin io.Reader, app string) (string, error) {
	if _, asks := onTerminal(ctx); !asks && !isTerminal(stdin) {
		body, err := io.ReadAll(io.LimitReader(stdin, 4<<10))
		secret := strings.TrimRight(string(body), "\r\n")
		if err == nil && secret == "" {
			err = fmt.Errorf("no password. Type it when %s asks, or pipe it in: `echo \"$PASSWORD\" | %s password set --app <app> --server <server>`", build.Name, build.Name)
		}
		return secret, err
	}
	var typed [2]string
	for index, question := range []string{"Password for " + app + ":", "Once more:"} {
		secret, err := readSecret(ctx, stdin, question)
		if err != nil {
			return "", err
		}
		typed[index] = secret
	}
	switch {
	case typed[0] == "":
		return "", errors.New("no password, nothing changed")
	case typed[0] != typed[1]:
		return "", errors.New("the two are not the same, nothing changed")
	}
	return typed[0], nil
}

func herePassword(ctx context.Context, dir string, args []string, stdin io.Reader, stdout io.Writer) error {
	switch {
	case len(args) == 2 && args[0] == "show":
		user, err := daemon.PasswordUserHere(dir, args[1])
		return respond(stdout, map[string]string{"user": user}, err)
	case len(args) >= 2 && args[0] == "set":
		flags := newHereFlags("here password set", "here password set <app> [--user name]")
		user := flags.String("user", "", "the user")
		app, err := hereApp(flags, args[1:])
		if err != nil {
			return err
		}
		secret, err := io.ReadAll(io.LimitReader(stdin, 4<<10))
		if err != nil {
			return err
		}
		value, err := daemon.SetPasswordHere(ctx, dir, app, *user, strings.TrimRight(string(secret), "\r\n"), os.Stderr)
		return respond(stdout, value, err)
	case len(args) == 2 && args[0] == "rm":
		app, err := hereApp(newHereFlags("here password rm", "here password rm <app>"), args[1:])
		if err != nil {
			return err
		}
		value, err := daemon.RemovePasswordHere(ctx, dir, app, os.Stderr)
		return respond(stdout, value, err)
	}
	return usageError("usage: here password show|set|rm <app>")
}

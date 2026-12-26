package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var passwordThing = Thing{Name: "password", Does: "Ask visitors for a password", Actions: []Action{
	{Reads: true, Does: "Show which apps require a password and their username", Flags: []Flag{flagApp, flagServer, flagJSON}, Run: password},
	{Name: "set", Needs: []string{"app", "server"}, Does: "Require a password to visit the app (prompted or read from stdin)", Flags: []Flag{
		{"user", "<name>", "username visitors enter with the password (default " + daemon.PasswordUser + ")"},
		flagApp, flagServer,
	}, Run: passwordSet},
	{Name: "rm", Needs: []string{"app", "server"}, Confirm: "simple", Does: "Remove password protection so anyone can visit", Flags: []Flag{flagApp, flagServer, flagYes}, Run: passwordRm},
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
	user := c.Flag("user")
	app := c.App()
	secret, err := readPassword(ctx, stdin, app)
	if err != nil {
		return err
	}
	args := []string{"password", "set", app}
	if c.given("user") {
		args = append(args, "--user", user)
	}
	return onApp(ctx, c, app, func(server string) error {
		var result daemon.PasswordResult
		if err := sshJSON(ctx, server, args, strings.NewReader(secret), &result); err != nil {
			return err
		}
		savedUser := cmp.Or(result.User, user, daemon.PasswordUser)
		done(stdout, "Saved. %s will ask every visitor for a password. The user is %s", app, savedUser)
		note(stdout, "Webhooks and API clients of "+app+" need it too, like https://"+savedUser+":<password>@"+app+".example.com.")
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
		body, err := io.ReadAll(io.LimitReader(stdin, 4<<10+1))
		if err != nil {
			return "", err
		}
		if len(body) > 4<<10 {
			return "", errors.New("password is too long (more than 4 KB), nothing changed")
		}
		secret := strings.TrimRight(string(body), "\r\n")
		if secret == "" {
			return "", fmt.Errorf("no password. Type it when %s asks, or pipe it in: `echo \"$PASSWORD\" | %s password set --app <app> --server <server>`", build.Name, build.Name)
		}
		return secret, nil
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

func onServerPassword(dir string, args []string, stdin io.Reader, stdout io.Writer) error {
	switch {
	case len(args) == 2 && args[0] == "show":
		user, err := daemon.PasswordUserOnServer(dir, args[1])
		return respond(stdout, map[string]string{"user": user}, err)
	case len(args) >= 2 && args[0] == "set":
		flags := newOnServerFlags("on-server password set", "on-server password set <app> [--user name]")
		user := flags.String("user", "", "the user")
		app, err := onServerApp(flags, args[1:])
		if err != nil {
			return err
		}
		secret, err := io.ReadAll(io.LimitReader(stdin, 4<<10+1))
		if err != nil {
			return err
		}
		if len(secret) > 4<<10 {
			return errors.New("password is too long (more than 4 KB), nothing changed")
		}
		value, err := daemon.SetPasswordOnServer(dir, app, *user, strings.TrimRight(string(secret), "\r\n"))
		return respond(stdout, value, err)
	case len(args) == 2 && args[0] == "rm":
		app, err := onServerApp(newOnServerFlags("on-server password rm", "on-server password rm <app>"), args[1:])
		if err != nil {
			return err
		}
		value, err := daemon.RemovePasswordOnServer(dir, app)
		return respond(stdout, value, err)
	}
	return usageError("usage: on-server password show|set|rm <app>")
}

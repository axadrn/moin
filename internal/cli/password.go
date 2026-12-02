package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/style"
)

// password is `moin password`, which apps ask every visitor for a user
// and a password, and the user: never the password. `moin password set`
// makes an app ask, on every address, `moin password rm` lets everyone
// in again. Both start the app again, without a build. The password is
// typed at a hidden prompt or comes on stdin, never on the command line.
func password(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	switch verb, rest := verbOf(args, "app", "server", "user"); verb {
	case "set":
		return passwordSet(ctx, rest, stdin, stdout)
	case "rm":
		return passwordRm(ctx, rest, stdin, stdout)
	case "off":
		return fmt.Errorf("%s password off does not exist. Let everyone in again: `%s password rm --app <app> --server <server>`", build.Name, build.Name)
	}
	if hasFlag(args, "user") {
		return fmt.Errorf("%s password only shows the password's user now. Set one: `%s password set --app <app> --server <server> --user <name>`", build.Name, build.Name)
	}
	flags := newFlags("password", "password [--app <app>] [--server <server>] [--json], or password set|rm --app <app> --server <server>").withApp().withJSON()
	if err := flags.parse(args); err != nil {
		return err
	}
	list := []appPassword{}
	err := eachApp(ctx, flags, func(server, app string) error {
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
	if flags.json() {
		return printJSON(stdout, list)
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, noApps(flags, "passwords"))
	}
	for _, each := range list {
		fmt.Fprintln(stdout, style.Bold.Render(each.App)+style.Muted.Render(" on "+each.Server))
		if each.Password {
			fmt.Fprintln(stdout, "  asks every visitor for a password. The user is "+each.User)
		} else {
			fmt.Fprintln(stdout, "  "+style.Muted.Render("No password. Everyone gets in."))
		}
	}
	if len(list) > 0 {
		hint(stdout, "Ask for one with", build.Name+" password set "+listTarget(list[0].Server, list[0].App, len(list) > 1))
	}
	return nil
}

// appPassword is whether one app on one server asks for a password, and
// its user, for `moin password`.
type appPassword struct {
	Server   string `json:"server"`
	App      string `json:"app"`
	Password bool   `json:"password"`
	User     string `json:"user,omitempty"`
}

// passwordSet is `moin password set`: every visitor needs the user and
// the password, which is asked twice without showing it, or read from
// stdin.
func passwordSet(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("password set", "password set --app <app> --server <server> [--user <name>]").withApp()
	user := flags.String("user", daemon.PasswordUser, flags.does("user"))
	if err := flags.parse(args); err != nil {
		return err
	}
	app, _, err := appFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	secret, err := readPassword(stdin, stdout, app)
	if err != nil {
		return err
	}
	return onApp(ctx, flags, app, func(server string) error {
		if _, err := runRelease(ctx, server, []string{"password", "set", app, "--user", *user}, strings.NewReader(secret), stdout, "starting "+app+" with its password"); err != nil {
			return err
		}
		done(stdout, "%s asks every visitor for a password now. The user is %s", app, *user)
		fmt.Fprintln(stdout, "  "+style.Muted.Render("Webhooks and API clients of "+app+" need it too, like https://"+*user+":<password>@"+app+".example.com."))
		hint(stdout, "Let everyone in again with", build.Name+" password rm --app "+app+" --server "+server)
		return nil
	})
}

// passwordRm is `moin password rm`: everyone gets in again, after a
// question.
func passwordRm(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("password rm", "password rm --app <app> --server <server> [--yes]").withApp().withYes()
	if err := flags.parse(args); err != nil {
		return err
	}
	app, _, err := appFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	if err := confirm(stdin, stdout, flags.yes(), fmt.Sprintf("Let everyone into %s on %s, without a password?", app, flags.serverNamed())); err != nil {
		return err
	}
	return onApp(ctx, flags, app, func(server string) error {
		if _, err := runRelease(ctx, server, []string{"password", "rm", app}, nil, stdout, "starting "+app+" without its password"); err != nil {
			return err
		}
		done(stdout, "%s lets everyone in again", app)
		return nil
	})
}

// readPassword asks for the app's new password twice without showing it,
// or reads all of stdin, without the line break at its end.
func readPassword(stdin io.Reader, stdout io.Writer, app string) (string, error) {
	if !isTerminal(stdin) {
		body, err := io.ReadAll(io.LimitReader(stdin, 4<<10))
		secret := strings.TrimRight(string(body), "\r\n")
		if err == nil && secret == "" {
			err = fmt.Errorf("no password. Type it when %s asks, or pipe it in: `echo \"$PASSWORD\" | %s password set --app <app> --server <server>`", build.Name, build.Name)
		}
		return secret, err
	}
	var typed [2]string
	for index, question := range []string{"Password for " + app + ":", "Once more:"} {
		fmt.Fprint(stdout, style.Warning.Render("?")+" "+question+" ")
		secret, err := readSecret(stdin)
		fmt.Fprintln(stdout)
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

// herePassword is `here password show <app>`, the user of its password,
// "" for none, `here password set <app> [--user name]`, with the password
// on stdin, and `here password rm <app>`. Each has its verb, so a CLI and
// a server of different versions never take one for another.
func herePassword(ctx context.Context, dir string, args []string, stdin io.Reader, stdout io.Writer) error {
	switch {
	case len(args) == 2 && args[0] == "show":
		user, err := daemon.PasswordUserHere(dir, args[1])
		return respond(stdout, map[string]string{"user": user}, err)
	case len(args) >= 2 && args[0] == "set":
		flags := newFlags("here password set", "here password set <app> [--user name]")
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
		app, err := hereApp(newFlags("here password rm", "here password rm <app>"), args[1:])
		if err != nil {
			return err
		}
		value, err := daemon.RemovePasswordHere(ctx, dir, app, os.Stderr)
		return respond(stdout, value, err)
	}
	return usageError("usage: here password show|set|rm <app>")
}

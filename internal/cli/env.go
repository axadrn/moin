package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/dotenv"
	"github.com/axadrn/moin/internal/style"
)

// env is `moin env`, the names of the env vars of every app, `moin env
// set <NAME>`, `moin env set --file <file|->` and `moin env rm <NAME>`.
// A value never leaves the server again: no command prints one. All of
// them work before the app's first deploy, so it starts with its env.
func env(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	// The verb is the first word that is no flag and no flag's value:
	// `env --server web-1 set API_KEY` is env set too.
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if arg == "--app" || arg == "--server" || arg == "--file" {
			index++
			continue
		}
		if strings.HasPrefix(arg, "-") {
			continue
		}
		rest := slices.Delete(slices.Clone(args), index, index+1)
		switch arg {
		case "set":
			return envSet(ctx, rest, stdin, stdout)
		case "rm":
			return envRm(ctx, rest, stdin, stdout)
		case "edit", "push":
			return fmt.Errorf("%s env %s does not exist. Set them from a file: `%s env set --file <file|-> --app <app> --server <server>`. Remove one: `%s env rm <NAME> --app <app> --server <server>`", build.Name, arg, build.Name, build.Name)
		}
		break
	}
	flags := newFlags("env", "env [--app <app>] [--server <server>] [--json], or env set|rm <NAME> --app <app> --server <server>").withApp().withJSON()
	if err := flags.parse(args); err != nil {
		return err
	}
	list := []appEnv{}
	err := eachApp(ctx, flags, func(server, app string) error {
		var names []string
		if err := sshJSON(ctx, server, []string{"env", app}, nil, &names); err != nil {
			return err
		}
		if names == nil {
			// An app without env vars has an empty list, never null.
			names = []string{}
		}
		list = append(list, appEnv{Server: server, App: app, Names: names})
		return nil
	})
	if err != nil {
		return err
	}
	if flags.json() {
		return printJSON(stdout, list)
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, noApps(flags, "env vars"))
	}
	for _, each := range list {
		fmt.Fprintln(stdout, style.Bold.Render(each.App)+style.Muted.Render(" on "+each.Server))
		if len(each.Names) == 0 {
			fmt.Fprintln(stdout, "  "+style.Muted.Render("No env vars."))
		}
		for _, name := range each.Names {
			fmt.Fprintln(stdout, "  "+name)
		}
	}
	if len(list) > 0 {
		hint(stdout, "Set one with", build.Name+" env set <NAME> "+listTarget(list[0].Server, list[0].App, len(list) > 1))
	}
	return nil
}

// appEnv is the names of the env vars of one app on one server, for
// `moin env`.
type appEnv struct {
	Server string   `json:"server"`
	App    string   `json:"app"`
	Names  []string `json:"names"`
}

// envSet is `moin env set <NAME>`: one env var. Its value is typed
// at a prompt that does not show it, or comes on stdin. It is never an
// argument, where the shell history and ps would see it. With --file it
// sets every name of a .env file instead.
func envSet(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	// Before anything, even a stop that prints the command line back with
	// the value in it: NAME=value is a word, a flag like --server=web-1 is not.
	if hasValue(args) {
		return fmt.Errorf("the value never goes on the command line, where your shell history keeps it. Type it when %s asks, or pipe it in: `echo \"$VALUE\" | %s env set NAME --app <app> --server <server>`", build.Name, build.Name)
	}
	flags := newFlags("env set", "env set <NAME> --app <app> --server <server>, or env set --file <file|-> --app <app> --server <server> [--yes]").withApp().withYes()
	file := flags.String("file", "", flags.does("file"))
	if err := flags.parse(args); err != nil {
		return err
	}
	// A name or --file, not both.
	words := 1
	if *file != "" {
		words = 0
	}
	app, rest, err := appFlags(ctx, flags, words)
	if err != nil {
		return err
	}
	if *file != "" {
		return envSetFile(ctx, flags, app, *file, stdin, stdout)
	}
	if len(rest) == 0 {
		return flags.wrong()
	}
	name, err := envName(rest[0])
	if err != nil {
		return err
	}
	server := flags.serverNamed()
	value, err := readEnvValue(stdin, stdout, name)
	if err != nil {
		return err
	}
	var saved daemon.EnvSaved
	if err := sshJSON(ctx, server, []string{"env", "set", app, name}, strings.NewReader(value), &saved); err != nil {
		return err
	}
	return startWithEnv(ctx, server, app, saved, stdout)
}

// envSetFile sets every name of a .env file, or of stdin for -. Names
// not in it stay. It shows the names, never a value, and asks first.
func envSetFile(ctx context.Context, flags *flagSet, app, file string, stdin io.Reader, stdout io.Writer) error {
	reader := stdin
	if file != "-" {
		opened, err := os.Open(file)
		if err != nil {
			return err
		}
		defer opened.Close()
		reader = opened
	}
	text, err := io.ReadAll(io.LimitReader(reader, 1<<20+1))
	if err != nil {
		return err
	}
	if len(text) > 1<<20 {
		return fmt.Errorf("%s is more than 1 MB, nothing changed", file)
	}
	set, err := dotenv.Parse(string(text))
	if err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	if len(set) == 0 {
		return fmt.Errorf("%s has no env vars, nothing changed", file)
	}
	server := flags.serverNamed()
	fmt.Fprintln(stdout, "Sets these env vars of "+app+" on "+server+". The others stay:")
	for _, name := range slices.Sorted(maps.Keys(set)) {
		fmt.Fprintln(stdout, "  "+name)
	}
	if err := confirm(stdin, stdout, flags.yes(), "Set them?"); err != nil {
		return err
	}
	var saved daemon.EnvSaved
	if err := sshJSON(ctx, server, []string{"env", "set-file", app}, bytes.NewReader(text), &saved); err != nil {
		return err
	}
	return startWithEnv(ctx, server, app, saved, stdout)
}

// envRm is `moin env rm <NAME>`: it removes one env var, after a
// question.
func envRm(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("env rm", "env rm <NAME> --app <app> --server <server> [--yes]").withApp().withYes()
	if err := flags.parse(args); err != nil {
		return err
	}
	app, rest, err := appFlags(ctx, flags, 1)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return flags.wrong()
	}
	name, err := envName(rest[0])
	if err != nil {
		return err
	}
	server := flags.serverNamed()
	if err := confirm(stdin, stdout, flags.yes(), fmt.Sprintf("Remove %s from the env of %s on %s?", name, app, server)); err != nil {
		return err
	}
	return onApp(ctx, flags, app, func(server string) error {
		var saved daemon.EnvSaved
		if err := sshJSON(ctx, server, []string{"env", "rm", app, name}, nil, &saved); err != nil {
			return err
		}
		return startWithEnv(ctx, server, app, saved, stdout)
	})
}

// envName is word as the name of an env var, like DATABASE_URL, or an
// error that never shows what follows an =, which may be a value.
func envName(word string) (string, error) {
	if daemon.ValidEnvName(word) {
		return word, nil
	}
	name, _, withValue := strings.Cut(word, "=")
	if withValue {
		return "", fmt.Errorf("the name alone, without = and what follows: %q", name)
	}
	return "", fmt.Errorf("%q is not an env name: letters, digits and _, like DATABASE_URL", name)
}

// hasValue reports whether args hold a word like NAME=value: a word, or
// anything after --. A flag like --server=web-1 is no value.
func hasValue(args []string) bool {
	words := false
	for _, arg := range args {
		if arg == "--" {
			words = true
			continue
		}
		if (words || !strings.HasPrefix(arg, "-")) && strings.Contains(arg, "=") {
			return true
		}
	}
	return false
}

// readEnvValue asks for the value of name without showing it, or reads
// all of stdin, without the line break at its end.
func readEnvValue(stdin io.Reader, stdout io.Writer, name string) (string, error) {
	var value string
	if isTerminal(stdin) {
		fmt.Fprint(stdout, style.Warning.Render("?")+" Value of "+name+": ")
		typed, err := readSecret(stdin)
		fmt.Fprintln(stdout)
		if err != nil {
			return "", err
		}
		value = typed
	} else {
		body, err := io.ReadAll(io.LimitReader(stdin, 1<<20))
		if err != nil {
			return "", err
		}
		value = strings.TrimSuffix(strings.TrimSuffix(string(body), "\n"), "\r")
	}
	if value == "" {
		return "", errors.New("no value, nothing changed")
	}
	return value, nil
}

// startWithEnv says what a change of the env did and starts the app with
// it. Before its first deploy the env waits for that deploy.
func startWithEnv(ctx context.Context, server, app string, saved daemon.EnvSaved, stdout io.Writer) error {
	if saved.None() {
		fmt.Fprintln(stdout, style.Muted.Render("Nothing changed."))
		return nil
	}
	if !saved.Live {
		done(stdout, "Saved on %s. It %s", server, saved.Change)
		hint(stdout, app+" starts with it on its first deploy:", build.Name+" deploy --app "+app+" --server "+server)
		return nil
	}
	done(stdout, "Saved. It %s", saved.Change)
	result, err := runRelease(ctx, server, []string{"restart", app}, nil, stdout, "starting "+app+" with the new env")
	if err != nil {
		return err
	}
	done(stdout, "%s runs v%d with it", app, result.Release)
	return nil
}

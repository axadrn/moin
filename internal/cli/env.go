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
	"github.com/axadrn/moin/internal/ui/terminal"
)

func env(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) > 0 {
		switch args[0] {
		case "set":
			return envSet(ctx, args[1:], stdin, stdout)
		case "rm":
			return envRm(ctx, args[1:], stdin, stdout)
		}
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
		fmt.Fprintln(stdout, terminal.Heading(each.App, " on "+each.Server))
		if len(each.Names) == 0 {
			note(stdout, "No env vars.")
		}
		for _, name := range each.Names {
			fmt.Fprintln(stdout, terminal.Item(name, ""))
		}
	}
	if len(list) > 0 {
		hint(stdout, "Set one with", build.Name+" env set <NAME> "+listTarget(list[0].Server, list[0].App, len(list) > 1))
	}
	return nil
}

type appEnv struct {
	Server string   `json:"server"`
	App    string   `json:"app"`
	Names  []string `json:"names"`
}

func envSet(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if hasValue(args) {
		return fmt.Errorf("the value never goes on the command line, where your shell history keeps it. Type it when %s asks, or pipe it in: `echo \"$VALUE\" | %s env set NAME --app <app> --server <server>`", build.Name, build.Name)
	}
	flags := newFlags("env set", "env set <NAME> --app <app> --server <server>, or env set --file <file|-> --app <app> --server <server> [--yes]").withApp().withYes()
	file := flags.String("file", "", flags.does("file"))
	if err := flags.parse(args); err != nil {
		return err
	}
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
	value, err := readEnvValue(ctx, stdin, name)
	if err != nil {
		return err
	}
	var saved daemon.EnvSaved
	if err := sshJSON(ctx, server, []string{"env", "set", app, name}, strings.NewReader(value), &saved); err != nil {
		return err
	}
	return startWithEnv(ctx, server, app, saved, stdout)
}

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
		fmt.Fprintln(stdout, terminal.Item(name, ""))
	}
	if err := confirm(ctx, flags.yes(), "Set them?"); err != nil {
		return err
	}
	var saved daemon.EnvSaved
	if err := sshJSON(ctx, server, []string{"env", "set-file", app}, bytes.NewReader(text), &saved); err != nil {
		return err
	}
	return startWithEnv(ctx, server, app, saved, stdout)
}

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
	if err := confirm(ctx, flags.yes(), fmt.Sprintf("Remove %s from the env of %s on %s?", name, app, server)); err != nil {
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

func readEnvValue(ctx context.Context, stdin io.Reader, name string) (string, error) {
	var value string
	if isTerminal(stdin) {
		typed, err := readSecret(ctx, stdin, "Value of "+name+":")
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

func startWithEnv(ctx context.Context, server, app string, saved daemon.EnvSaved, stdout io.Writer) error {
	if saved.None() {
		fmt.Fprintln(stdout, terminal.Muted.Render("Nothing changed."))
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

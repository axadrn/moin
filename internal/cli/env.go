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

var envThing = Thing{Name: "env", Does: "Manage app environment variables", Actions: []Action{
	{Reads: true, Does: "List env var names (values are never shown)", Flags: []Flag{flagApp, flagServer, flagJSON}, Run: env},
	{Name: "set", Args: "[<NAME>]", Asks: []Ask{{"Which env var?", ""}}, Needs: []string{"app", "server"}, Does: "Set an env var (prompted or from stdin), or load a .env file with --file", Flags: []Flag{
		{"file", "<file|->", "set every variable in this .env file (- for stdin); previews names first"},
		flagApp, flagServer, flagYes,
	}, Check: checkEnvSet, Run: envSet},
	{Name: "rm", Args: "<NAME>", Asks: []Ask{{"Which env var?", ""}}, Needs: []string{"app", "server"}, Confirm: "simple", Does: "Remove an env var", Flags: []Flag{flagApp, flagServer, flagYes}, Run: envRm},
}}

func env(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	list := []appEnv{}
	err := eachApp(ctx, c, func(server, app string) error {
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
	if c.JSON() {
		return printJSON(stdout, list)
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, noApps(c, "env vars"))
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

func checkEnvSet(c *Call) error {
	if slices.ContainsFunc(c.Args, func(arg string) bool { return strings.Contains(arg, "=") }) {
		return fmt.Errorf("never pass secret values on the command line (they stay in shell history). Enter the value when %s asks, or pipe it: `echo \"$VALUE\" | %s env set NAME --app <app> --server <server>`", build.Name, build.Name)
	}
	words := 1
	if c.Flag("file") != "" {
		words = 0
	}
	if len(c.Args) != words {
		return c.wrong()
	}
	return nil
}

func envSet(ctx context.Context, c *Call) error {
	stdin, stdout := c.Stdin, c.Stdout
	file := c.Flag("file")
	app := c.App()
	if file != "" {
		return envSetFile(ctx, c, app, file, stdin, stdout)
	}
	name, err := envName(c.Args[0])
	if err != nil {
		return err
	}
	server := c.Server()
	value, err := readEnvValue(ctx, stdin, name)
	if err != nil {
		return err
	}
	var saved daemon.EnvSaved
	if err := sshJSON(ctx, server, []string{"env", "set", app, name}, strings.NewReader(value), &saved); err != nil {
		return err
	}
	return startWithEnv(server, app, saved, stdout)
}

func readEnvFile(ctx context.Context, file string, stdin io.Reader) ([]byte, error) {
	if file == "-" {
		if _, asks := onTerminal(ctx); asks || isTerminal(stdin) {
			typed, err := readSecretMultiline(ctx, stdin, "Paste .env lines:")
			return []byte(typed), err
		}
		return io.ReadAll(io.LimitReader(stdin, 1<<20+1))
	}
	opened, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer opened.Close()
	return io.ReadAll(io.LimitReader(opened, 1<<20+1))
}

func envSetFile(ctx context.Context, c *Call, app, file string, stdin io.Reader, stdout io.Writer) error {
	text, err := readEnvFile(ctx, file, stdin)
	if err != nil {
		return err
	}
	label := file
	if file == "-" {
		label = "the pasted .env"
	}
	if len(text) > 1<<20 {
		return fmt.Errorf("%s is more than 1 MB, nothing changed", label)
	}
	set, err := dotenv.Parse(string(text))
	if err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	if len(set) == 0 {
		return fmt.Errorf("%s has no env vars, nothing changed", label)
	}
	server := c.Server()
	fmt.Fprintln(stdout, "Sets these env vars of "+app+" on "+server+". The others stay:")
	for _, name := range slices.Sorted(maps.Keys(set)) {
		fmt.Fprintln(stdout, terminal.Item(name, ""))
	}
	if err := confirm(ctx, c.Yes(), "Set them?"); err != nil {
		return err
	}
	var saved daemon.EnvSaved
	if err := sshJSON(ctx, server, []string{"env", "set-file", app}, bytes.NewReader(text), &saved); err != nil {
		return err
	}
	return startWithEnv(server, app, saved, stdout)
}

func envRm(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	app := c.App()
	name, err := envName(c.Args[0])
	if err != nil {
		return err
	}
	server := c.Server()
	if err := confirm(ctx, c.Yes(), fmt.Sprintf("Remove %s from the env of %s on %s?", name, app, server)); err != nil {
		return err
	}
	return onApp(ctx, c, app, func(server string) error {
		var saved daemon.EnvSaved
		if err := sshJSON(ctx, server, []string{"env", "rm", app, name}, nil, &saved); err != nil {
			return err
		}
		return startWithEnv(server, app, saved, stdout)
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

func readEnvValue(ctx context.Context, stdin io.Reader, name string) (string, error) {
	var value string
	if _, asks := onTerminal(ctx); asks || isTerminal(stdin) {
		typed, err := readSecret(ctx, stdin, "Value of "+name+":")
		if err != nil {
			return "", err
		}
		value = typed
	} else {
		body, err := io.ReadAll(io.LimitReader(stdin, 1<<20+1))
		if err != nil {
			return "", err
		}
		if len(body) > 1<<20 {
			return "", fmt.Errorf("the value of %s is more than 1 MB, nothing changed", name)
		}
		value = strings.TrimSuffix(strings.TrimSuffix(string(body), "\n"), "\r")
	}
	if value == "" {
		return "", errors.New("no value, nothing changed")
	}
	return value, nil
}

func startWithEnv(server, app string, saved daemon.EnvSaved, stdout io.Writer) error {
	if saved.None() {
		fmt.Fprintln(stdout, terminal.Muted.Render("Nothing changed."))
		return nil
	}
	if !saved.Live {
		done(stdout, "Saved on %s. It %s", server, saved.Change)
		hint(stdout, app+" starts with it on its first deploy:", build.Name+" app deploy --app "+app+" --server "+server)
		return nil
	}
	done(stdout, "Saved. It %s", saved.Change)
	hint(stdout, "Restart "+app+" to apply:", build.Name+" app restart --app "+app+" --server "+server)
	return nil
}

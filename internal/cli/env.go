package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/dotenv"
	"github.com/axadrn/moin/internal/style"
)

// env is `moin env`, the names of the env vars of every app, `moin env
// edit`, `moin env push [file|-]` and `moin env set <NAME>`. A value is
// never printed: it only shows in your editor. All of them work before
// the app's first deploy, so it starts with its env.
func env(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	// The verb is the first word that is no flag and no flag's value:
	// `env --server web-1 set API_KEY` is env set too.
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if arg == "--app" || arg == "--server" {
			index++
			continue
		}
		if strings.HasPrefix(arg, "-") {
			continue
		}
		rest := slices.Delete(slices.Clone(args), index, index+1)
		switch arg {
		case "edit":
			return envEdit(ctx, rest, stdin, stdout)
		case "push":
			return envPush(ctx, rest, stdin, stdout)
		case "set":
			return envSet(ctx, rest, stdin, stdout)
		}
		break
	}
	flags := newFlags("env", "env [--app <app>] [--server <server>] [--json], or env edit|push|set --app <app> --server <server>").withApp().withJSON()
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
		hint(stdout, "Change them with", build.Name+" env edit "+listTarget(list[0].Server, list[0].App, len(list) > 1))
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

// envEdit opens $EDITOR with the app's env, values and all, then writes
// what you saved back to the server and restarts the app with it.
func envEdit(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("env edit", "env edit --app <app> --server <server>").withApp()
	if err := flags.parse(args); err != nil {
		return err
	}
	app, _, err := appFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	if !isTerminal(stdin) {
		return fmt.Errorf("env edit needs a terminal: it opens your $EDITOR. In a script: `%s env push .env --app %s --server %s`", build.Name, app, flags.serverNamed())
	}
	return editEnv(ctx, flags.serverNamed(), app, stdin, stdout)
}

// editEnv fetches the env from server, lets you edit it, and saves it
// there when it changed.
func editEnv(ctx context.Context, server, app string, stdin io.Reader, stdout io.Writer) error {
	before, err := sshOutput(ctx, server, hereLine("env", "get", app), nil)
	if err != nil {
		return err
	}
	after, err := editUntilValid(ctx, app, before, stdin, stdout)
	if err != nil {
		return err
	}
	if bytes.Equal(before, after) {
		fmt.Fprintln(stdout, style.Muted.Render("Nothing changed."))
		return nil
	}
	var saved daemon.EnvSaved
	if err := sshJSON(ctx, server, []string{"env", "set", app}, bytes.NewReader(after), &saved); err != nil {
		return err
	}
	return startWithEnv(ctx, server, app, saved, stdout)
}

// envPush is `moin env push [file|-]`: the app's env becomes the file,
// .env by default, or what comes on stdin with -. It shows what changes,
// by name, and asks first.
func envPush(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("env push", "env push [file|-] --app <app> --server <server> [--yes]").withApp().withYes()
	if err := flags.parse(args); err != nil {
		return err
	}
	app, rest, err := appFlags(ctx, flags, 1)
	if err != nil {
		return err
	}
	file := ".env"
	if len(rest) == 1 {
		file = rest[0]
	}
	text, err := readEnvFile(file, stdin)
	if err != nil {
		return err
	}
	next, err := dotenv.Parse(string(text))
	if err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	server := flags.serverNamed()
	before, err := sshOutput(ctx, server, hereLine("env", "get", app), nil)
	if err != nil {
		return err
	}
	old, err := dotenv.Parse(string(before))
	if err != nil {
		return err
	}
	change := dotenv.Diff(old, next)
	if change.None() {
		fmt.Fprintln(stdout, style.Muted.Render("Nothing changed."))
		return nil
	}
	printChange(stdout, change)
	if err := confirm(stdin, stdout, flags.yes(), fmt.Sprintf("Change the env of %s on %s?", app, server)); err != nil {
		return err
	}
	var saved daemon.EnvSaved
	if err := sshJSON(ctx, server, []string{"env", "set", app}, bytes.NewReader(text), &saved); err != nil {
		return err
	}
	return startWithEnv(ctx, server, app, saved, stdout)
}

// readEnvFile reads the .env text of env push: the file, or stdin for -.
func readEnvFile(file string, stdin io.Reader) ([]byte, error) {
	if file == "-" {
		return io.ReadAll(io.LimitReader(stdin, 1<<20))
	}
	return os.ReadFile(file)
}

// printChange lists what a change of the env does, by name: + added,
// ~ replaced, - removed.
func printChange(stdout io.Writer, change dotenv.Change) {
	for _, name := range change.Added {
		fmt.Fprintln(stdout, "  "+style.Success.Render("+")+" "+name)
	}
	for _, name := range change.Replaced {
		fmt.Fprintln(stdout, "  "+style.Warning.Render("~")+" "+name)
	}
	for _, name := range change.Removed {
		fmt.Fprintln(stdout, "  "+style.Danger.Render("-")+" "+name)
	}
}

// envSet is `moin env set <NAME>`: one env var. Its value is typed
// at a prompt that does not show it, or comes on stdin. It is never an
// argument, where the shell history and ps would see it.
func envSet(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	// Before anything, even a stop that prints the command line back with
	// the value in it: NAME=value is a word, a flag like --server=web-1 is not.
	if hasValue(args) {
		return fmt.Errorf("the value never goes on the command line, where your shell history keeps it. Type it when %s asks, or pipe it in: `echo \"$VALUE\" | %s env set NAME --app <app> --server <server>`", build.Name, build.Name)
	}
	flags := newFlags("env set", "env set <NAME> --app <app> --server <server>").withApp()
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
	name := rest[0]
	if !daemon.ValidEnvName(name) {
		// Only up to an =: what follows may be the value.
		name, _, _ = strings.Cut(name, "=")
		return fmt.Errorf("%q is not an env name: letters, digits and _, like DATABASE_URL", name)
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

// editUntilValid opens text in $EDITOR, in a folder only you can read,
// and opens it again while what you saved has a mistake. The folder goes
// afterwards, with any backup the editor left in it.
func editUntilValid(ctx context.Context, app string, text []byte, stdin io.Reader, stdout io.Writer) ([]byte, error) {
	dir, err := os.MkdirTemp("", build.Name+"-env-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, app+".env")
	if err := os.WriteFile(file, text, 0o600); err != nil {
		return nil, err
	}
	var mistake []byte
	for {
		if err := runEditor(ctx, file, stdin, stdout); err != nil {
			return nil, err
		}
		saved, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		_, parseErr := dotenv.Parse(string(saved))
		if parseErr == nil {
			return saved, nil
		}
		if bytes.Equal(saved, mistake) {
			return nil, fmt.Errorf("nothing changed, the file still has a mistake: %w", parseErr)
		}
		mistake = saved
		printError(stdout, fmt.Errorf("%w. Opening it again: fix it, or quit without saving to keep the env as it was", parseErr))
	}
}

// runEditor opens file in $EDITOR, or vi.
func runEditor(ctx context.Context, file string, stdin io.Reader, stdout io.Writer) error {
	editor := strings.Fields(os.Getenv("EDITOR"))
	if len(editor) == 0 {
		editor = []string{"vi"}
	}
	cmd := exec.CommandContext(ctx, editor[0], append(editor[1:], file)...)
	// The editor draws on the terminal itself, not through the color writer.
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, raw(stdout), os.Stderr
	if err := cmd.Run(); err != nil {
		return errors.New("the editor did not end well, so nothing changed: " + err.Error())
	}
	return nil
}

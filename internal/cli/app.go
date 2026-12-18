package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var appThing = Thing{Name: "app", Does: "The apps on your servers", Actions: []Action{
	{Reads: true, Does: "Every app on every server", Flags: []Flag{flagApp, flagServer, flagJSON}, Run: overview},
	{Name: "deploy", Needs: []string{"app", "server"}, Does: "Deploy this folder's last commit as --app on --server", Flags: []Flag{
		{"image", "<image>", "run this image instead of building: the server pulls it, like ghcr.io/you/my-app:1.4, or one only this computer has, like my-app:dev, is sent"},
		{"catalog", "<name>", "deploy an app of the catalog, like umami, without a repo"},
		{"domain", "<domain>", "the catalog app's domain, set before it starts, like analytics.example.com"},
		{"no-backup", "", "deploy without the backup of the databases just before it, when that backup fails"},
		{"force", "", "deploy even when this folder does not move the app forward: it lacks the live commit, it is another folder of the repo, or the app runs a catalog app or an image"},
		flagApp, flagServer, flagJSON,
	}, Check: checkDeploy, Run: deploy},
	{Name: "history", Reads: true, Args: "[v12]", Asks: []Ask{{"Which deploy, like v12? Enter shows them all", ""}}, Does: "The deploys: from where, what, how they ended. With v12: what deploy v12 printed", Flags: []Flag{flagApp, flagServer, flagJSON}, Run: history},
	{Name: "logs", Reads: true, Needs: []string{"app", "server"}, Does: "The app's logs. --follow keeps them coming", Flags: []Flag{
		{"follow", "", "keep printing new lines until Ctrl-C"},
		{"tail", "<n>", "how many lines from the end; default 200"},
		flagApp, flagServer, flagJSON,
	}, Run: logs},
	{Name: "rollback", Needs: []string{"app", "server"}, Does: "Go back to an older deploy", Flags: []Flag{
		{"to", "<v3>", "the deploy to go back to, like v3; default the one before the live one"},
		flagApp, flagServer, flagYes, flagJSON,
	}, Run: rollback},
	{Name: "restart", Needs: []string{"app", "server"}, Does: "Start the app again with its env and domains as now", Flags: []Flag{flagApp, flagServer}, Run: restart},
	{Name: "stop", Needs: []string{"app", "server"}, Does: "Stop the app until you start it", Flags: []Flag{flagApp, flagServer}, Run: stop},
	{Name: "start", Needs: []string{"app", "server"}, Does: "Start a stopped app", Flags: []Flag{flagApp, flagServer}, Run: restart},
	{Name: "exec", Args: "-- <command>", Asks: []Ask{{"Which command, like ls -la?", ""}}, Needs: []string{"app", "server"}, Does: "Run a command in the app's container", Flags: []Flag{
		{"service", "<service>", "the compose service to run it in; default the app's main service"},
		flagApp, flagServer,
	}, Run: execCommand},
	{Name: "sql", Reads: true, Args: `["<query>"]`, Asks: []Ask{{"Which query, like SELECT * FROM users? Enter for none", ""}}, Needs: []string{"app", "server"}, Does: "Ask its database. --tables lists its tables", Flags: []Flag{
		{"db", "<name>", "the database, when the app has several"},
		{"limit", "<n>", "the most rows to show; default " + strconv.Itoa(daemon.SQLLimit)},
		{"tables", "", "list the tables of the database"},
		{"write", "", "let the statement change the data: " + build.Name + " asks first and takes a backup"},
		{"no-backup", "", "with --write: no backup of the database before it"},
		flagApp, flagServer, flagYes, flagJSON,
	}, Run: sqlCommand},
	{Name: "compose", Reads: true, Needs: []string{"app", "server"}, Does: "The compose file " + build.Name + " runs, to run it elsewhere", Flags: []Flag{flagApp, flagServer, flagJSON}, Run: compose},
	{Name: "update", Needs: []string{"app", "server"}, Does: "Update a catalog app to its newest images. --version 2.15.1 picks one", Flags: []Flag{
		{"version", "<version>", "the catalog app's new version, like 2.15.1; left out, the newest images of the one it has"},
		flagApp, flagServer,
	}, Run: updateAppCommand},
	{Name: "rm", Needs: []string{"app", "server"}, Does: "Remove an app. Its volumes stay", Flags: []Flag{flagApp, flagServer, flagYes}, Run: removeApp},
}}

func removeApp(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	app := c.App()
	return onApp(ctx, c, app, func(server string) error {
		question := fmt.Sprintf("Remove %s from %s? Its containers, images, env and domains go. Its volumes and its backups stay.", app, server)
		var networks []string
		for _, network := range networksOf(ctx, server) {
			if slices.ContainsFunc(network.Apps, func(each daemon.NetworkApp) bool { return each.App == app }) {
				networks = append(networks, network.Name)
			}
		}
		if len(networks) > 0 {
			question += " It leaves the networks " + strings.Join(networks, ", ") + "."
		}
		if err := confirm(ctx, c.Yes(), question); err != nil {
			return err
		}
		var gone []string
		err := task(stdout, "removing "+app, func() error {
			out, err := sshOutput(ctx, server, hereLine("rm", app), nil)
			if err == nil && len(out) > 0 {
				err = readAnswer(server, out, &gone)
			}
			return err
		})
		if err != nil {
			return err
		}
		done(stdout, "%s is gone from %s. Its volumes stay there, with its data: a new deploy of %s finds them", app, server, app)
		for _, network := range gone {
			done(stdout, "Removed the network %s: no app is on it", network)
		}
		return nil
	})
}

func rollback(ctx context.Context, c *Call) error {
	stdin, stdout := c.Stdin, c.Stdout
	to := c.Flag("to")
	log := stdout
	if c.JSON() {
		ctx, log = onStderr(ctx, stdin), colors(os.Stderr)
	}
	app := c.App()
	return onApp(ctx, c, app, func(server string) error {
		number, err := rollbackTarget(ctx, server, app, to, c.Yes())
		if err != nil {
			return err
		}
		result, err := rollBack(ctx, server, app, number, log)
		if err != nil {
			return err
		}
		if c.JSON() {
			return printJSON(stdout, result)
		}
		done(stdout, "%s runs v%d again, as v%d", app, result.From, result.Release)
		return nil
	})
}

func rollbackTarget(ctx context.Context, server, app, to string, yes bool) (int, error) {
	if to != "" {
		return releaseNumber(to)
	}
	on, ok := onTerminal(ctx)
	if yes || !ok {
		return 0, nil
	}
	releases, err := appReleases(ctx, server, app, os.Stderr)
	if err != nil {
		return 0, err
	}
	return pickRelease(ctx, on, app, releases, time.Now())
}

func appReleases(ctx context.Context, server, app string, stderr io.Writer) ([]daemon.Release, error) {
	var releases []daemon.Release
	err := sshAnswer(ctx, server, []string{"releases", app}, nil, stderr, &releases)
	return releases, err
}

func rollBack(ctx context.Context, server, app string, number int, log io.Writer) (daemon.Result, error) {
	command := []string{"rollback", app}
	if number > 0 {
		command = append(command, "--to", strconv.Itoa(number))
	}
	return runRelease(ctx, server, command, nil, log, "rolling back "+app)
}

func pickRelease(ctx context.Context, on tty, app string, releases []daemon.Release, now time.Time) (int, error) {
	choices, cursor := releaseChoices(releases, now)
	if cursor < 0 {
		return 0, fmt.Errorf("%s has no older deploy to go back to", app)
	}
	index, err := on.pick(ctx, "Go back to which deploy?", choices, cursor)
	if err != nil {
		return 0, err
	}
	return releases[index].Number, nil
}

func releaseChoices(releases []daemon.Release, now time.Time) (choices []terminal.Choice, cursor int) {
	cursor = -1
	for index, release := range releases {
		hint := []string{human.Ago(release.At, now)}
		if what := release.What(); what != "" {
			hint = append(hint, what)
		}
		switch {
		case release.Live:
			hint = append(hint, terminal.State("live"))
		case release.Before:
			hint = append(hint, terminal.Muted.Render("the one before"))
			cursor = index
		}
		choices = append(choices, terminal.Choice{Name: "v" + strconv.Itoa(release.Number), Hint: strings.Join(hint, "  ")})
	}
	return choices, cursor
}

func releaseNumber(text string) (int, error) {
	number, err := strconv.Atoi(strings.TrimPrefix(text, "v"))
	if err != nil || number < 1 {
		return 0, fmt.Errorf("%q is not a deploy: name one like v3", text)
	}
	return number, nil
}

func restart(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	app := c.App()
	return onApp(ctx, c, app, func(server string) error {
		result, err := restartApp(ctx, server, app, stdout)
		if err != nil {
			return err
		}
		done(stdout, "%s runs v%d", app, result.Release)
		return nil
	})
}

func stop(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	app := c.App()
	return onApp(ctx, c, app, func(server string) error {
		if err := sshRun(ctx, server, hereLine("stop", app), nil, io.Discard, os.Stderr); err != nil {
			return err
		}
		done(stdout, "%s is stopped. It stays stopped after a reboot, until `%s app start --app %s --server %s`", app, build.Name, app, server)
		return nil
	})
}

func restartApp(ctx context.Context, server, app string, log io.Writer) (daemon.Result, error) {
	return runRelease(ctx, server, []string{"restart", app}, nil, log, "starting "+app)
}

func logs(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	tail, err := c.Int("tail", 200)
	if err != nil {
		return err
	}
	follow := c.On("follow")
	if c.JSON() && follow {
		return errors.New("--json prints the lines there are, so it takes no --follow")
	}
	app := c.App()
	return onApp(ctx, c, app, func(server string) error {
		if c.JSON() {
			var out strings.Builder
			if err := appLogs(ctx, server, app, tail, false, &out, os.Stderr); err != nil {
				return err
			}
			return printJSON(stdout, logLines(out.String()))
		}
		out := raw(stdout)
		if isTTY(stdout) {
			pretty := &lineWriter{w: stdout, format: terminal.AppLog}
			defer pretty.flush()
			out = pretty
		}
		written := &counter{w: out}
		err := appLogs(ctx, server, app, tail, follow, written, os.Stderr)
		if ctx.Err() != nil {
			return nil
		}
		if err == nil && written.n == 0 {
			fmt.Fprintln(os.Stderr, terminal.Muted.Render(app+" has written no log lines yet."))
		}
		return err
	})
}

type counter struct {
	w io.Writer
	n int
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += n
	return n, err
}

func appLogs(ctx context.Context, server, app string, tail int, follow bool, stdout, stderr io.Writer) error {
	command := []string{"logs", app, "--tail", strconv.Itoa(tail)}
	if follow {
		command = append(command, "--follow")
	}
	return sshRun(ctx, server, hereLine(command...), nil, stdout, stderr)
}

type logLine struct {
	Time      string `json:"time"`
	Container string `json:"container"`
	Line      string `json:"line"`
}

func logLines(text string) []logLine {
	lines := []logLine{}
	for raw := range strings.Lines(text) {
		container, stamp, rest := terminal.SplitAppLog(raw)
		lines = append(lines, logLine{Time: stamp, Container: container, Line: rest})
	}
	return lines
}

type lineWriter struct {
	w      io.Writer
	format func(string) string
	rest   []byte
}

func (l *lineWriter) Write(p []byte) (int, error) {
	l.rest = append(l.rest, p...)
	for {
		end := bytes.IndexByte(l.rest, '\n')
		if end < 0 {
			return len(p), nil
		}
		if _, err := fmt.Fprintln(l.w, l.format(string(l.rest[:end]))); err != nil {
			return 0, err
		}
		l.rest = l.rest[end+1:]
	}
}

func (l *lineWriter) flush() {
	if len(l.rest) > 0 {
		fmt.Fprintln(l.w, l.format(string(l.rest)))
		l.rest = nil
	}
}

func execArgs(args []string) (own, command []string) {
	cut := slices.Index(args, "--")
	if cut < 0 {
		return args, nil
	}
	return args[:cut], args[cut+1:]
}

func execCommand(ctx context.Context, c *Call) error {
	stdin, stdout := c.Stdin, c.Stdout
	service := c.Flag("service")
	app := c.App()
	if len(c.Args) == 0 {
		return fmt.Errorf("name the command after --, like `%s app exec --app %s --server %s -- ls`", build.Name, app, c.Server())
	}
	tty := isTerminal(stdin)
	line := []string{"exec", app}
	if service != "" {
		line = append(line, "--service", service)
	}
	if tty {
		line = append(line, "--tty")
	}
	line = append(append(line, "--"), c.Args...)
	return onApp(ctx, c, app, func(server string) error {
		cmd := sshCommand(ctx, server, asRoot(hereLine(line...)), tty)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, raw(stdout), os.Stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return err
		}
		if exit.ExitCode() == otherVersionCode {
			if info, err := probe(ctx, server); err == nil && info.version != build.Version {
				return otherVersion(server)
			}
		}
		return exitCode(exit.ExitCode())
	})
}

func appState(w io.Writer, app daemon.AppStatus) string {
	return badge(w, terminal.State(app.State()), app.State())
}

func compose(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	app := c.App()
	return onApp(ctx, c, app, func(server string) error {
		file, err := appCompose(ctx, server, app, os.Stderr)
		if err != nil {
			return err
		}
		if c.JSON() {
			return printJSON(stdout, file)
		}
		if _, err := io.WriteString(raw(stdout), file.Compose); err != nil {
			return err
		}
		if isTTY(stdout) {
			hint(stdout, "Save it with", build.Name+" app compose --app "+app+" --server "+server+" > compose.yml")
		}
		return nil
	})
}

func appCompose(ctx context.Context, server, app string, said io.Writer) (daemon.Compose, error) {
	var file daemon.Compose
	err := sshAnswer(ctx, server, []string{"compose", app}, nil, said, &file)
	return file, err
}

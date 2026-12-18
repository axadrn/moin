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

func apps(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) > 0 && args[0] == "rm" {
		return removeApp(ctx, args[1:], stdin, stdout)
	}
	return overview(ctx, "apps", args, stdout)
}

func removeApp(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("apps rm", "apps rm --app <app> --server <server> [--yes]").withApp().withYes()
	if err := flags.parse(args); err != nil {
		return err
	}
	app, _, err := appFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	return onApp(ctx, flags, app, func(server string) error {
		question := fmt.Sprintf("Remove %s from %s? Its containers, images, env and domains go. Its volumes and its copies stay.", app, server)
		var networks []string
		for _, network := range networksOf(ctx, server) {
			if slices.ContainsFunc(network.Apps, func(each daemon.NetworkApp) bool { return each.App == app }) {
				networks = append(networks, network.Name)
			}
		}
		if len(networks) > 0 {
			question += " It leaves the networks " + strings.Join(networks, ", ") + "."
		}
		if err := confirm(ctx, flags.yes(), question); err != nil {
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

func rollback(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("rollback", "rollback --app <app> --server <server> [--to v3] [--yes] [--json]").withApp().withYes().withJSON()
	to := flags.String("to", "", flags.does("to"))
	if err := flags.parse(args); err != nil {
		return err
	}
	log := stdout
	if flags.json() {
		ctx, log = onStderr(ctx, stdin), colors(os.Stderr)
	}
	app, _, err := appFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	return onApp(ctx, flags, app, func(server string) error {
		number, err := rollbackTarget(ctx, server, app, *to, flags.yes())
		if err != nil {
			return err
		}
		result, err := rollBack(ctx, server, app, number, log)
		if err != nil {
			return err
		}
		if flags.json() {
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

func restart(ctx context.Context, command string, args []string, stdout io.Writer) error {
	flags := newFlags(command, command+" --app <app> --server <server>").withApp()
	if err := flags.parse(args); err != nil {
		return err
	}
	app, _, err := appFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	return onApp(ctx, flags, app, func(server string) error {
		if command == "stop" {
			if err := sshRun(ctx, server, hereLine("stop", app), nil, io.Discard, os.Stderr); err != nil {
				return err
			}
			done(stdout, "%s is stopped. It stays stopped after a reboot, until `%s start --app %s --server %s`", app, build.Name, app, server)
			return nil
		}
		result, err := restartApp(ctx, server, app, stdout)
		if err != nil {
			return err
		}
		done(stdout, "%s runs v%d", app, result.Release)
		return nil
	})
}

func restartApp(ctx context.Context, server, app string, log io.Writer) (daemon.Result, error) {
	return runRelease(ctx, server, []string{"restart", app}, nil, log, "starting "+app)
}

func logs(ctx context.Context, args []string, stdout io.Writer) error {
	flags := newFlags("logs", "logs --app <app> --server <server> [--follow] [--tail 200] [--json]").withApp().withJSON()
	tail := flags.Int("tail", 200, flags.does("tail"))
	follow := flags.Bool("follow", false, flags.does("follow"))
	if err := flags.parse(args); err != nil {
		return err
	}
	if flags.json() && *follow {
		return errors.New("--json prints the lines there are, so it takes no --follow")
	}
	app, _, err := appFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	return onApp(ctx, flags, app, func(server string) error {
		if flags.json() {
			var out strings.Builder
			if err := appLogs(ctx, server, app, *tail, false, &out, os.Stderr); err != nil {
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
		err := appLogs(ctx, server, app, *tail, *follow, written, os.Stderr)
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

func execCommand(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	own, command := execArgs(args)
	flags := newFlags("exec", "exec --app <app> --server <server> [--service web] -- <command> [args]").withApp()
	service := flags.String("service", "", flags.does("service"))
	flags.command = command
	if err := flags.parse(own); err != nil {
		return err
	}
	app, _, err := appFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	if len(command) == 0 {
		return fmt.Errorf("name the command after --, like `%s exec --app %s --server %s -- ls`", build.Name, app, flags.serverNamed())
	}
	tty := isTerminal(stdin)
	line := []string{"exec", app}
	if *service != "" {
		line = append(line, "--service", *service)
	}
	if tty {
		line = append(line, "--tty")
	}
	line = append(append(line, "--"), command...)
	return onApp(ctx, flags, app, func(server string) error {
		cmd := sshCommand(ctx, server, asRoot(hereLine(line...)), tty)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, raw(stdout), os.Stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exitCode(exit.ExitCode())
		}
		return err
	})
}

func appState(w io.Writer, app daemon.AppStatus) string {
	return badge(w, terminal.State(app.State()), app.State())
}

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

var appThing = Thing{Name: "app", Does: "Manage apps on your servers", Actions: []Action{
	{Reads: true, Does: "List all apps on your servers", Flags: []Flag{flagApp, flagServer, flagJSON}, Run: overview},
	{Name: "deploy", Needs: []string{"app", "server"}, Does: "Deploy this folder's latest commit as --app on --server", Flags: []Flag{
		{"image", "<image>", "run a container image instead of building (pulls from a registry or sends a local image)"},
		{"catalog", "<name>", "deploy a ready-made catalog app, like umami, without a repo"},
		{"domain", "<domain>", "domain for a catalog app, like analytics.example.com"},
		{"no-backup", "", "skip the pre-deploy database backup"},
		{"force", "", "deploy even if this folder doesn't include the live commit or replaces an existing app"},
		flagApp, flagServer, flagJSON,
	}, Check: checkDeploy, Run: deploy},
	{Name: "history", Reads: true, Args: "[v12]", Asks: []Ask{{"Which deploy, like v12? Enter shows them all", ""}}, Does: "Show deploy history, or the log of a specific deploy like v12", Flags: []Flag{flagApp, flagServer, flagJSON}, Run: history},
	{Name: "logs", Reads: true, Needs: []string{"app", "server"}, Does: "Show app logs (add --follow to stream live)", Flags: []Flag{
		{"follow", "", "stream new log lines until Ctrl-C"},
		{"tail", "<n>", "number of recent lines to show (default 200, max 10,000)"},
		flagApp, flagServer, flagJSON,
	}, Run: logs},
	{Name: "rollback", Needs: []string{"app", "server"}, Confirm: "type", Does: "Roll back to an earlier deploy", Flags: []Flag{
		{"to", "<v3>", "deploy to roll back to, like v3 (defaults to the previous one)"},
		flagApp, flagServer, flagYes, flagJSON,
	}, Run: rollback},
	{Name: "restart", Needs: []string{"app", "server"}, Confirm: "simple", Does: "Restart the app with its current env vars and domains", Flags: []Flag{flagApp, flagServer}, Run: restart},
	{Name: "stop", Needs: []string{"app", "server"}, Confirm: "simple", Does: "Stop the app until you start it again", Flags: []Flag{flagApp, flagServer}, Run: stop},
	{Name: "start", Needs: []string{"app", "server"}, Does: "Start a stopped app", Flags: []Flag{flagApp, flagServer}, Run: restart},
	{Name: "exec", Args: "-- <command>", Asks: []Ask{{"Which command, like ls -la?", ""}}, Needs: []string{"app", "server"}, Does: "Run a command inside the app's container", Flags: []Flag{
		{"service", "<service>", "compose service to run in (defaults to the main service)"},
		flagApp, flagServer,
	}, Run: execCommand},
	{Name: "sql", Reads: true, Args: `["<query>"]`, Asks: []Ask{{"Which query, like SELECT * FROM users? Enter for none", ""}}, Needs: []string{"app", "server"}, Does: "Run a SQL query against the app's database (--tables lists tables)", Flags: []Flag{
		{"db", "<name>", "database name, when the app has more than one"},
		{"limit", "<n>", "max rows to show (default " + strconv.Itoa(daemon.SQLLimit) + ")"},
		{"tables", "", "list all tables in the database"},
		{"write", "", "allow queries that change data (asks first and takes a backup)"},
		{"no-backup", "", "with --write, skip the backup before running the query"},
		flagApp, flagServer, flagYes, flagJSON,
	}, Run: sqlCommand},
	{Name: "compose", Reads: true, Needs: []string{"app", "server"}, Does: "Print the compose file " + build.Name + " runs", Flags: []Flag{flagApp, flagServer, flagJSON}, Run: compose},
	{Name: "update", Needs: []string{"app", "server"}, Does: "Update a catalog app to newer images (--version picks a specific one)", Flags: []Flag{
		{"version", "<version>", "catalog app version, like 2.15.1 (defaults to the latest for its current version)"},
		flagApp, flagServer,
	}, Run: updateApp},
	{Name: "rm", Needs: []string{"app", "server"}, Confirm: "type", Does: "Remove an app (keeps its volumes and backups; deletes any live previews and their volumes)", Flags: []Flag{flagApp, flagServer, flagYes}, Run: removeApp},
}}

func removeApp(ctx context.Context, c *Call) error {
	app := c.App()
	return onApp(ctx, c, app, func(server string) error {
		return removeAppOnServer(ctx, c, server, app)
	})
}

func removeAppOnServer(ctx context.Context, c *Call, server, app string) error {
	if err := confirmRemoveApp(ctx, c, server, app); err != nil {
		return err
	}
	var gone []string
	err := task(c.Stdout, "removing "+app, func() error {
		out, err := sshOutput(ctx, server, onServerLine("rm", app), nil)
		if err == nil && len(out) > 0 {
			err = readAnswer(server, out, &gone)
		}
		return err
	})
	if err != nil {
		return err
	}
	done(c.Stdout, "%s is gone from %s. Its volumes stay there, with its data: a new deploy of %s finds them. Any live previews and their volumes were removed", app, server, app)
	for _, network := range gone {
		done(c.Stdout, "Removed the network %s: no app is on it", network)
	}
	return nil
}

func confirmRemoveApp(ctx context.Context, c *Call, server, app string) error {
	if c.Yes() {
		return nil
	}
	question := fmt.Sprintf("Remove %s from %s? Its containers, images, env, domains, and any live previews (with their preview volumes) go. The app's own volumes and backups stay.", app, server)
	if _, ok := onTerminal(ctx); ok {
		networks, err := appNetworks(ctx, server, app)
		if err != nil {
			return err
		}
		if len(networks) > 0 {
			question += " It leaves the networks " + strings.Join(networks, ", ") + "."
		}
	}
	return confirm(ctx, false, question)
}

func appNetworks(ctx context.Context, server, app string) ([]string, error) {
	list, err := networksOf(ctx, server)
	if err != nil {
		return nil, err
	}
	var networks []string
	for _, network := range list {
		if slices.ContainsFunc(network.Apps, func(each daemon.NetworkApp) bool { return each.App == app }) {
			networks = append(networks, network.Name)
		}
	}
	return networks, nil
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
		command := []string{"rollback", app}
		if number > 0 {
			command = append(command, "--to", strconv.Itoa(number))
		}
		result, err := streamDeploy(ctx, server, command, nil, log, "rolling back "+app)
		if err != nil {
			return err
		}
		if c.JSON() {
			return printJSON(stdout, result)
		}
		done(stdout, "%s runs v%d again, as v%d", app, result.From, result.Deploy)
		return nil
	})
}

func rollbackTarget(ctx context.Context, server, app, to string, yes bool) (int, error) {
	if to != "" {
		number, err := strconv.Atoi(strings.TrimPrefix(to, "v"))
		if err != nil || number < 1 {
			return 0, fmt.Errorf("%q is not a deploy: name one like v3", to)
		}
		return number, nil
	}
	on, ok := onTerminal(ctx)
	if yes || !ok {
		return 0, nil
	}
	deploys, err := rollbackDeploys(ctx, server, app, os.Stderr)
	if err != nil {
		return 0, err
	}
	return pickDeploy(ctx, on, app, deploys, time.Now())
}

func rollbackDeploys(ctx context.Context, server, app string, stderr io.Writer) ([]daemon.RollbackDeploy, error) {
	var deploys []daemon.RollbackDeploy
	err := sshAnswer(ctx, server, []string{"rollback-deploys", app}, nil, stderr, &deploys)
	return deploys, err
}

func pickDeploy(ctx context.Context, on tty, app string, deploys []daemon.RollbackDeploy, now time.Time) (int, error) {
	choices, cursor := deployChoices(deploys, now)
	if cursor < 0 {
		return 0, fmt.Errorf("%s has no older deploy to go back to", app)
	}
	index, err := on.pick(ctx, "Go back to which deploy?", choices, cursor)
	if err != nil {
		return 0, err
	}
	return deploys[index].Number, nil
}

func deployChoices(deploys []daemon.RollbackDeploy, now time.Time) (choices []terminal.Choice, cursor int) {
	cursor = -1
	for index, d := range deploys {
		hint := []string{human.Ago(d.At, now)}
		if what := d.What(); what != "" {
			hint = append(hint, what)
		}
		switch {
		case d.Live:
			hint = append(hint, terminal.State("live"))
		case d.Before:
			hint = append(hint, terminal.Muted.Render("the one before"))
			cursor = index
		}
		choices = append(choices, terminal.Choice{Name: "v" + strconv.Itoa(d.Number), Hint: strings.Join(hint, "  ")})
	}
	return choices, cursor
}

func restart(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	app := c.App()
	return onApp(ctx, c, app, func(server string) error {
		result, err := streamDeploy(ctx, server, []string{"restart", app}, nil, stdout, "starting "+app)
		if err != nil {
			return err
		}
		done(stdout, "%s runs v%d", app, result.Deploy)
		return nil
	})
}

func stop(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	app := c.App()
	return onApp(ctx, c, app, func(server string) error {
		if err := sshRun(ctx, server, onServerLine("stop", app), nil, io.Discard, os.Stderr); err != nil {
			return err
		}
		done(stdout, "%s is stopped. It stays stopped after a reboot, until `%s app start --app %s --server %s`", app, build.Name, app, server)
		return nil
	})
}

func logs(ctx context.Context, c *Call) error {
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
		return streamLogs(ctx, c, server, app, tail, follow)
	})
}

func streamLogs(ctx context.Context, c *Call, server, app string, tail int, follow bool) error {
	stdout := c.Stdout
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
	return sshRun(ctx, server, onServerLine(command...), nil, stdout, stderr)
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
		cmd := sshCommand(ctx, server, asRoot(onServerLine(line...)), tty)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, raw(stdout), os.Stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return err
		}
		return execExitError(ctx, server, exit.ExitCode())
	})
}

func execExitError(ctx context.Context, server string, code int) error {
	switch code {
	case otherVersionCode:
		if info, err := probe(ctx, server); err == nil && info.version != build.Version {
			return otherVersion(server)
		}
	case notFound:
		if info, err := probe(ctx, server); err == nil && info.version == "" {
			return noMoin(server)
		}
	case noSudo:
		var exit *exec.ExitError
		if err := sshCommand(ctx, server, asRoot("true"), false).Run(); errors.As(err, &exit) && exit.ExitCode() == noSudo {
			return noSudoError(server)
		}
	}
	return exitCode(code)
}

func appState(w io.Writer, app daemon.AppStatus) string {
	return badge(w, terminal.State(app.State()), app.State())
}

func compose(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	app := c.App()
	return onApp(ctx, c, app, func(server string) error {
		var file daemon.Compose
		if err := sshAnswer(ctx, server, []string{"compose", app}, nil, os.Stderr, &file); err != nil {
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

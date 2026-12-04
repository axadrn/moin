// Package cli is `moin <command>`. The CLI on your laptop does its work
// on your servers over SSH, where moin runs as `moin here …`.
package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/style"
)

// usageTagline is the first line of the help, after the name.
const usageTagline = "your app on your server. Backups checked every day."

// usageFooter is the end of the help, under the commands.
const usageFooter = `A server is known by its own name, like web-1. moin servers add
<user@host> adds it to this laptop. A command for one app names it, and
its server: moin logs --app shop --server web-1. A command for one
server names it: moin secure --server web-1. On a list, --app and
--server narrow it. Every reading command takes --json. Every command
shows its flags with --help.

Docs: https://moin.run/docs`

// usageColumn is where the descriptions of the help start. A longer
// command gets its description on the next line.
const usageColumn = 31

// help is `moin help`: the help, or with --json the table of commands.
func help(args []string, stdout io.Writer) error {
	flags := newFlags("help", "help [--json]").withJSON()
	if err := flags.parse(args); err != nil {
		return err
	}
	if flags.json() {
		return printJSON(stdout, commandTable)
	}
	printUsage(stdout)
	return nil
}

// printUsage writes the help from the table of commands: group names
// bold, commands in one column, descriptions muted after it.
func printUsage(w io.Writer) {
	fmt.Fprintln(w, style.Mark.Render(build.Name)+"  "+usageTagline)
	for _, group := range commandTable {
		fmt.Fprintln(w)
		if group.Name != "" {
			fmt.Fprintln(w, style.Bold.Render(group.Name))
		}
		for _, row := range group.Commands {
			name := strings.TrimSpace(row.Words + " " + row.Args)
			if name == "" {
				name = build.Name
			}
			if len(name)+2 >= usageColumn {
				fmt.Fprintln(w, "  "+name)
				fmt.Fprintln(w, strings.Repeat(" ", usageColumn)+style.Muted.Render(row.Does))
				continue
			}
			fmt.Fprintln(w, "  "+name+strings.Repeat(" ", usageColumn-2-len(name))+style.Muted.Render(row.Does))
		}
	}
	fmt.Fprintln(w)
	for line := range strings.Lines(usageFooter) {
		fmt.Fprintln(w, style.Muted.Render(strings.TrimSuffix(line, "\n")))
	}
}

// Run runs one command and returns the exit code.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), stopSignals...)
	defer stop()

	stdout, stderr = terminal(stdout), terminal(stderr)
	if checksUpdates(args) && isTTY(stderr) {
		defer warnNewer(stderr, askNewer(ctx))
	}
	err := run(ctx, args, stdin, stdout)
	onServer := len(args) > 0 && args[0] == "here"
	var help helpError
	var code exitCode
	var other calledOther
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case errors.As(err, &help):
		help.print(stdout)
		return 0
	case errors.Is(err, errStopped):
		// The cursor waits behind the question.
		fmt.Fprintln(stderr)
	case ctx.Err() != nil && !onServer:
		// Ctrl-C ends the ssh session, not the work on the server.
		fmt.Fprintln(stderr)
		printError(stderr, fmt.Errorf("stopped watching. It goes on on the server: `%s`", build.Name))
	case errors.As(err, &code):
		// The command said why itself, on the server.
		return int(code)
	case errors.Is(err, daemon.ErrNoApp) && onServer:
		// Quiet: the CLI looks on your other servers, and says it if none
		// runs the app.
		return noAppCode
	case errors.Is(err, daemon.ErrNeedsYourKey) && onServer:
		// Quiet: the CLI says it, with the command as you typed it.
		return needsKeyCode
	case errors.Is(err, errReported):
	case errors.As(err, &other):
		printError(stderr, fmt.Errorf("%w. Type: `%s`", other, other.line(args)))
	default:
		printError(stderr, err)
	}
	return 1
}

// checksUpdates reports whether the command looks for a newer release
// too: the commands you type on your laptop, not those of a server or
// a watcher.
func checksUpdates(args []string) bool {
	if len(args) == 0 {
		return true
	}
	switch args[0] {
	case "here", "daemon", "unlock", "version", "--version", "update":
		return false
	case "watcher":
		return len(args) == 1 || args[1] != "run" && args[1] != "token"
	}
	return true
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 && isTTY(stdout) && isTerminal(stdin) {
		return openTUI(ctx, stdout)
	}
	if len(args) == 0 || strings.HasPrefix(args[0], "--json") {
		return overview(ctx, "", args, stdout)
	}
	command, rest := args[0], args[1:]
	switch command {
	case "help", "-h", "--help":
		return help(rest, stdout)
	case "version", "--version":
		return version(rest, stdout)
	case "update":
		return update(ctx, rest, stdin, stdout)
	case "servers":
		return servers(ctx, rest, stdin, stdout)
	case "deploy":
		return deploy(ctx, rest, stdin, stdout)
	case "apps":
		return apps(ctx, rest, stdin, stdout)
	case "compose":
		return compose(ctx, rest, stdout)
	case "deploys":
		return deploys(ctx, rest, stdout)
	case "rollback":
		return rollback(ctx, rest, stdin, stdout)
	case "restart", "start", "stop":
		return restart(ctx, command, rest, stdout)
	case "logs":
		return logs(ctx, rest, stdout)
	case "exec":
		return execCommand(ctx, rest, stdin, stdout)
	case "env":
		return env(ctx, rest, stdin, stdout)
	case "domains":
		return domains(ctx, rest, stdin, stdout)
	case "password":
		return password(ctx, rest, stdin, stdout)
	case "sql":
		return sqlCommand(ctx, rest, stdin, stdout)
	case "keys":
		return keys(ctx, rest, stdin, stdout)
	case "catalog":
		return catalogList(ctx, rest, stdout)
	case "backups":
		return backups(ctx, rest, stdin, stdout)
	case "backup":
		if verb, _ := verbOf(rest, "app", "server", "to", "db", "out", "key-file"); verb == "download" {
			return fmt.Errorf("%s backup download does not exist. Download a copy: `%s backups download --app <app> --server <server> --copy <copy>`", build.Name, build.Name)
		}
		return fmt.Errorf("%s backup does not exist. A copy now: `%s backups add --app <app> --server <server>`", build.Name, build.Name)
	case "restore":
		return fmt.Errorf("%s restore does not exist. Go back to a copy: `%s backups restore --app <app> --server <server> --to <copy>`", build.Name, build.Name)
	case "bucket":
		switch verb, _ := verbOf(rest, "server", "bucket", "endpoint", "region", "path", "access-key", "public"); verb {
		case "set":
			return fmt.Errorf("%s bucket set does not exist. Set the bucket: `%s backups set --server <server> --bucket <name>`", build.Name, build.Name)
		case "key":
			return fmt.Errorf("%s bucket key does not exist. A new backup key: `%s backups set --server <server> --new-key`. Or one you have: `%s backups set --server <server> --public-key <age1pq1…>`", build.Name, build.Name, build.Name)
		case "confirm":
			return fmt.Errorf("%s bucket confirm does not exist. Confirm your backup key: `%s backups confirm --server <server>`", build.Name, build.Name)
		}
		return fmt.Errorf("%s bucket does not exist. Where the copies go: `%s backups --server <server>`", build.Name, build.Name)
	case "alerts":
		return alerts(ctx, rest, stdin, stdout)
	case "secure":
		return secure(ctx, rest, stdin, stdout)
	case "unlock":
		return unlock(ctx, rest, stdout)
	case "follow":
		return follow(ctx, rest, stdin, stdout)
	case "registry":
		return registry(ctx, rest, stdin, stdout)
	case "knocks":
		return knocks(ctx, rest, stdout)
	case "watcher":
		return watcherCommand(ctx, rest, stdin, stdout)
	case "here":
		return here(ctx, rest, stdin, stdout)
	case "daemon":
		return daemonCommand(ctx, rest, stdin, stdout)
	}
	if near := nearCommand(command); near != "" {
		return fmt.Errorf("unknown command %q. Did you mean `%s %s`?", command, build.Name, near)
	}
	return fmt.Errorf("unknown command %q. Run `%s help` for all of them", command, build.Name)
}

// nearCommand is the command of the help that is one or two typos
// away from typed, like deploy for deplyo, or "" when none is.
func nearCommand(typed string) string {
	best, bestDistance := "", 3
	for _, group := range commandTable {
		for _, row := range group.Commands {
			command, _, _ := strings.Cut(row.Words, " ")
			if command == "" {
				continue
			}
			if distance := typos(typed, command); distance < bestDistance {
				best, bestDistance = command, distance
			}
		}
	}
	return best
}

// typos is how many letters to add, remove, change or swap to turn a
// into b.
func typos(a, b string) int {
	// row[j] is the distance of the a so far to b[:j].
	before := make([]int, len(b)+1)
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	var earlier []int
	for i := 1; i <= len(a); i++ {
		earlier, before, row = before, row, make([]int, len(b)+1)
		row[0] = i
		for j := 1; j <= len(b); j++ {
			change := 1
			if a[i-1] == b[j-1] {
				change = 0
			}
			row[j] = min(before[j]+1, row[j-1]+1, before[j-1]+change)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				row[j] = min(row[j], earlier[j-2]+1)
			}
		}
	}
	return row[len(b)]
}

// noArguments parses the flags of a command that takes none, so --help
// shows its usage instead of running it.
func noArguments(command string, args []string) error {
	flags := newFlags(command, command)
	if err := flags.parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return flags.wrong()
	}
	return nil
}

// stopSignals stop a run: Ctrl-C, a kill, a closed terminal.
var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}

// errStopped is Ctrl-C while a question waits for its answer.
var errStopped = errors.New("stopped")

// readLine reads one line and trims it. Ctrl-C stops the wait.
func readLine(stdin io.Reader) (string, error) {
	return untilStopped(func() (string, error) {
		line, err := bufio.NewReader(stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimSpace(line), nil
	})
}

// untilStopped waits for read, or for Ctrl-C, which says errStopped. A
// read from a terminal does not end on Ctrl-C by itself. The read left
// waiting ends with the run.
func untilStopped(read func() (string, error)) (string, error) {
	stopped, stop := signal.NotifyContext(context.Background(), stopSignals...)
	defer stop()
	type answer struct {
		text string
		err  error
	}
	answered := make(chan answer, 1)
	go func() {
		text, err := read()
		answered <- answer{text, err}
	}()
	select {
	case got := <-answered:
		return got.text, got.err
	case <-stopped.Done():
		return "", errStopped
	}
}

// daemonCommand is `moin daemon` on a server, and `moin daemon uninstall`.
func daemonCommand(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	dir := daemon.StateDir()
	if len(args) > 0 && args[0] == "uninstall" {
		return uninstallDaemon(ctx, dir, args[1:], stdin, stdout)
	}
	if err := noArguments("daemon", args); err != nil {
		return err
	}
	return daemon.Run(ctx, dir)
}

// uninstallDaemon removes moin from this server and says what stays.
func uninstallDaemon(ctx context.Context, dir string, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("daemon uninstall", "daemon uninstall [--apps] [--yes]").withYes()
	withApps := flags.Bool("apps", false, flags.does("apps"))
	if err := flags.parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return flags.wrong()
	}
	question := "Remove " + build.Name + " from this server? The apps keep running."
	if *withApps {
		question = "Remove " + build.Name + " and every app on this server with its data? This cannot be undone."
	}
	if err := confirm(stdin, stdout, flags.yes(), question); err != nil {
		return err
	}
	kept, err := daemon.Uninstall(ctx, dir, *withApps, func(format string, args ...any) { step(stdout, format, args...) })
	if err != nil {
		return err
	}
	done(stdout, "%s is removed from this server", build.Name)
	if len(kept) > 0 {
		fmt.Fprintln(stdout, "  "+style.Muted.Render("Still here: "+strings.Join(kept, "; ")+"."))
	}
	if !*withApps {
		hint(stdout, "Remove the apps and their data too, as root, with", build.Name+" daemon uninstall --apps")
	}
	return nil
}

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
	"slices"
	"strings"
	"syscall"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

const usageTagline = "your app on your server. Backups checked every day."

const usageFooter = `A server is known by its own name, like web-1. ` + build.Name + ` server add
<user@host> adds it to this computer. A command for one app names
it, and its server: ` + build.Name + ` app logs --app shop --server web-1. A
command for one server names it: ` + build.Name + ` server secure --server
web-1. Left out on a terminal, ` + build.Name + ` asks. On a list, --app and
--server narrow it. Every reading command takes --json. Every
command shows its flags with --help.

Docs: https://moin.run/docs`

const usageColumn = 31

func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), stopSignals...)
	defer stop()

	stdout, stderr = colors(stdout), colors(stderr)
	if canAsk(stdin, stdout) {
		ctx = withTerminal(ctx, stdin, stdout)
	}
	if asks := openWire(); asks != nil {
		ctx = context.WithValue(ctx, terminalKey{}, tty{out: stdout, wire: asks})
	}
	if checksUpdates(args) && isTTY(stderr) {
		defer warnNewer(stderr, askNewer(ctx))
	}
	err := run(ctx, args, stdin, stdout)
	onServer := len(args) > 0 && args[0] == "here"
	var code exitCode
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errStopped):
		fmt.Fprintln(stderr)
	case ctx.Err() != nil && !onServer:
		fmt.Fprintln(stderr)
		printError(stderr, fmt.Errorf("stopped watching. It goes on on the server: `%s`", build.Name))
	case errors.As(err, &code):
		return int(code)
	case errors.Is(err, daemon.ErrNoApp) && onServer:
		return noAppCode
	case errors.Is(err, daemon.ErrNeedsYourKey) && onServer:
		return needsKeyCode
	case errors.Is(err, errReported):
	default:
		printError(stderr, err)
	}
	return 1
}

func checksUpdates(args []string) bool {
	if len(args) == 0 {
		return true
	}
	switch args[0] {
	case "here", "daemon", "web", "version", "--version", "update":
		return false
	}
	return true
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 && isTTY(stdout) && isTerminal(stdin) {
		return openTUI(ctx, stdout)
	}
	if len(args) > 0 {
		switch args[0] {
		case "here":
			return here(ctx, args[1:], stdin, stdout)
		case "daemon":
			if len(args) == 1 {
				return daemon.Run(ctx, daemon.StateDir())
			}
		case "-h", "--help":
			args = append([]string{helpThing.Name}, args[1:]...)
		case "--version":
			args = append([]string{versionThing.Name}, args[1:]...)
		}
	}
	thing, rest, err := findThing(args)
	if err != nil {
		return err
	}
	alone := len(thing.Actions) == 1 && thing.Actions[0].Name == ""
	if len(rest) > 0 && (rest[0] == "-h" || rest[0] == "--help") && !alone {
		printThing(stdout, thing)
		return nil
	}
	action, rest, err := findAction(thing, rest)
	if err != nil {
		return err
	}
	c, err := parse(thing, action, rest, stdin, stdout)
	if errors.Is(err, flag.ErrHelp) {
		printAction(stdout, c)
		return nil
	}
	if err != nil {
		return err
	}
	if thing.Name == helpThing.Name {
		return help(c)
	}
	if thing.Name == webThing.Name {
		return runWeb(ctx, c)
	}
	if action.Check != nil {
		if err := action.Check(c); err != nil {
			return err
		}
	}
	if err := askMissing(ctx, c); err != nil {
		return err
	}
	return action.Run(ctx, c)
}

func findThing(args []string) (Thing, []string, error) {
	name := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, args = args[0], args[1:]
	}
	for _, thing := range things {
		if thing.Name == name {
			return thing, args, nil
		}
	}
	if near := suggestion(name); near != "" {
		return Thing{}, nil, fmt.Errorf("unknown command %q. Did you mean `%s %s`?", name, build.Name, near)
	}
	return Thing{}, nil, fmt.Errorf("unknown command %q. Run `%s help` for all of them", name, build.Name)
}

func suggestion(typed string) string {
	best, bestDistance := "", 3
	for _, thing := range things {
		if distance := typos(typed, thing.Name); thing.Name != "" && distance < bestDistance {
			best, bestDistance = thing.Name, distance
		}
		for _, action := range thing.Actions {
			if distance := typos(typed, action.Name); action.Name != "" && distance < bestDistance {
				best, bestDistance = thing.Name+" "+action.Name, distance
			}
		}
	}
	return best
}

func findAction(thing Thing, args []string) (Action, []string, error) {
	if len(args) > 0 && args[0] != "" {
		for _, action := range thing.Actions {
			if action.Name == args[0] {
				return action, args[1:], nil
			}
		}
	}
	list := slices.IndexFunc(thing.Actions, func(action Action) bool { return action.Name == "" })
	typed := len(args) > 0 && !strings.HasPrefix(args[0], "-")
	if list >= 0 && (!typed || thing.Actions[list].Args != "" || len(thing.Actions) == 1) {
		return thing.Actions[list], args, nil
	}
	var names []string
	for _, action := range thing.Actions {
		if action.Name != "" {
			names = append(names, action.Name)
		}
	}
	command := build.Name + " " + thing.Name
	if typed {
		if near := nearest(args[0], names); near != "" {
			return Action{}, nil, fmt.Errorf("`%s` has no such action. Did you mean `%s %s`?", command, command, near)
		}
	}
	return Action{}, nil, fmt.Errorf("`%s` takes %s. See them with `%s --help`", command, strings.Join(names, ", "), command)
}

func nearest(typed string, names []string) string {
	best, bestDistance := "", 3
	for _, name := range names {
		if name == "" {
			continue
		}
		if distance := typos(typed, name); distance < bestDistance {
			best, bestDistance = name, distance
		}
	}
	return best
}

func typos(a, b string) int {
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

func help(c *Call) error {
	if c.JSON() {
		return printJSON(c.Stdout, things)
	}
	fmt.Fprintln(c.Stdout, terminal.Mark.Render(build.Name)+"  "+usageTagline)
	for index, thing := range things {
		if index == 0 || len(thing.Actions) > 1 || len(things[index-1].Actions) > 1 {
			fmt.Fprintln(c.Stdout)
		}
		printActions(c.Stdout, thing)
	}
	fmt.Fprintln(c.Stdout)
	for line := range strings.Lines(usageFooter) {
		fmt.Fprintln(c.Stdout, terminal.Muted.Render(strings.TrimSuffix(line, "\n")))
	}
	return nil
}

func printThing(w io.Writer, thing Thing) {
	fmt.Fprintln(w, terminal.Bold.Render(strings.TrimSpace(build.Name+" "+thing.Name))+"  "+thing.Does)
	fmt.Fprintln(w)
	printActions(w, thing)
	fmt.Fprintln(w)
	fmt.Fprintln(w, terminal.Muted.Render("The flags of each: "+strings.TrimSpace(build.Name+" "+thing.Name)+" <action> --help"))
}

func printActions(w io.Writer, thing Thing) {
	for _, action := range thing.Actions {
		name := strings.TrimSpace(strings.Join([]string{thing.Name, action.Name, action.Args}, " "))
		name = strings.Join(strings.Fields(name), " ")
		if name == "" {
			name = build.Name
		}
		if len(name)+2 >= usageColumn {
			fmt.Fprintln(w, terminal.Item(name, ""))
			fmt.Fprintln(w, terminal.Pad("", usageColumn)+terminal.Muted.Render(action.Does))
			continue
		}
		fmt.Fprintln(w, "  "+terminal.Pad(name, usageColumn-2)+terminal.Muted.Render(action.Does))
	}
}

func printAction(w io.Writer, c *Call) {
	fmt.Fprintln(w, terminal.Bold.Render("Usage")+"  "+c.usage())
	fmt.Fprintln(w, "       "+c.action.Does)
	rows := [][]string{}
	for _, each := range c.action.Flags {
		rows = append(rows, []string{"  --" + strings.TrimSpace(each.Name+" "+each.Value), terminal.Muted.Render(each.Does)})
	}
	if len(rows) == 0 {
		return
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, terminal.Table(nil, rows, 0))
}

var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}

var errStopped = errors.New("stopped")

func readLine(stdin io.Reader) (string, error) {
	return untilStopped(func() (string, error) {
		line, err := bufio.NewReader(stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimSpace(line), nil
	})
}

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

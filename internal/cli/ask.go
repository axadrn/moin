package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

type tty struct {
	in   io.Reader
	out  io.Writer
	wire *wire
}

type terminalKey struct{}

func canAsk(stdin io.Reader, stdout io.Writer) bool {
	out, ok := raw(stdout).(*os.File)
	return ok && isTerminal(stdin) && isTerminal(out) && os.Getenv("CI") == ""
}

func withTerminal(ctx context.Context, in io.Reader, out io.Writer) context.Context {
	return context.WithValue(ctx, terminalKey{}, tty{in: in, out: out})
}

func onStderr(ctx context.Context, stdin io.Reader) context.Context {
	on, _ := onTerminal(ctx)
	on.in, on.out = stdin, colors(os.Stderr)
	if on.wire == nil && !canAsk(stdin, on.out) {
		return context.WithValue(ctx, terminalKey{}, nil)
	}
	return context.WithValue(ctx, terminalKey{}, on)
}

func onTerminal(ctx context.Context) (tty, bool) {
	on, ok := ctx.Value(terminalKey{}).(tty)
	return on, ok
}

func (t tty) ask(ctx context.Context, part terminal.Part) error {
	var err error
	if t.wire != nil {
		err = t.wire.ask(part)
	} else {
		err = terminal.Ask(ctx, t.in, raw(t.out), part)
	}
	fmt.Fprintln(t.out, part.Line())
	if err != nil {
		return errReported
	}
	return nil
}

func (t tty) pick(ctx context.Context, question string, choices []terminal.Choice, cursor int) (int, error) {
	p := &terminal.Picker{Question: question, Choices: choices, Cursor: cursor}
	err := t.ask(ctx, p)
	return p.Picked(), err
}

func (t tty) input(ctx context.Context, question, value string) (string, error) {
	i := &terminal.Input{Question: question, Value: value}
	err := t.ask(ctx, i)
	return strings.TrimSpace(i.Value), err
}

func (t tty) secret(ctx context.Context, question string) (string, error) {
	i := &terminal.Input{Question: question, Hidden: true}
	err := t.ask(ctx, i)
	return strings.TrimSpace(i.Value), err
}

func readSecret(ctx context.Context, stdin io.Reader, question string) (string, error) {
	if on, ok := onTerminal(ctx); ok {
		return on.secret(ctx, question)
	}
	if isTerminal(stdin) {
		return "", fmt.Errorf("%s asks for it only on a terminal, with its output there too. Pipe it in instead", build.Name)
	}
	return readLine(stdin)
}

func confirm(ctx context.Context, yes bool, question string) error {
	if yes {
		return nil
	}
	on, ok := onTerminal(ctx)
	if !ok {
		return fmt.Errorf("%s Answer it on a terminal, or add --yes", question)
	}
	c := &terminal.Confirm{Question: question}
	if err := on.ask(ctx, c); err != nil {
		return err
	}
	if !c.Yes {
		return errReported
	}
	return nil
}

var errNoApp = errors.New("the server does not run the app")

const noAppCode = 98

func askMissing(ctx context.Context, c *Call) error {
	var err error
	switch {
	case slices.Contains(c.action.Needs, "app"):
		_, err = needApp(ctx, c)
	case slices.Contains(c.action.Needs, "server"):
		_, err = needServer(ctx, c)
	}
	if err != nil {
		return err
	}
	return askArgs(ctx, c)
}

func needApp(ctx context.Context, c *Call) (string, error) {
	if app := c.App(); app != "" {
		if err := checkApp(app); err != nil {
			return "", err
		}
	}
	if c.App() == "" || c.Server() == "" {
		if err := missing(ctx, c); err != nil {
			return "", err
		}
	}
	return c.App(), nil
}

func askArgs(ctx context.Context, c *Call) error {
	if strings.HasPrefix(c.action.Args, "-") {
		return nil
	}
	words := strings.Fields(c.action.Args)
	if len(c.Args) > len(words) {
		return c.wrong()
	}
	for _, each := range words[len(c.Args):] {
		if !strings.HasPrefix(each, "<") {
			return nil
		}
		on, ok := onTerminal(ctx)
		if !ok {
			return c.wrong()
		}
		name := strings.Trim(each, "<>")
		ask := c.action.Asks[len(c.Args)]
		ask.Question = strings.ReplaceAll(ask.Question, "<app>", c.App())
		ask.Value = offered(ask.Value)
		answer, err := on.word(ctx, name, ask)
		if err != nil {
			return err
		}
		if answer == "" {
			return fmt.Errorf("no %s, nothing changed", name)
		}
		c.Args = append(c.Args, answer)
	}
	return nil
}

func offered(value string) string {
	file, err := fromHome(value)
	if err != nil {
		return ""
	}
	if _, err := os.Stat(file); strings.HasPrefix(value, "~/") && err != nil {
		return ""
	}
	return value
}

func fromHome(file string) (string, error) {
	rest, found := strings.CutPrefix(file, "~/")
	if !found {
		return file, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, rest), nil
}

func (t tty) word(ctx context.Context, name string, ask Ask) (string, error) {
	names := strings.Split(name, "|")
	if len(names) == 1 {
		return t.input(ctx, ask.Question, ask.Value)
	}
	var choices []terminal.Choice
	for _, each := range names {
		choices = append(choices, terminal.Choice{Name: each})
	}
	index, err := t.pick(ctx, ask.Question, choices, 0)
	if err != nil {
		return "", err
	}
	return names[index], nil
}

func checkApp(name string) error {
	if !protocol.ValidAppName(name) {
		return fmt.Errorf("%q is not an app name: lowercase letters, digits and dashes", name)
	}
	return nil
}

func missing(ctx context.Context, c *Call) error {
	servers, err := loadServers()
	if err != nil {
		return err
	}
	if len(servers) == 0 {
		return fmt.Errorf("no server yet. Add one: `%s server add <user@host>`", build.Name)
	}
	if server := c.Server(); server != "" {
		servers = []string{server}
	}
	on, ok := onTerminal(ctx)
	if !ok {
		return stopMissing(c, servers, askServers(ctx, servers))
	}
	var rows []serverRow
	_ = task(on.out, "asking your servers", func() error {
		rows = askServers(ctx, servers)
		return nil
	})
	return pickMissing(ctx, on, c, rows)
}

func pickMissing(ctx context.Context, on tty, c *Call, rows []serverRow) error {
	app := c.App()
	if c.Server() != "" {
		c.set("server", rows[0].server)
	} else {
		server, err := pickServer(ctx, on, rows, app)
		if err != nil {
			return err
		}
		c.set("server", server)
		rows = slices.DeleteFunc(rows, func(row serverRow) bool { return row.server != server })
	}
	if app == "" {
		row := rows[0]
		if row.err != nil || (len(row.status.Apps) == 0 && c.newApp == nil) {
			return stopMissing(c, []string{row.server}, rows)
		}
		picked, err := pickApp(ctx, on, row.status.Apps, c.newApp)
		if err != nil {
			return err
		}
		c.set("app", picked)
	}
	step(on.out, "`%s`", c.line(c.App(), c.Server(), len(c.Args)))
	return nil
}

func pickServer(ctx context.Context, on tty, rows []serverRow, app string) (string, error) {
	var choices []terminal.Choice
	for _, row := range rows {
		hint := terminal.Muted.Render(human.Counted(len(row.status.Apps), "app", "apps"))
		switch {
		case row.err != nil:
			hint = terminal.Danger.Render(unreachable(row.err))
		case slices.ContainsFunc(row.status.Apps, func(each daemon.AppStatus) bool { return each.Name == app }):
			hint = terminal.Muted.Render("runs " + app)
		}
		choices = append(choices, terminal.Choice{Name: row.server, Hint: hint})
	}
	index, err := on.pick(ctx, "Which server?", choices, 0)
	if err != nil {
		return "", err
	}
	return choices[index].Name, nil
}

const newAppRow = "+ New app"

func pickApp(ctx context.Context, on tty, apps []daemon.AppStatus, newApp *string) (string, error) {
	var choices []terminal.Choice
	if newApp != nil {
		choices = append(choices, terminal.Choice{Name: newAppRow, Always: true})
	}
	for _, each := range apps {
		choices = append(choices, terminal.Choice{Name: each.Name, Hint: appState(on.out, each)})
	}
	p := &terminal.Picker{Question: "Which app?", Choices: choices}
	if err := on.ask(ctx, p); err != nil {
		return "", err
	}
	if picked := choices[p.Picked()]; picked.Name != newAppRow {
		return picked.Name, nil
	}
	name := cmp.Or(p.Typed(), *newApp)
	for {
		var err error
		if name, err = on.input(ctx, "Name of the new app?", name); err != nil {
			return "", err
		}
		if err := checkApp(name); err != nil {
			warn(on.out, err.Error())
			continue
		}
		if !slices.ContainsFunc(apps, func(each daemon.AppStatus) bool { return each.Name == name }) {
			return name, nil
		}
		update := &terminal.Confirm{Question: name + " runs there already. Update it?"}
		if err := on.ask(ctx, update); err != nil || update.Yes {
			return name, err
		}
	}
}

func stopMissing(c *Call, servers []string, rows []serverRow) error {
	app, server := c.App(), c.Server()
	line := c.line(cmp.Or(app, "<app>"), cmp.Or(server, "<server>"), len(c.Args))
	var apps, names, runs, silent []string
	for _, row := range rows {
		if row.err != nil {
			silent = append(silent, row.server)
		}
		for _, each := range row.status.Apps {
			apps = append(apps, each.Name+" on "+row.server)
			names = append(names, each.Name)
			if each.Name == app {
				runs = append(runs, row.server)
			}
		}
	}
	var why string
	switch {
	case app != "" && len(runs) > 0:
		why = fmt.Sprintf("which server? Type: `%s`. %s runs on %s", line, app, strings.Join(runs, ", "))
	case app != "":
		why = fmt.Sprintf("which server? Type: `%s`. Yours: %s", line, strings.Join(servers, ", "))
	case server != "" && len(names) > 0:
		why = fmt.Sprintf("which app? Type: `%s`. Apps on %s: %s", line, server, strings.Join(names, ", "))
	case server != "":
		why = fmt.Sprintf("which app? Type: `%s`", line)
	case len(apps) > 0:
		why = fmt.Sprintf("%s %s needs --app and --server. Type: `%s`. Your apps: %s", build.Name, c.name, line, strings.Join(apps, ", "))
	default:
		why = fmt.Sprintf("%s %s needs --app and --server. Type: `%s`", build.Name, c.name, line)
	}
	if len(apps) == 0 && len(silent) == 0 && app == "" {
		why += ". No app runs there yet"
	}
	if len(apps) == 0 && app == "" && server == "" {
		why += ". Your servers: " + strings.Join(servers, ", ")
	}
	if len(silent) > 0 {
		why += ". " + strings.Join(silent, ", ") + " did not answer"
	}
	return errors.New(why)
}

func onApp(ctx context.Context, c *Call, app string, do func(server string) error) error {
	server := c.Server()
	err := do(server)
	if !errors.Is(err, errNoApp) {
		return err
	}
	others, _ := loadServers()
	others = slices.DeleteFunc(others, func(each string) bool { return each == server })
	var runs []string
	for _, row := range askServers(ctx, others) {
		for _, each := range row.status.Apps {
			if each.Name == app {
				runs = append(runs, row.server)
			}
		}
	}
	if len(runs) == 0 {
		return fmt.Errorf("%s does not run %s, and no other server of yours does. See every app with `%s app`", server, app, build.Name)
	}
	return fmt.Errorf("%s does not run %s. %s runs on %s. Type: `%s`", server, app, app, strings.Join(runs, ", "), c.line(app, runs[0], len(c.Args)))
}

func eachApp(ctx context.Context, c *Call, do func(server, app string) error) error {
	if len(c.Args) > 0 {
		return c.wrong()
	}
	app, server := c.App(), c.Server()
	if app != "" {
		if err := checkApp(app); err != nil {
			return err
		}
	}
	if app != "" && server != "" {
		return onApp(ctx, c, app, func(server string) error { return do(server, app) })
	}
	servers := []string{server}
	if server == "" {
		var err error
		if servers, err = loadServers(); err != nil {
			return err
		}
	}
	answered, apps, failed := 0, 0, 0
	for _, row := range askServers(ctx, servers) {
		if row.err != nil {
			printError(os.Stderr, row.err)
			continue
		}
		answered++
		for _, each := range row.status.Apps {
			if app != "" && each.Name != app {
				continue
			}
			apps++
			if err := do(row.server, each.Name); err != nil {
				failed++
				printError(os.Stderr, fmt.Errorf("%s on %s: %w", each.Name, row.server, err))
			}
		}
	}
	if (answered == 0 && len(servers) > 0) || (apps > 0 && failed == apps) {
		return errReported
	}
	return nil
}

func listTarget(server, app string, many bool) string {
	if many {
		return "--app <app> --server <server>"
	}
	return "--app " + app + " --server " + server
}

func noApps(c *Call, what string) string {
	app, server := c.App(), c.Server()
	switch {
	case app != "" && server != "":
		return fmt.Sprintf("%s does not run %s.", server, app)
	case app != "":
		return fmt.Sprintf("No server of yours runs %s.", app)
	case server != "":
		return fmt.Sprintf("%s runs no app yet, so no %s.", server, what)
	}
	return "No apps yet, so no " + what + "."
}

func needServer(ctx context.Context, c *Call) (string, error) {
	server := c.Server()
	if server == "" {
		servers, err := loadServers()
		if err != nil {
			return "", err
		}
		if len(servers) == 0 {
			return "", fmt.Errorf("no server yet. Add one: `%s server add <user@host>`", build.Name)
		}
		on, ok := onTerminal(ctx)
		if ok {
			var choices []terminal.Choice
			for _, name := range servers {
				choices = append(choices, terminal.Choice{Name: name})
			}
			index, err := on.pick(ctx, "Which server?", choices, 0)
			if err != nil {
				return "", err
			}
			server = servers[index]
			c.set("server", server)
			step(on.out, "`%s`", c.line("", server, len(c.Args)))
			return server, nil
		}
		return "", fmt.Errorf("%s %s needs --server. Type: `%s`. Yours: %s", build.Name, c.name, c.line("", "<server>", len(c.Args)), strings.Join(servers, ", "))
	}
	return server, nil
}

func listedServer(first string, many int) string {
	if many > 1 {
		return "<server>"
	}
	return first
}

func listServers(c *Call) ([]string, error) {
	if len(c.Args) > 0 {
		return nil, c.wrong()
	}
	if server := c.Server(); server != "" {
		return []string{server}, nil
	}
	return loadServers()
}

func eachServer[T any](ctx context.Context, c *Call, args []string, do func(server string, answer T)) error {
	servers, err := listServers(c)
	if err != nil {
		return err
	}
	answers := make([]T, len(servers))
	errs := make([]error, len(servers))
	var wait sync.WaitGroup
	for i, server := range servers {
		wait.Go(func() {
			if len(servers) == 1 {
				errs[i] = sshJSON(ctx, server, args, nil, &answers[i])
			} else {
				errs[i] = quietJSON(ctx, server, args, &answers[i])
			}
		})
	}
	wait.Wait()
	if len(servers) == 1 && errs[0] != nil {
		return errs[0]
	}
	answered := 0
	for i, server := range servers {
		if errors.As(errs[i], new(exitCode)) {
			errs[i] = fmt.Errorf("%s did not answer. See why: `%s`", server, c.line("", server, 0))
		}
		if errs[i] != nil {
			printError(os.Stderr, errs[i])
			continue
		}
		answered++
		do(server, answers[i])
	}
	if answered == 0 && len(servers) > 0 {
		return errReported
	}
	return nil
}

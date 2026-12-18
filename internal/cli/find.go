package cli

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

var errNoApp = errors.New("the server does not run the app")

const noAppCode = 98

func (f *flagSet) withServer() *flagSet {
	f.serverFlag = f.String("server", "", flagServer.Does)
	return f
}

func (f *flagSet) withApp() *flagSet {
	f.appFlag = f.String("app", "", flagApp.Does)
	return f.withServer()
}

func (f *flagSet) serverNamed() string {
	if f.serverFlag == nil {
		return ""
	}
	return *f.serverFlag
}

func (f *flagSet) appNamed() string {
	if f.appFlag == nil {
		return ""
	}
	return *f.appFlag
}

func appFlags(ctx context.Context, flags *flagSet, words int) (app string, rest []string, err error) {
	if flags.NArg() > words {
		return "", nil, flags.wrong()
	}
	app, server := flags.appNamed(), flags.serverNamed()
	if app != "" {
		if err := checkApp(app); err != nil {
			return "", nil, err
		}
	}
	if app == "" || server == "" {
		if err := missing(ctx, flags); err != nil {
			return "", nil, err
		}
	}
	return flags.appNamed(), flags.Args(), nil
}

func checkApp(name string) error {
	if !protocol.ValidAppName(name) {
		return fmt.Errorf("%q is not an app name: lowercase letters, digits and dashes", name)
	}
	return nil
}

func missing(ctx context.Context, flags *flagSet) error {
	servers, err := loadServers()
	if err != nil {
		return err
	}
	if len(servers) == 0 {
		return fmt.Errorf("no server yet. Add one: `%s servers add <user@host>`", build.Name)
	}
	if server := flags.serverNamed(); server != "" {
		servers = []string{server}
	}
	on, ok, err := asking(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return stopMissing(flags, servers, askServers(ctx, servers))
	}
	var rows []serverRow
	_ = task(on.out, "asking your servers", func() error {
		rows = askServers(ctx, servers)
		return nil
	})
	return pickMissing(ctx, on, flags, rows)
}

func pickMissing(ctx context.Context, on tty, flags *flagSet, rows []serverRow) error {
	app := flags.appNamed()
	if flags.serverNamed() != "" {
		_ = flags.Set("server", rows[0].server)
	} else {
		server, err := pickServer(ctx, on, rows, app)
		if err != nil {
			return err
		}
		_ = flags.Set("server", server)
		rows = slices.DeleteFunc(rows, func(row serverRow) bool { return row.server != server })
	}
	if app == "" {
		row := rows[0]
		if row.err != nil || (len(row.status.Apps) == 0 && flags.newApp == nil) {
			return stopMissing(flags, []string{row.server}, rows)
		}
		picked, err := pickApp(ctx, on, row.status.Apps, flags.newApp)
		if err != nil {
			return err
		}
		_ = flags.Set("app", picked)
	}
	step(on.out, "`%s`", flags.line(flags.appNamed(), flags.serverNamed(), flags.NArg()))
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

func stopMissing(flags *flagSet, servers []string, rows []serverRow) error {
	app, server := flags.appNamed(), flags.serverNamed()
	line := flags.line(cmp.Or(app, "<app>"), cmp.Or(server, "<server>"), flags.NArg())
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
		why = fmt.Sprintf("%s %s needs --app and --server. Type: `%s`. Your apps: %s", build.Name, flags.Name(), line, strings.Join(apps, ", "))
	default:
		why = fmt.Sprintf("%s %s needs --app and --server. Type: `%s`", build.Name, flags.Name(), line)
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

func (f *flagSet) line(app, server string, words int) string {
	parts := append([]string{build.Name, f.Name()}, f.placeholders(words, app == "")...)
	if app != "" {
		if checkApp(app) != nil {
			app = "<app>"
		}
		parts = append(parts, "--app", app)
	}
	parts = append(parts, "--server", server)
	f.Visit(func(each *flag.Flag) {
		onOff, isOnOff := each.Value.(interface{ IsBoolFlag() bool })
		switch {
		case each.Name == "app" || each.Name == "server":
		case isOnOff && onOff.IsBoolFlag():
			if each.Value.String() == "true" {
				parts = append(parts, "--"+each.Name)
			}
		default:
			parts = append(parts, "--"+each.Name, f.valueOf(each.Name))
		}
	})
	if len(f.command) > 0 {
		parts = append(parts, "--", "<command>")
	}
	return strings.Join(parts, " ")
}

func (f *flagSet) lineWith(app, server string, needs ...string) string {
	line := f.line(app, server, 0)
	for _, name := range needs {
		given := false
		f.Visit(func(each *flag.Flag) { given = given || each.Name == name })
		if !given {
			line += " --" + name + " " + f.valueOf(name)
		}
	}
	return line
}

func (f *flagSet) placeholders(words int, fill bool) []string {
	var needs []string
	for _, group := range commandTable {
		for _, row := range group.Commands {
			fields := strings.Fields(row.Args)
			if row.Words != f.Name() || strings.HasPrefix(row.Args, "-") {
				continue
			}
			if len(fields) == words {
				return fields
			}
			if fill && len(fields) > words && needs == nil && !strings.HasPrefix(row.Args, "[") {
				needs = fields
			}
		}
	}
	if needs != nil {
		return needs
	}
	return slices.Repeat([]string{"<…>"}, words)
}

func (f *flagSet) valueOf(name string) string {
	if row := f.row(); row != nil {
		for _, each := range row.Flags {
			if each.Name == name && each.Value != "" {
				return each.Value
			}
		}
	}
	return "<…>"
}

func onApp(ctx context.Context, flags *flagSet, app string, do func(server string) error) error {
	server := flags.serverNamed()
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
		return fmt.Errorf("%s does not run %s, and no other server of yours does. See every app with `%s apps`", server, app, build.Name)
	}
	return fmt.Errorf("%s does not run %s. %s runs on %s. Type: `%s`", server, app, app, strings.Join(runs, ", "), flags.line(app, runs[0], flags.NArg()))
}

func eachApp(ctx context.Context, flags *flagSet, do func(server, app string) error) error {
	if flags.NArg() > 0 {
		return flags.wrong()
	}
	app, server := flags.appNamed(), flags.serverNamed()
	if app != "" {
		if err := checkApp(app); err != nil {
			return err
		}
	}
	if app != "" && server != "" {
		return onApp(ctx, flags, app, func(server string) error { return do(server, app) })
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

func noApps(flags *flagSet, what string) string {
	app, server := flags.appNamed(), flags.serverNamed()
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

func serverFlags(ctx context.Context, flags *flagSet, words int) (server string, rest []string, err error) {
	if flags.NArg() > words {
		return "", nil, flags.wrong()
	}
	server = flags.serverNamed()
	if server == "" {
		servers, err := loadServers()
		if err != nil {
			return "", nil, err
		}
		if len(servers) == 0 {
			return "", nil, fmt.Errorf("no server yet. Add one: `%s servers add <user@host>`", build.Name)
		}
		on, ok, err := asking(ctx)
		if err != nil {
			return "", nil, err
		}
		if ok {
			var choices []terminal.Choice
			for _, name := range servers {
				choices = append(choices, terminal.Choice{Name: name})
			}
			index, err := on.pick(ctx, "Which server?", choices, 0)
			if err != nil {
				return "", nil, err
			}
			server = servers[index]
			_ = flags.Set("server", server)
			step(on.out, "`%s`", flags.line("", server, flags.NArg()))
			return server, flags.Args(), nil
		}
		return "", nil, fmt.Errorf("%s %s needs --server. Type: `%s`. Yours: %s", build.Name, flags.Name(), flags.line("", "<server>", flags.NArg()), strings.Join(servers, ", "))
	}
	return server, flags.Args(), nil
}

func listedServer(first string, many int) string {
	if many > 1 {
		return "<server>"
	}
	return first
}

func listServers(flags *flagSet) ([]string, error) {
	if flags.NArg() > 0 {
		return nil, flags.wrong()
	}
	if server := flags.serverNamed(); server != "" {
		return []string{server}, nil
	}
	return loadServers()
}

func eachServer[T any](ctx context.Context, flags *flagSet, args []string, do func(server string, answer T)) error {
	servers, err := listServers(flags)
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
			errs[i] = fmt.Errorf("%s did not answer. See why: `%s`", server, flags.line("", server, 0))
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

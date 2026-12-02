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
	"github.com/axadrn/moin/protocol"
)

// A command for one app names the app with --app and its server with
// --server, written out, like `moin logs --app shop --server web-1`. A
// command for one server names it with --server, like `moin secure
// --server web-1`. moin never guesses either: not from the folder you are
// in, not from your only server. A missing one stops with the command to
// type and what there is to pick from. On a list both narrow it.

// errNoApp is what a server answers when it does not run the app.
var errNoApp = errors.New("the server does not run the app")

// noAppCode is the exit code of `moin here` for errNoApp.
const noAppCode = 98

// withServer adds --server, which names the server.
func (f *flagSet) withServer() *flagSet {
	f.serverFlag = f.String("server", "", flagServer.Does)
	return f
}

// withApp adds --app and --server.
func (f *flagSet) withApp() *flagSet {
	f.appFlag = f.String("app", "", flagApp.Does)
	return f.withServer()
}

// serverNamed is the server --server named, "" without it. parse made
// sure this laptop has it.
func (f *flagSet) serverNamed() string {
	if f.serverFlag == nil {
		return ""
	}
	return *f.serverFlag
}

// appNamed is the app --app named, "" without it.
func (f *flagSet) appNamed() string {
	if f.appFlag == nil {
		return ""
	}
	return *f.appFlag
}

// appFlags is the app of a command for one app, and the words after the
// command, at most words of them, like the domain of `domains add`.
// --app and --server are both needed: without one it stops.
func appFlags(ctx context.Context, flags *flagSet, words int) (app string, rest []string, err error) {
	if flags.NArg() > words {
		return "", nil, flags.extraWord(words)
	}
	app, server := flags.appNamed(), flags.serverNamed()
	if app != "" {
		if err := checkApp(app); err != nil {
			return "", nil, err
		}
	}
	if app == "" || server == "" {
		return "", nil, missing(ctx, flags)
	}
	return app, flags.Args(), nil
}

// checkApp fails for a name that cannot be an app.
func checkApp(name string) error {
	if !protocol.ValidAppName(name) {
		return fmt.Errorf("%q is not an app name: lowercase letters, digits and dashes", name)
	}
	return nil
}

// extraWord is a word too many, like the app of `moin logs shop`, as
// moin took it before. It never acts: it says the command to type now.
func (f *flagSet) extraWord(words int) error {
	if f.NArg() > words+1 || f.appNamed() != "" || checkApp(f.Arg(0)) != nil {
		return f.wrong()
	}
	line := f.line("<app>", cmp.Or(f.serverNamed(), "<server>"), f.NArg()-1)
	if words == 0 {
		return fmt.Errorf("%s %s takes no word. The app is a flag. Type: `%s`", build.Name, f.Name(), line)
	}
	return fmt.Errorf("%s %s takes the app as a flag, not as a word. Type: `%s`", build.Name, f.Name(), line)
}

// missing stops a command for one app without --app or --server. It
// says the command to type, with what was given, and what to pick from:
// the apps on your servers, or the servers.
func missing(ctx context.Context, flags *flagSet) error {
	app, server := flags.appNamed(), flags.serverNamed()
	line := flags.line(cmp.Or(app, "<app>"), cmp.Or(server, "<server>"), flags.NArg())
	servers, err := loadServers()
	if err != nil {
		return err
	}
	if len(servers) == 0 {
		return fmt.Errorf("no server yet. Add one: `%s servers add <user@host>`", build.Name)
	}
	if server != "" {
		servers = []string{server}
	}
	var apps, names, runs, silent []string
	for _, row := range askServers(ctx, servers) {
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

// line is the command to type. It is built from the command's own
// words, --app unless app is "", --server, and placeholders for
// everything else, like <domain> or --db <name>: it never replays what
// you typed, which may hold a secret. words is how many words came after
// the command. A command for one server, app "", gets the words it needs.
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

// lineWith is line for a command for one app, with the flags it still
// needs added, like --to <copy>. A flag that was given, empty, is in line
// already: it is never added twice.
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

// placeholders stand for the words after the command, from the table of
// commands, like <domain> or "<query>"; <…> where it has none. With fill,
// fewer words than the command needs, like none for `keys rm`, get the
// words it needs, so the line runs: `keys rm <name|fingerprint>`.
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

// valueOf stands for the value of a flag, from the table of commands,
// like <name>; <…> where it has none.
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

// onApp runs do on the server --server names. A server that does not run
// app stops with the servers that do.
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

// eachApp runs do for each app of a list: the one --app and --server
// name, else every app on your servers, or those --app or --server
// narrow it to. A server that does not answer, and an app do fails
// for, are said on stderr: the list shows the others. When no server
// answered, or do failed for every app, it fails too: that is no empty
// list.
func eachApp(ctx context.Context, flags *flagSet, do func(server, app string) error) error {
	if flags.NArg() > 0 {
		return flags.extraWord(0)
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
		// It is said above, per server or per app.
		return errReported
	}
	return nil
}

// listTarget is the --app and --server of a command a list hints at:
// the one app it shows, or placeholders, never one of many.
func listTarget(server, app string, many bool) string {
	if many {
		return "--app <app> --server <server>"
	}
	return "--app " + app + " --server " + server
}

// noApps is what a list says when it found no app: none yet, or none
// that --app or --server name.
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

// serverFlags is the server of a command for one server, which --server
// names, and the words after the command, at most words of them, like
// the file of `keys add`. Without --server it stops with the command to
// type and your servers.
func serverFlags(flags *flagSet, words int) (server string, rest []string, err error) {
	server = flags.serverNamed()
	// A word that is a server, as moin took it before, also when the
	// command takes a word there.
	_, known := serverOf(flags.Arg(0))
	if flags.NArg() > words || server == "" && known {
		return "", nil, flags.serverWord(words)
	}
	if server == "" {
		servers, err := loadServers()
		if err != nil {
			return "", nil, err
		}
		if len(servers) == 0 {
			return "", nil, fmt.Errorf("no server yet. Add one: `%s servers add <user@host>`", build.Name)
		}
		return "", nil, fmt.Errorf("%s %s needs --server. Type: `%s`. Yours: %s", build.Name, flags.Name(), flags.line("", "<server>", flags.NArg()), strings.Join(servers, ", "))
	}
	return server, flags.Args(), nil
}

// noServerWord stops a command whose words are never a server, like the
// url of `watcher connect`, when its first word is one: with --server
// too, moin cannot tell which was meant, and never guesses.
func noServerWord(flags *flagSet) error {
	if _, known := serverOf(flags.Arg(0)); known && flags.serverNamed() != "" {
		return flags.wrong()
	}
	return nil
}

// serverOf is the name of the server word is, by its name or by how
// this laptop reaches it, and whether this laptop has it.
func serverOf(word string) (string, bool) {
	name, err := knownServer(word)
	var other calledOther
	if errors.As(err, &other) {
		return other.name, true
	}
	return name, err == nil
}

// serverWord is the server as a word, like `moin secure web-1`, as moin
// took it before. It never acts: it says the command to type now.
// The word is named only when it is a server of this laptop, by its
// name: anything else typed may hold a secret.
func (f *flagSet) serverWord(words int) error {
	if f.NArg() > words+1 || f.serverNamed() != "" {
		return f.wrong()
	}
	server, known := serverOf(f.Arg(0))
	what := "--server " + server
	if !known {
		server, what = "<server>", "a flag"
	}
	line := f.line("", server, f.NArg()-1)
	if words == 0 {
		return fmt.Errorf("%s %s takes no word. The server is %s. Type: `%s`", build.Name, f.Name(), what, line)
	}
	return fmt.Errorf("%s %s takes the server as %s, not as a word. Type: `%s`", build.Name, f.Name(), what, line)
}

// listedServer is the server a list of servers hints at: the one it
// shows, or a placeholder, never one of many.
func listedServer(first string, many int) string {
	if many > 1 {
		return "<server>"
	}
	return first
}

// listServers is the servers of a list: the one --server names, else
// every server of this laptop.
func listServers(flags *flagSet) ([]string, error) {
	if flags.NArg() > 0 {
		return nil, flags.serverWord(0)
	}
	if server := flags.serverNamed(); server != "" {
		return []string{server}, nil
	}
	return loadServers()
}

// eachServer asks each server of a list `moin here <args>`, all at once,
// and runs do with each answer, in the order of listServers. A server
// that does not answer is said on stderr. One server may ask for a
// password, several never do: their questions would fight over the
// terminal.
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
		// What the server said is on the screen already.
		return errs[0]
	}
	answered := 0
	for i, server := range servers {
		if errors.As(errs[i], new(exitCode)) {
			// moin on the server said why, but quietly: one server shows it.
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
		// No server answered, which is no empty list. It is said above.
		return errReported
	}
	return nil
}

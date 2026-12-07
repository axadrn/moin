package cli

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/terminal"
	"golang.org/x/term"
)

// flagSet is a command's flags. It never prints Go's flag usage: --help
// and -h show the command's own usage line and its flags, a mistake names
// them.
type flagSet struct {
	*flag.FlagSet
	usage      string
	appFlag    *string
	serverFlag *string
	yesFlag    *bool
	jsonFlag   *bool
	// newApp is the name a new app gets in the picker, suggested, for a
	// command that makes one: deploy. Its "Which app?" starts with
	// "+ New app". nil for every other command.
	newApp *string
	// command is what comes after -- for exec, shown at the end of the
	// command to type.
	command []string
}

// newFlags makes the flags of a command. name is the words of the command,
// like "env set", as in the table of commands. usage is the command line
// without the binary name, like "logs [app] [--follow] [--tail 200]".
func newFlags(name, usage string) *flagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	return &flagSet{FlagSet: flags, usage: build.Name + " " + usage}
}

// row is the command's line in the table of commands, or nil for a
// command that is not in it, like `moin here logs` on a server.
func (f *flagSet) row() *commandRow {
	for _, group := range commandTable {
		for index, row := range group.Commands {
			if row.Words == f.Name() {
				return &group.Commands[index]
			}
		}
	}
	return nil
}

// does is what a flag of the command does, from the table of commands, so
// the sentence is written once: `--help` shows it.
func (f *flagSet) does(name string) string {
	if row := f.row(); row != nil {
		for _, each := range row.Flags {
			if each.Name == name {
				return each.Does
			}
		}
	}
	return ""
}

// withYes adds --yes, which skips the question before a destructive step.
func (f *flagSet) withYes() *flagSet {
	f.yesFlag = f.Bool("yes", false, flagYes.Does)
	return f
}

// withJSON adds --json, for scripts and AI tools.
func (f *flagSet) withJSON() *flagSet {
	f.jsonFlag = f.Bool("json", false, flagJSON.Does)
	return f
}

// parse reads flags before, between and after the arguments, so
// `logs my-app --follow` works like `logs --follow my-app`. After
// "--" everything is an argument.
func (f *flagSet) parse(args []string) error {
	if err := f.check(parseAnywhere(f.FlagSet, args), args); err != nil {
		return err
	}
	// An empty --app or --server, like `--server "$SERVER"` with nothing
	// in it, stops: it is never read as left out.
	app, empty := "", ""
	f.Visit(func(each *flag.Flag) {
		if each.Name == "app" {
			app = cmp.Or(each.Value.String(), "<app>")
		}
		if (each.Name == "app" || each.Name == "server") && each.Value.String() == "" {
			empty = each.Name
		}
	})
	if empty != "" {
		// Only a server this laptop has is named.
		server := "<server>"
		if _, err := knownServer(f.serverNamed()); err == nil {
			server = f.serverNamed()
		}
		return fmt.Errorf("--%s is empty. Type: `%s`", empty, f.line(app, server, f.NArg()))
	}
	if f.serverFlag != nil && *f.serverFlag != "" {
		_, err := knownServer(*f.serverFlag)
		return err
	}
	return nil
}

// check turns a parse error into the command's help or a message with its
// usage line. An unknown flag shows as typed, --yes and not Go's -yes,
// with the flags the command has.
func (f *flagSet) check(err error, args []string) error {
	if errors.Is(err, flag.ErrHelp) {
		return helpError{f}
	}
	if err == nil {
		return nil
	}
	name, unknown := strings.CutPrefix(err.Error(), "flag provided but not defined: ")
	if !unknown {
		return usageError(fmt.Sprintf("%s. Usage: `%s`", err, f.usage))
	}
	// Go names it -yes for --yes too.
	if slices.ContainsFunc(args, func(arg string) bool { return arg == "-"+name || strings.HasPrefix(arg, "-"+name+"=") }) {
		name = "-" + name
	}
	row := f.row()
	if row == nil {
		return usageError(name + " does not exist")
	}
	var names []string
	for _, each := range row.Flags {
		names = append(names, "--"+each.Name)
	}
	names = append(names, "--help")
	command := strings.TrimSpace(build.Name + " " + row.Words)
	return usageError(fmt.Sprintf("%s does not exist for %s. Its flags:\n%s", name, command, strings.Join(names, " ")))
}

// wrong is the error of arguments that do not fit the usage line.
func (f *flagSet) wrong() error {
	return usageError(fmt.Sprintf("usage: `%s`", f.usage))
}

// usageError is a command used in a way it does not know: arguments or
// flags. On a server it is most likely a CLI and a server of different versions.
type usageError string

func (e usageError) Error() string { return string(e) }

// yes reports whether --yes was given.
func (f *flagSet) yes() bool { return f.yesFlag != nil && *f.yesFlag }

// json reports whether --json was given.
func (f *flagSet) json() bool { return f.jsonFlag != nil && *f.jsonFlag }

// oneArg is the one argument of a command that takes one, like the new
// server of `servers add root@203.0.113.7` or the app of `moin here logs my-app`.
func (f *flagSet) oneArg() (string, error) {
	if f.NArg() != 1 {
		return "", f.wrong()
	}
	return f.Arg(0), nil
}

// helpError carries the help of a command: Run prints it and exits with 0.
type helpError struct{ flags *flagSet }

func (h helpError) Error() string { return "help" }

// print writes the usage line and the flags.
func (h helpError) print(w io.Writer) {
	fmt.Fprintln(w, terminal.Bold.Render("Usage")+"  "+h.flags.usage)
	rows := [][]string{}
	h.flags.VisitAll(func(each *flag.Flag) {
		text := each.Usage
		if each.DefValue != "" && each.DefValue != "false" && each.DefValue != "0" {
			text += " (default " + each.DefValue + ")"
		}
		rows = append(rows, []string{"  --" + each.Name, terminal.Muted.Render(text)})
	})
	if len(rows) == 0 {
		return
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, terminal.Table(nil, rows, 0))
}

// parseAnywhere parses flags before and after the arguments, so
// `logs my-server --tail 5` works like `logs --tail 5 my-server`. After
// "--" everything is an argument.
func parseAnywhere(flags *flag.FlagSet, args []string) error {
	positional := []string{}
	for len(args) > 0 {
		if err := flags.Parse(args); err != nil {
			return err
		}
		rest := flags.Args()
		used := len(args) - len(rest)
		if used > 0 && args[used-1] == "--" {
			positional = append(positional, rest...)
			break
		}
		if len(rest) == 0 {
			break
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
	return flags.Parse(append([]string{"--"}, positional...))
}

// isTerminal reports whether r is a terminal people type into.
func isTerminal(r io.Reader) bool {
	file, ok := r.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}

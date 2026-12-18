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

type flagSet struct {
	*flag.FlagSet
	usage      string
	appFlag    *string
	serverFlag *string
	yesFlag    *bool
	jsonFlag   *bool
	newApp     *string
	command    []string
}

func newFlags(name, usage string) *flagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	return &flagSet{FlagSet: flags, usage: build.Name + " " + usage}
}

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

func (f *flagSet) withYes() *flagSet {
	f.yesFlag = f.Bool("yes", false, flagYes.Does)
	return f
}

func (f *flagSet) withJSON() *flagSet {
	f.jsonFlag = f.Bool("json", false, flagJSON.Does)
	return f
}

func (f *flagSet) parse(args []string) error {
	if err := f.check(parseAnywhere(f.FlagSet, args), args); err != nil {
		return err
	}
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

func (f *flagSet) wrong() error {
	return usageError(fmt.Sprintf("usage: `%s`", f.usage))
}

type usageError string

func (e usageError) Error() string { return string(e) }

func (f *flagSet) yes() bool { return f.yesFlag != nil && *f.yesFlag }

func (f *flagSet) json() bool { return f.jsonFlag != nil && *f.jsonFlag }

func (f *flagSet) oneArg() (string, error) {
	if f.NArg() != 1 {
		return "", f.wrong()
	}
	return f.Arg(0), nil
}

type helpError struct{ flags *flagSet }

func (h helpError) Error() string { return "help" }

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

func isTerminal(r io.Reader) bool {
	file, ok := r.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}

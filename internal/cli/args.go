package cli

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/style"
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
		server, known := serverOf(f.serverNamed())
		if !known {
			server = "<server>"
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

// pick shows the choices with a number each and asks for one, by its
// number or its name. Enter takes suggested, when there is one.
func pick(stdin io.Reader, stdout io.Writer, question string, choices []string, suggested string) (string, error) {
	for index, choice := range choices {
		fmt.Fprintln(stdout, "  "+style.Muted.Render(strconv.Itoa(index+1))+"  "+choice)
	}
	answer, err := ask(stdin, stdout, question, suggested)
	if err != nil {
		return "", err
	}
	if number, err := strconv.Atoi(answer); err == nil && number >= 1 && number <= len(choices) {
		return choices[number-1], nil
	}
	if slices.Contains(choices, answer) {
		return answer, nil
	}
	if answer == "" {
		return "", errors.New("nothing picked, nothing changed")
	}
	return "", fmt.Errorf("%q is not in the list: type its number or its name", answer)
}

// helpError carries the help of a command: Run prints it and exits with 0.
type helpError struct{ flags *flagSet }

func (h helpError) Error() string { return "help" }

// print writes the usage line and the flags.
func (h helpError) print(w io.Writer) {
	fmt.Fprintln(w, style.Bold.Render("Usage")+"  "+h.flags.usage)
	rows := [][]string{}
	h.flags.VisitAll(func(each *flag.Flag) {
		text := each.Usage
		if each.DefValue != "" && each.DefValue != "false" && each.DefValue != "0" {
			text += " (default " + each.DefValue + ")"
		}
		rows = append(rows, []string{"  --" + each.Name, style.Muted.Render(text)})
	})
	if len(rows) == 0 {
		return
	}
	fmt.Fprintln(w)
	widest := 0
	for _, row := range rows {
		widest = max(widest, len(row[0]))
	}
	for _, row := range rows {
		fmt.Fprintln(w, row[0]+strings.Repeat(" ", widest-len(row[0])+2)+row[1])
	}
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

// confirm asks before a destructive step. --yes skips the question; without
// a terminal and without --yes it refuses, so a script never removes
// something by accident.
func confirm(stdin io.Reader, stdout io.Writer, yes bool, question string) error {
	if yes {
		return nil
	}
	if !isTerminal(stdin) {
		return fmt.Errorf("%s Answer it on a terminal, or add --yes", question)
	}
	fmt.Fprint(stdout, style.Warning.Render("?")+" "+question+" "+style.Muted.Render("[y/N]")+" ")
	answer, err := readLine(stdin)
	if err != nil {
		return err
	}
	switch strings.ToLower(answer) {
	case "y", "yes":
		return nil
	}
	fmt.Fprintln(stdout, style.Muted.Render("Nothing changed."))
	return errReported
}

// readSecret reads one line without echo from a terminal, or plainly from
// a pipe. Ctrl-C stops the wait and turns the echo back on.
func readSecret(stdin io.Reader) (string, error) {
	if !isTerminal(stdin) {
		return readLine(stdin)
	}
	fd := int(stdin.(*os.File).Fd())
	echo, err := term.GetState(fd)
	if err != nil {
		return "", err
	}
	secret, err := untilStopped(func() (string, error) {
		secret, err := term.ReadPassword(fd)
		return strings.TrimSpace(string(secret)), err
	})
	if errors.Is(err, errStopped) {
		_ = term.Restore(fd, echo)
	}
	return secret, err
}

// verbOf is the verb of a command like `password set`: the first word
// that is no flag and no flag's value, so `password --app shop set` is
// password set too. valued are the flags that take a value, like app.
// rest is args without the verb. Without a word, verb is "".
func verbOf(args []string, valued ...string) (verb string, rest []string) {
	for index := 0; index < len(args); index++ {
		arg := args[index]
		name, isFlag := strings.CutPrefix(arg, "-")
		switch {
		case arg == "--":
			return "", args
		case isFlag && slices.Contains(valued, strings.TrimPrefix(name, "-")):
			index++
		case !isFlag:
			return arg, slices.Delete(slices.Clone(args), index, index+1)
		}
	}
	return "", args
}

// hasFlag reports whether args hold one of the flags names, like --off,
// also as -off or --off=true, before a --.
func hasFlag(args []string, names ...string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		name, isFlag := strings.CutPrefix(arg, "-")
		name, _, _ = strings.Cut(strings.TrimPrefix(name, "-"), "=")
		if isFlag && slices.Contains(names, name) {
			return true
		}
	}
	return false
}

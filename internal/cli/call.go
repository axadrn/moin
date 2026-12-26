package cli

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
	"golang.org/x/term"
)

type Call struct {
	Args   []string
	Stdin  io.Reader
	Stdout io.Writer
	name   string
	action Action
	flags  map[string]string
	newApp *string
}

func parse(thing Thing, action Action, args []string, stdin io.Reader, stdout io.Writer) (*Call, error) {
	c := &Call{Stdin: stdin, Stdout: stdout, name: strings.TrimSpace(thing.Name + " " + action.Name), action: action, flags: map[string]string{}}
	set := flag.NewFlagSet(c.name, flag.ContinueOnError)
	set.SetOutput(io.Discard)
	for _, each := range action.Flags {
		if each.Value == "" {
			set.Bool(each.Name, false, each.Does)
		} else {
			set.String(each.Name, "", each.Does)
		}
	}
	if err := parseAnywhere(set, args); err != nil {
		return c, c.flagError(err, args)
	}
	set.Visit(func(each *flag.Flag) { c.flags[each.Name] = each.Value.String() })
	c.Args = set.Args()
	return c, c.check()
}

func (c *Call) check() error {
	for _, name := range []string{"server", "app"} {
		if value, given := c.flags[name]; !given || value != "" {
			continue
		}
		app, server := "", "<server>"
		if _, given := c.flags["app"]; given {
			app = cmp.Or(c.App(), "<app>")
		}
		if _, err := knownServer(c.Server()); err == nil {
			server = c.Server()
		}
		return fmt.Errorf("--%s is empty. Type: `%s`", name, c.line(app, server, len(c.Args)))
	}
	if c.Server() != "" {
		if c.action.AnyServer {
			return protocol.CheckName(c.Server())
		}
		_, err := knownServer(c.Server())
		return err
	}
	return nil
}

func (c *Call) flagError(err error, args []string) error {
	if errors.Is(err, flag.ErrHelp) {
		return err
	}
	name, unknown := strings.CutPrefix(err.Error(), "flag provided but not defined: ")
	if !unknown {
		return usageError(fmt.Sprintf("%s. Usage: `%s`", err, c.usage()))
	}
	if slices.ContainsFunc(args, func(arg string) bool { return arg == "-"+name || strings.HasPrefix(arg, "-"+name+"=") }) {
		name = "-" + name
	}
	var names []string
	for _, each := range c.action.Flags {
		names = append(names, "--"+each.Name)
	}
	names = append(names, "--help")
	return usageError(fmt.Sprintf("%s does not exist for %s. Available flags:\n%s", name, strings.TrimSpace(build.Name+" "+c.name), strings.Join(names, " ")))
}

func (c *Call) Flag(name string) string { return c.flags[name] }

func (c *Call) On(name string) bool { return c.flags[name] == "true" }

func (c *Call) Int(name string, fallback int) (int, error) {
	text, given := c.flags[name]
	if !given {
		return fallback, nil
	}
	number, err := strconv.Atoi(text)
	if err != nil {
		return 0, usageError(fmt.Sprintf("--%s must be a number. Usage: `%s`", name, c.usage()))
	}
	return number, nil
}

func (c *Call) App() string { return c.flags["app"] }

func (c *Call) Server() string { return c.flags["server"] }

func (c *Call) Yes() bool { return c.On("yes") }

func (c *Call) JSON() bool { return c.On("json") }

func (c *Call) set(name, value string) { c.flags[name] = value }

func (c *Call) given(name string) bool {
	_, given := c.flags[name]
	return given
}

func (c *Call) usage() string {
	parts := []string{build.Name}
	if c.name != "" {
		parts = append(parts, c.name)
	}
	args, last := c.action.Args, ""
	if strings.HasPrefix(args, "-") {
		args, last = "", args
	}
	if args != "" {
		parts = append(parts, args)
	}
	for _, each := range c.action.Flags {
		flag := "--" + strings.TrimSpace(each.Name+" "+each.Value)
		if !slices.Contains(c.action.Needs, each.Name) {
			flag = "[" + flag + "]"
		}
		parts = append(parts, flag)
	}
	if last != "" {
		parts = append(parts, last)
	}
	return strings.Join(parts, " ")
}

func (c *Call) wrong() error {
	return usageError(fmt.Sprintf("usage: `%s`", c.usage()))
}

type usageError string

func (e usageError) Error() string { return string(e) }

func (c *Call) line(app, server string, words int) string {
	parts := append([]string{build.Name, c.name}, c.placeholders(words, app == "")...)
	if app != "" {
		if !protocol.ValidName(app) {
			app = "<app>"
		}
		parts = append(parts, "--app", app)
	}
	parts = append(parts, "--server", server)
	for _, name := range slices.Sorted(maps.Keys(c.flags)) {
		switch {
		case name == "app" || name == "server":
		case c.isSwitch(name):
			if c.On(name) {
				parts = append(parts, "--"+name)
			}
		default:
			parts = append(parts, "--"+name, c.valueOf(name))
		}
	}
	if strings.HasPrefix(c.action.Args, "-") {
		parts = append(parts, strings.Fields(c.action.Args)...)
	}
	return strings.Join(parts, " ")
}

func (c *Call) lineWith(app, server string, needs ...string) string {
	line := c.line(app, server, 0)
	for _, name := range needs {
		if !c.given(name) {
			line += " --" + name + " " + c.valueOf(name)
		}
	}
	return line
}

func (c *Call) placeholders(words int, fill bool) []string {
	args := c.action.Args
	fields := strings.Fields(strings.Trim(args, "[]"))
	switch {
	case strings.HasPrefix(args, "-"):
		return nil
	case len(fields) == words:
		return fields
	case fill && len(fields) > words && !strings.HasPrefix(args, "["):
		return fields
	}
	return slices.Repeat([]string{"<…>"}, words)
}

func (c *Call) isSwitch(name string) bool {
	return slices.ContainsFunc(c.action.Flags, func(each Flag) bool { return each.Name == name && each.Value == "" })
}

func (c *Call) valueOf(name string) string {
	for _, each := range c.action.Flags {
		if each.Name == name && each.Value != "" {
			return each.Value
		}
	}
	return "<…>"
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

var isTerminal = func(r io.Reader) bool {
	file, ok := r.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}

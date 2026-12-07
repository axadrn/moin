package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/terminal"
)

// moin asks only on a terminal, with the questions of internal/ui/terminal,
// one under the other, like gh: a picker for a missing --server or --app,
// a line of text, a secret, yes or no. An answered question shrinks to
// one line, like "✓ Which server? web-1". Scripts, CI, AI agents and
// pipes have no terminal, and get the stop with the command or the flag
// to type.

// tty is the terminal people type and read on: every question asks there.
// Run puts it in the context when canAsk says so.
type tty struct {
	in  io.Reader
	out io.Writer
}

type terminalKey struct{}

// canAsk reports whether moin may ask: stdin and stdout are both a
// terminal, the files themselves, whatever CLICOLOR_FORCE says, and CI
// is not set.
func canAsk(stdin io.Reader, stdout io.Writer) bool {
	out, ok := raw(stdout).(*os.File)
	return ok && isTerminal(stdin) && isTerminal(out) && os.Getenv("CI") == ""
}

// withTerminal is ctx with the terminal the questions ask on.
func withTerminal(ctx context.Context, in io.Reader, out io.Writer) context.Context {
	return context.WithValue(ctx, terminalKey{}, tty{in, out})
}

// asking is the terminal the picker for --server and --app asks on, or
// false without one, or with the picker turned off.
func asking(ctx context.Context) (tty, bool, error) {
	on, ok := onTerminal(ctx)
	if !ok {
		return tty{}, false, nil
	}
	setting, set, err := readSetting("picker")
	if err != nil {
		return tty{}, false, err
	}
	if set && setting != "on" && setting != "off" {
		file, _ := settingsFile()
		return tty{}, false, fmt.Errorf("%s says picker %q: on or off. Fix it: `%s config set --picker off`", file, setting, build.Name)
	}
	return on, setting != "off", nil
}

// onStderr is ctx with the questions on stderr, when it is the terminal:
// for a command whose stdout carries what it answers, like the rows of
// sql or a downloaded copy, which may go to a file.
func onStderr(ctx context.Context, stdin io.Reader) context.Context {
	stderr := colors(os.Stderr)
	if !canAsk(stdin, stderr) {
		return context.WithValue(ctx, terminalKey{}, nil)
	}
	return withTerminal(ctx, stdin, stderr)
}

// onTerminal is the terminal to ask on, or false without one.
func onTerminal(ctx context.Context) (tty, bool) {
	on, ok := ctx.Value(terminalKey{}).(tty)
	return on, ok
}

// ask asks part on the terminal and writes the line it leaves. esc,
// Ctrl-C and a stop of any kind are reported: nothing runs.
func (t tty) ask(ctx context.Context, part terminal.Part) error {
	err := terminal.Ask(ctx, t.in, raw(t.out), part)
	fmt.Fprintln(t.out, part.Line())
	if err != nil {
		return errReported
	}
	return nil
}

// pick asks which of choices, the cursor on the one at cursor, and
// returns its index.
func (t tty) pick(ctx context.Context, question string, choices []terminal.Choice, cursor int) (int, error) {
	p := &terminal.Picker{Question: question, Choices: choices, Cursor: cursor}
	err := t.ask(ctx, p)
	return p.Picked(), err
}

// input asks for one line of text, with value typed in already.
func (t tty) input(ctx context.Context, question, value string) (string, error) {
	i := &terminal.Input{Question: question, Value: value}
	err := t.ask(ctx, i)
	return strings.TrimSpace(i.Value), err
}

// secret asks for a password or a token without showing it.
func (t tty) secret(ctx context.Context, question string) (string, error) {
	i := &terminal.Input{Question: question, Hidden: true}
	err := t.ask(ctx, i)
	return strings.TrimSpace(i.Value), err
}

// readSecret asks for a secret on a terminal without showing it, or reads
// it as one line from a pipe. A terminal moin cannot ask on, like one
// whose output goes to a file, gets no question.
func readSecret(ctx context.Context, stdin io.Reader, question string) (string, error) {
	if on, ok := onTerminal(ctx); ok {
		return on.secret(ctx, question)
	}
	if isTerminal(stdin) {
		return "", fmt.Errorf("%s asks for it only on a terminal, with its output there too. Pipe it in instead", build.Name)
	}
	return readLine(stdin)
}

// confirm asks before a destructive step. --yes skips the question;
// without a terminal and without --yes it refuses, so a script never
// removes something by accident.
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

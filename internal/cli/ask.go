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

type tty struct {
	in  io.Reader
	out io.Writer
}

type terminalKey struct{}

func canAsk(stdin io.Reader, stdout io.Writer) bool {
	out, ok := raw(stdout).(*os.File)
	return ok && isTerminal(stdin) && isTerminal(out) && os.Getenv("CI") == ""
}

func withTerminal(ctx context.Context, in io.Reader, out io.Writer) context.Context {
	return context.WithValue(ctx, terminalKey{}, tty{in, out})
}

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

func onStderr(ctx context.Context, stdin io.Reader) context.Context {
	stderr := colors(os.Stderr)
	if !canAsk(stdin, stderr) {
		return context.WithValue(ctx, terminalKey{}, nil)
	}
	return withTerminal(ctx, stdin, stderr)
}

func onTerminal(ctx context.Context) (tty, bool) {
	on, ok := ctx.Value(terminalKey{}).(tty)
	return on, ok
}

func (t tty) ask(ctx context.Context, part terminal.Part) error {
	err := terminal.Ask(ctx, t.in, raw(t.out), part)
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

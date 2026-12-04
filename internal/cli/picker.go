package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/style"
)

// The picker asks for a missing --server or --app on a terminal, one
// question under the other, like gh: ↑↓ move, typing filters, enter
// picks, esc stops. A picked question shrinks to one line, like
// "✓ Server  web-1". Scripts, CI, AI agents and pipes have no terminal,
// and get the stop with the command to type.

// tty is the terminal people type and read on: the picker asks there. Run
// puts it in the context when canAsk says so.
type tty struct {
	in  io.Reader
	out io.Writer
}

type terminalKey struct{}

// canAsk reports whether the picker may ask: stdin and stdout are both a
// terminal, the files themselves, whatever CLICOLOR_FORCE says, and CI
// is not set.
func canAsk(stdin io.Reader, stdout io.Writer) bool {
	out, ok := raw(stdout).(*os.File)
	return ok && isTerminal(stdin) && isTerminal(out) && os.Getenv("CI") == ""
}

// withTerminal is ctx with the terminal the picker asks on.
func withTerminal(ctx context.Context, in io.Reader, out io.Writer) context.Context {
	return context.WithValue(ctx, terminalKey{}, tty{in, out})
}

// asking is the terminal the picker asks on, or false without one, or
// with the picker turned off.
func asking(ctx context.Context) (tty, bool, error) {
	on, ok := ctx.Value(terminalKey{}).(tty)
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

// choice is one row of a question: what is picked, like web-1, and a
// hint after it, styled, like "3 apps".
type choice struct {
	name string
	hint string
}

// choose asks p's question, with label the word of the line it shrinks
// to, like Server, and returns the name picked. esc, Ctrl-C and a stop of
// any kind pick nothing, and nothing runs.
func (t tty) choose(ctx context.Context, label string, p *picker) (string, error) {
	program := tea.NewProgram(p, tea.WithContext(ctx), tea.WithInput(t.in), tea.WithOutput(raw(t.out)))
	if _, err := program.Run(); err != nil || ctx.Err() != nil || p.picked == "" {
		fmt.Fprintln(t.out, style.Muted.Render("Nothing picked. Nothing ran."))
		return "", errReported
	}
	name := p.picked
	if p.newApp && p.isNew {
		name += style.Muted.Render(" (new)")
	} else if p.newApp {
		name += style.Muted.Render(" (update)")
	}
	t.picked(label, name)
	return p.picked, nil
}

// picked writes the line a picked question shrinks to: ✓ Server  web-1.
// The names start in one column, under each other.
func (t tty) picked(label, name string) {
	fmt.Fprintln(t.out, style.Success.Render(style.SymbolDone)+" "+style.Muted.Render(fmt.Sprintf("%-6s", label))+"  "+style.Bold.Render(name))
}

// pickerRows is how many rows a question shows at once. A longer list
// scrolls.
const pickerRows = 8

// newAppRow is the first row of a question with newApp.
const newAppRow = "+ New app"

// picker is one question: its choices, what is typed to filter them,
// and the row the cursor is on. With newApp, as for a deploy, the first
// row is "+ New app", which asks for its name, with suggest typed in.
type picker struct {
	question string
	choices  []choice
	filter   string
	cursor   int
	picked   string
	// done is true once enter picked or esc stopped.
	done bool

	newApp  bool
	suggest string
	// naming is true while the name of the new app is typed into name.
	naming bool
	name   string
	// problem says what is wrong with the name. taken is a name of an app
	// there already: enter once more updates it.
	problem string
	taken   string
	// isNew is true when the app picked is a new one.
	isNew bool
}

func (p *picker) Init() tea.Cmd { return nil }

func (p *picker) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		if p.naming {
			return p, p.typeName(key)
		}
		return p, p.press(key)
	}
	return p, nil
}

// press handles one key.
func (p *picker) press(key tea.KeyPressMsg) tea.Cmd {
	shown := p.shown()
	switch key.String() {
	case "esc", "ctrl+c":
		p.done = true
		return tea.Quit
	case "enter":
		if len(shown) == 0 {
			return nil
		}
		if p.newApp && p.cursor == 0 {
			p.naming, p.name = true, p.suggest
			return nil
		}
		p.picked, p.done = shown[p.cursor].name, true
		return tea.Quit
	case "up":
		p.cursor = max(p.cursor-1, 0)
	case "down":
		p.cursor = max(min(p.cursor+1, len(shown)-1), 0)
	case "backspace":
		p.filter = dropLast(p.filter)
		p.cursor = 0
	default:
		if key.Text != "" {
			p.filter += key.Text
			p.cursor = 0
		}
	}
	return nil
}

// typeName handles one key while the name of a new app is typed. enter
// takes a good name; a name of an app there already takes a second enter,
// and then updates it.
func (p *picker) typeName(key tea.KeyPressMsg) tea.Cmd {
	switch key.String() {
	case "esc", "ctrl+c":
		p.done = true
		return tea.Quit
	case "enter":
		if err := checkApp(p.name); err != nil {
			p.problem = err.Error()
			return nil
		}
		exists := slices.ContainsFunc(p.choices, func(each choice) bool { return each.name == p.name })
		if exists && p.taken != p.name {
			p.taken = p.name
			p.problem = p.name + " runs there already. enter again updates it, or type another name"
			return nil
		}
		p.picked, p.isNew, p.done = p.name, !exists, true
		return tea.Quit
	case "backspace":
		p.name = dropLast(p.name)
	default:
		if key.Text == "" {
			return nil
		}
		p.name += key.Text
	}
	p.problem, p.taken = "", ""
	return nil
}

// dropLast is text without its last letter.
func dropLast(text string) string {
	runes := []rune(text)
	return string(runes[:max(len(runes)-1, 0)])
}

// shown are the choices whose name has what is typed, after "+ New app"
// with newApp.
func (p *picker) shown() []choice {
	var shown []choice
	if p.newApp {
		shown = append(shown, choice{name: newAppRow})
	}
	for _, each := range p.choices {
		if strings.Contains(each.name, strings.ToLower(p.filter)) {
			shown = append(shown, each)
		}
	}
	return shown
}

// View is the question, the filter, and the rows around the cursor, or
// the name of the new app being typed. A picked question leaves nothing:
// choose writes its one line.
func (p *picker) View() tea.View {
	if p.done {
		return tea.NewView("")
	}
	if p.naming {
		lines := []string{style.Warning.Render("?") + " " + style.Bold.Render("Name of the new app?") + " " + p.name + style.Mark.UnsetPadding().Render(" ")}
		if p.problem != "" {
			lines = append(lines, "  "+style.Warning.Render(p.problem))
		}
		lines = append(lines, style.Dim.Render("enter ok  esc stop"))
		return tea.NewView(strings.Join(lines, "\n"))
	}
	lines := []string{style.Warning.Render("?") + " " + style.Bold.Render(p.question) + " " + p.filter}
	shown := p.shown()
	widest := 0
	for _, each := range shown {
		widest = max(widest, len(each.name))
	}
	first := max(p.cursor-pickerRows+1, 0)
	for index := first; index < min(first+pickerRows, len(shown)); index++ {
		each := shown[index]
		row := "  " + each.name
		if index == p.cursor {
			row = style.SymbolSelected + " " + style.Bold.Render(each.name)
		}
		lines = append(lines, row+strings.Repeat(" ", widest-len(each.name)+2)+each.hint)
	}
	if len(shown) == 0 {
		lines = append(lines, style.Muted.Render("  nothing has "+p.filter))
	}
	keys := "↑↓ move  enter pick  esc stop"
	if len(p.choices) > pickerRows {
		keys += "  type to filter"
	}
	lines = append(lines, style.Dim.Render(keys))
	return tea.NewView(strings.Join(lines, "\n"))
}

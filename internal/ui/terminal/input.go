package terminal

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Input asks for one line of text. Value is what it starts with, like a
// suggestion, and then what is typed or pasted. Hidden never draws the
// value, for a secret.
type Input struct {
	Question string
	Value    string
	Hidden   bool

	entered bool
	stopped bool
}

func (i *Input) Done() bool    { return i.entered || i.stopped }
func (i *Input) Stopped() bool { return i.stopped }

func (i *Input) Init() tea.Cmd { return nil }

func (i *Input) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if i.Done() {
		return i, nil
	}
	switch msg := msg.(type) {
	case tea.PasteMsg:
		i.Value += strings.TrimRight(msg.Content, "\r\n")
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc", "ctrl+c":
			i.stopped = true
		case "enter":
			i.entered = true
		case "backspace":
			i.Value = dropLast(i.Value)
		default:
			i.Value += msg.Text
		}
	}
	return i, nil
}

// cursor is where the next letter goes.
var cursor = Mark.UnsetPadding().Render(" ")

// View is the question, what is typed, or for a secret only that it is
// hidden, and the keys.
func (i *Input) View() tea.View {
	line := question(i.Question) + " " + i.Value + cursor
	if i.Hidden {
		line = question(i.Question) + " " + cursor + Muted.Render("  hidden, paste works")
	}
	return tea.NewView(line + "\n" + Keys(0, "enter", "ok", "esc", "stop"))
}

// Line is what the input leaves: ✓, the question and the answer, or for
// a secret that it is hidden.
func (i *Input) Line() string {
	switch {
	case !i.entered:
		return Muted.Render("Nothing changed.")
	case i.Hidden && i.Value != "":
		return answered(i.Question, Muted.Render("hidden"))
	}
	return answered(i.Question, Bold.Render(i.Value))
}

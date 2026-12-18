package terminal

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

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

func (i *Input) Keys() []string { return []string{"enter", "ok", "esc", "stop"} }

func (i *Input) Answer() Answer { return Answer{Stopped: i.stopped, Text: i.Value} }

func (i *Input) Take(a Answer) { i.stopped, i.entered, i.Value = a.Stopped, !a.Stopped, a.Text }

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

var cursor = Mark.UnsetPadding().Render(" ")

func (i *Input) View() tea.View {
	line := question(i.Question) + " " + i.Value + cursor
	if i.Hidden {
		line = question(i.Question) + " " + cursor + Muted.Render("  hidden, paste works")
	}
	return tea.NewView(line)
}

func (i *Input) Line() string {
	switch {
	case !i.entered:
		return Muted.Render("Nothing changed.")
	case i.Hidden && i.Value != "":
		return answered(i.Question, Muted.Render("hidden"))
	}
	return answered(i.Question, Bold.Render(i.Value))
}

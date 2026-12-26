package terminal

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type Input struct {
	Question  string
	Value     string
	Hidden    bool
	Multiline bool `json:"multiline,omitempty"`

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
		i.paste(msg.Content)
	case tea.KeyPressMsg:
		i.press(msg)
	}
	return i, nil
}

func (i *Input) paste(content string) {
	if i.Multiline {
		i.Value += strings.ReplaceAll(strings.ReplaceAll(content, "\r\n", "\n"), "\r", "\n")
		return
	}
	i.Value += strings.TrimRight(content, "\r\n")
}

func (i *Input) press(msg tea.KeyPressMsg) {
	switch msg.String() {
	case "esc", "ctrl+c":
		i.stopped = true
	case "enter":
		i.entered = true
	case "ctrl+d":
		if i.Multiline {
			i.entered = true
		}
	case "shift+enter", "alt+enter", "ctrl+j":
		if i.Multiline {
			i.Value += "\n"
		}
	case "backspace":
		i.Value = dropLast(i.Value)
	default:
		i.Value += msg.Text
	}
}

var cursor = Mark.UnsetPadding().Render(" ")

func countPastedLines(text string) int {
	trimmed := strings.TrimRight(text, "\n")
	if trimmed == "" {
		return 0
	}
	return strings.Count(trimmed, "\n") + 1
}

func multilineHint(text string) string {
	n := countPastedLines(text)
	if n == 0 {
		return "hidden, paste works"
	}
	if n == 1 {
		return "1 line pasted, press enter"
	}
	return strconv.Itoa(n) + " lines pasted, press enter"
}

func (i *Input) View() tea.View {
	if i.Hidden && i.Multiline {
		return tea.NewView(question(i.Question) + " " + cursor + Muted.Render("  "+multilineHint(i.Value)))
	}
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

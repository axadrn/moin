package terminal

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type Choice struct {
	Name   string
	Hint   string
	Always bool
}

const pickerRows = 8

type Picker struct {
	Question string
	Choices  []Choice
	Cursor   int

	filter  string
	picked  int
	stopped bool
}

func (p *Picker) Picked() int { return p.picked - 1 }

func (p *Picker) PickVisible(row int) bool {
	shown := p.shown()
	if row < 0 || len(shown) == 0 {
		return false
	}
	first := max(p.Cursor-pickerRows+1, 0)
	target := first + row
	if target < 0 || target >= len(shown) {
		return false
	}
	p.Cursor = target
	return true
}

func (p *Picker) Typed() string {
	if p.firstMatch() < 0 {
		return p.filter
	}
	return ""
}

func (p *Picker) Done() bool    { return p.picked > 0 || p.stopped }
func (p *Picker) Stopped() bool { return p.stopped }

func (p *Picker) Init() tea.Cmd { return nil }

func (p *Picker) Keys() []string {
	keys := []string{"↑↓", "move", "enter", "pick", "esc", "stop"}
	if len(p.Choices) > pickerRows {
		keys = append(keys, "type", "to filter")
	}
	return keys
}

func (p *Picker) Answer() Answer { return Answer{Stopped: p.stopped, Picked: p.picked, Text: p.filter} }

func (p *Picker) Take(a Answer) {
	p.stopped, p.filter, p.picked = a.Stopped, a.Text, 0
	if !a.Stopped && a.Picked >= 1 && a.Picked <= len(p.Choices) {
		p.picked = a.Picked
	}
}

func (p *Picker) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok || p.Done() {
		return p, nil
	}
	shown := p.shown()
	switch key.String() {
	case "esc", "ctrl+c":
		p.stopped = true
	case "enter":
		if len(shown) > 0 && p.Cursor >= 0 && p.Cursor < len(shown) {
			p.picked = shown[p.Cursor] + 1
		}
	case "up":
		p.Cursor = max(p.Cursor-1, 0)
	case "down":
		p.Cursor = max(min(p.Cursor+1, len(shown)-1), 0)
	case "backspace":
		p.filter = dropLast(p.filter)
		p.Cursor = max(p.firstMatch(), 0)
	default:
		if key.Text != "" {
			p.filter += key.Text
			p.Cursor = max(p.firstMatch(), 0)
		}
	}
	return p, nil
}

func (p *Picker) shown() []int {
	var shown []int
	for index, each := range p.Choices {
		if each.Always || p.matches(each) {
			shown = append(shown, index)
		}
	}
	return shown
}

func (p *Picker) matches(each Choice) bool {
	return strings.Contains(strings.ToLower(each.Name), strings.ToLower(p.filter))
}

func (p *Picker) firstMatch() int {
	if p.filter == "" {
		return -1
	}
	for row, index := range p.shown() {
		if !p.Choices[index].Always {
			return row
		}
	}
	return -1
}

func (p *Picker) View() tea.View {
	lines := []string{question(p.Question) + " " + p.filter}
	shown := p.shown()
	widest := 0
	for _, index := range shown {
		widest = max(widest, lipgloss.Width(p.Choices[index].Name))
	}
	first := max(p.Cursor-pickerRows+1, 0)
	end := min(first+pickerRows, len(shown))
	items := make([]string, 0, end-first)
	rowWidth := 0
	for row := first; row < end; row++ {
		each := p.Choices[shown[row]]
		text := each.Name
		if each.Hint != "" {
			text = Pad(text, widest) + "  " + each.Hint
		}
		items = append(items, text)
		rowWidth = max(rowWidth, lipgloss.Width(text))
	}
	for i, text := range items {
		state := RowIdle
		if first+i == p.Cursor {
			state = RowFocused
		}
		lines = append(lines, FillRow(text, rowWidth+2, state))
	}
	if len(shown) == 0 {
		lines = append(lines, Note("nothing has "+p.filter))
	}
	return tea.NewView(strings.Join(lines, "\n"))
}

func (p *Picker) Line() string {
	index := p.Picked()
	if index < 0 || index >= len(p.Choices) {
		return Muted.Render("Nothing picked. Nothing ran.")
	}
	return answered(p.Question, Bold.Render(p.Choices[index].Name))
}

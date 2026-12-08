package terminal

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// Choice is one row of a picker: its name, like web-1, and a hint after
// it, which may carry colors, like "3 apps". The filter never hides a
// choice that is Always, like "+ New app".
type Choice struct {
	Name   string
	Hint   string
	Always bool
}

// pickerRows is how many rows a picker shows at once. A longer list
// scrolls.
const pickerRows = 8

// Picker asks to pick one of its choices: ↑↓ move, typing filters, enter
// picks, esc stops. Cursor is the row it starts on. It always asks, also
// with one choice.
type Picker struct {
	Question string
	Choices  []Choice
	Cursor   int

	filter  string
	picked  int // the index of the choice picked, plus one
	stopped bool
}

// Picked is the index in Choices of the choice picked, or -1.
func (p *Picker) Picked() int { return p.picked - 1 }

// Typed is what was typed to filter when it matched no choice but those
// that are Always: the name of something new. Otherwise it is empty.
func (p *Picker) Typed() string {
	if p.firstMatch() < 0 {
		return p.filter
	}
	return ""
}

func (p *Picker) Done() bool    { return p.picked > 0 || p.stopped }
func (p *Picker) Stopped() bool { return p.stopped }

func (p *Picker) Init() tea.Cmd { return nil }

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
		if len(shown) > 0 {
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

// shown are the indexes of the choices whose name has what is typed,
// and of those that are Always.
func (p *Picker) shown() []int {
	var shown []int
	for index, each := range p.Choices {
		if each.Always || p.matches(each) {
			shown = append(shown, index)
		}
	}
	return shown
}

// matches says whether the name of a choice has what is typed.
func (p *Picker) matches(each Choice) bool {
	return strings.Contains(strings.ToLower(each.Name), strings.ToLower(p.filter))
}

// firstMatch is the row of the first shown choice that what is typed
// matches, not counting those that are Always, or -1 when there is none.
// Nothing typed matches nothing.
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

// View is the question, what is typed, the rows around the cursor and
// the keys.
func (p *Picker) View() tea.View {
	lines := []string{question(p.Question) + " " + p.filter}
	shown := p.shown()
	widest := 0
	for _, index := range shown {
		widest = max(widest, lipgloss.Width(p.Choices[index].Name))
	}
	first := max(p.Cursor-pickerRows+1, 0)
	for row := first; row < min(first+pickerRows, len(shown)); row++ {
		each := p.Choices[shown[row]]
		text := each.Name
		if each.Hint != "" {
			text = Pad(text, widest) + "  " + each.Hint
		}
		lines = append(lines, Row(text, row == p.Cursor))
	}
	if len(shown) == 0 {
		lines = append(lines, Note("nothing has "+p.filter))
	}
	keys := []string{"↑↓", "move", "enter", "pick", "esc", "stop"}
	if len(p.Choices) > pickerRows {
		keys = append(keys, "type", "to filter")
	}
	lines = append(lines, Keys(0, keys...))
	return tea.NewView(strings.Join(lines, "\n"))
}

// Line is what the picker leaves: ✓, the question and the name picked.
func (p *Picker) Line() string {
	if p.picked == 0 {
		return Muted.Render("Nothing picked. Nothing ran.")
	}
	return answered(p.Question, Bold.Render(p.Choices[p.Picked()].Name))
}

package terminal

import (
	"cmp"

	tea "charm.land/bubbletea/v2"
)

// Confirm asks yes or no before a step that changes something. y says
// yes; n and enter say no; esc stops. No is the line a no or a stop
// leaves, "Nothing changed." when it is empty.
type Confirm struct {
	Question string
	Yes      bool
	No       string

	answered bool
	stopped  bool
}

func (c *Confirm) Done() bool    { return c.answered || c.stopped }
func (c *Confirm) Stopped() bool { return c.stopped }

func (c *Confirm) Init() tea.Cmd { return nil }

func (c *Confirm) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok || c.Done() {
		return c, nil
	}
	switch key.String() {
	case "y", "Y":
		c.Yes, c.answered = true, true
	case "n", "N", "enter":
		c.answered = true
	case "esc", "ctrl+c":
		c.stopped = true
	}
	return c, nil
}

// View is the question and its keys.
func (c *Confirm) View() tea.View {
	return tea.NewView(question(c.Question) + " " + Muted.Render("[y/N]"))
}

// Line is what the question leaves: ✓ and the question on yes, else No.
func (c *Confirm) Line() string {
	if !c.Yes {
		return Muted.Render(cmp.Or(c.No, "Nothing changed."))
	}
	return answered(c.Question, Bold.Render("yes"))
}

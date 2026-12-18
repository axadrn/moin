package terminal

import (
	"cmp"

	tea "charm.land/bubbletea/v2"
)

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

func (c *Confirm) Keys() []string { return []string{"y", "yes", "n", "no", "esc", "stop"} }

func (c *Confirm) Answer() Answer { return Answer{Stopped: c.stopped, Yes: c.Yes} }

func (c *Confirm) Take(a Answer) { c.stopped, c.answered, c.Yes = a.Stopped, !a.Stopped, a.Yes }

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

func (c *Confirm) View() tea.View {
	return tea.NewView(question(c.Question) + " " + Muted.Render("[y/N]"))
}

func (c *Confirm) Line() string {
	if !c.Yes {
		return Muted.Render(cmp.Or(c.No, "Nothing changed."))
	}
	return answered(c.Question, Bold.Render("yes"))
}

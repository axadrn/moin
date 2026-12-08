package terminal

import (
	"context"
	"errors"
	"io"

	tea "charm.land/bubbletea/v2"
)

// Part is one question: a Bubble Tea model that knows when it is done,
// answered or stopped with esc, and the one line it leaves behind. The
// CLI asks it with Ask; the TUI shows the very same part in a window and
// passes it the keys. A part never quits the program it runs in.
type Part interface {
	tea.Model
	Done() bool
	Stopped() bool
	Line() string
}

// ErrStopped is a question stopped with esc or Ctrl-C: nothing is
// answered.
var ErrStopped = errors.New("stopped")

// Ask asks part on the terminal, in the lines under the cursor, until it
// is done. Then the question is gone, and the caller writes part.Line()
// in its place. in and out are the terminal itself, not a writer around
// it.
func Ask(ctx context.Context, in io.Reader, out io.Writer, part Part) error {
	_, err := tea.NewProgram(asking{part}, tea.WithContext(ctx), tea.WithInput(in), tea.WithOutput(out)).Run()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		return err
	case !part.Done() || part.Stopped():
		return ErrStopped
	}
	return nil
}

// asking runs a part until it is done.
type asking struct{ part Part }

func (a asking) Init() tea.Cmd { return a.part.Init() }

func (a asking) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	_, cmd := a.part.Update(msg)
	if a.part.Done() {
		return a, tea.Quit
	}
	return a, cmd
}

func (a asking) View() tea.View {
	if a.part.Done() {
		return tea.NewView("")
	}
	return a.part.View()
}

// question is the first line of every question: ? and the question.
func question(text string) string {
	return Warning.Render("?") + " " + Bold.Render(text)
}

// answered is the line a question leaves: ✓, the question and what was
// answered.
func answered(question, answer string) string {
	return Done(Muted.Render(question) + " " + answer)
}

// dropLast is text without its last letter.
func dropLast(text string) string {
	runes := []rune(text)
	return string(runes[:max(len(runes)-1, 0)])
}

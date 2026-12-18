package terminal

import (
	"context"
	"errors"
	"io"

	tea "charm.land/bubbletea/v2"
)

type Part interface {
	tea.Model
	Done() bool
	Stopped() bool
	Line() string
	Keys() []string
	Answer() Answer
	Take(Answer)
}

var ErrStopped = errors.New("stopped")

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
	return tea.NewView(a.part.View().Content + "\n" + Keys(0, a.part.Keys()...))
}

func question(text string) string {
	return Warning.Render("?") + " " + Bold.Render(text)
}

func answered(question, answer string) string {
	return Done(Muted.Render(question) + " " + answer)
}

func dropLast(text string) string {
	runes := []rune(text)
	return string(runes[:max(len(runes)-1, 0)])
}

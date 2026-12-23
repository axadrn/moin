package tui

import (
	"context"
	"testing"

	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/ui/terminal"
)

func TestAQuestionOpensOnlyOnTheWatchedRun(t *testing.T) {
	m := newModel(context.Background(), CLI{})
	restart := &run{id: 1, job: &job{command: runner.Command{Words: []string{"app", "restart"}}}, found: -1}
	m.background = restart
	m.gotQuestion(questionMsg{id: 1, part: &terminal.Confirm{Question: "Restart?"}})
	if m.asking != nil {
		t.Fatal("a question of a change out of sight opened by itself")
	}
	m.pressed("w")
	if m.run != restart || m.asking == nil || m.asking.run != restart {
		t.Fatal("w does not show the change with its question")
	}
}

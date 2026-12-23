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

func TestEnvMutationTracksPendingRestartAndClosesQuietly(t *testing.T) {
	m := newModel(context.Background(), CLI{})
	key := appKey{server: "prod-01", app: "umami"}
	m.run = &run{
		id: 1,
		job: &job{
			command: runner.Command{Words: []string{"env", "set"}},
			flags:   map[string]string{"server": "prod-01", "app": "umami"},
		},
		lines: []string{
			terminal.Done("Saved. It added API_KEY"),
			terminal.Hint("Restart umami to apply:", "moin app restart --app umami --server prod-01"),
		},
		found: -1,
	}
	m.gotEnded(endedMsg{id: 1})
	if m.run != nil {
		t.Fatal("expected env set run with restart hint to close back to app view")
	}
	if !m.pendingRestart[key] {
		t.Fatal("expected pendingRestart to be set after env set")
	}

	m.run = &run{
		id: 2,
		job: &job{
			command: runner.Command{Words: []string{"app", "restart"}},
			flags:   map[string]string{"server": "prod-01", "app": "umami"},
		},
		found: -1,
	}
	m.gotEnded(endedMsg{id: 2})
	if m.pendingRestart[key] {
		t.Fatal("expected pendingRestart to clear after app restart")
	}
}

package tui

import (
	"context"
	"io"
	"testing"

	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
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

func TestPendingChangesTrackAndCloseQuietly(t *testing.T) {
	m := newModel(context.Background(), CLI{})
	key := appKey{server: "prod-01", app: "umami"}

	cases := []struct {
		words []string
		lines []string
		want  pendingState
	}{
		{
			words: []string{"env", "set"},
			lines: []string{
				terminal.Done("Saved. It added API_KEY"),
				terminal.Hint("Restart umami to apply:", "moin app restart --app umami --server prod-01"),
			},
			want: pendingState{Kinds: []string{"env"}, Count: 1},
		},
		{
			words: []string{"domain", "add"},
			lines: []string{
				terminal.Done("Saved. umami will answer on https://stats.example.com"),
				terminal.Note("Point the DNS of stats.example.com to prod-01: an A record to 203.0.113.10. The certificate follows by itself."),
				terminal.Hint("Restart umami to apply:", "moin app restart --app umami --server prod-01"),
			},
			want: pendingState{Kinds: []string{"env", "domains"}, Count: 2},
		},
		{
			words: []string{"password", "set"},
			lines: []string{
				terminal.Done("Saved. umami will ask every visitor for a password. The user is ada"),
				terminal.Note("Webhooks and API clients of umami need it too, like https://ada:<password>@umami.example.com."),
				terminal.Hint("Restart umami to apply:", "moin app restart --app umami --server prod-01"),
			},
			want: pendingState{Kinds: []string{"env", "domains", "password"}, Count: 3},
		},
	}

	for i, tc := range cases {
		m.run = &run{
			id: i + 1,
			job: &job{
				command: runner.Command{Words: tc.words},
				flags:   map[string]string{"server": "prod-01", "app": "umami"},
			},
			lines: tc.lines,
			found: -1,
		}
		m.gotEnded(endedMsg{id: i + 1})
		if m.run != nil {
			t.Fatalf("%v run did not close quietly", tc.words)
		}
		got := m.pendingChanges[key]
		if got.Count != tc.want.Count || len(got.Kinds) != len(tc.want.Kinds) {
			t.Fatalf("after %v: pendingChanges = %+v, want %+v", tc.words, got, tc.want)
		}
	}

	m.run = &run{
		id: 10,
		job: &job{
			command: runner.Command{Words: []string{"app", "restart"}},
			flags:   map[string]string{"server": "prod-01", "app": "umami"},
		},
		found: -1,
	}
	m.gotEnded(endedMsg{id: 10})
	if _, ok := m.pendingChanges[key]; ok {
		t.Fatalf("expected pendingChanges to clear after app restart, got %+v", m.pendingChanges[key])
	}
}

func TestAskFactsOfDoesNotCallBackups(t *testing.T) {
	deploysCalled := false
	backupsCalled := false
	m := newModel(context.Background(), CLI{
		RollbackDeploys: func(context.Context, string, string, io.Writer) ([]daemon.RollbackDeploy, error) {
			deploysCalled = true
			return []daemon.RollbackDeploy{{DeployRecord: daemon.DeployRecord{Number: 2, Live: true}}}, nil
		},
		Backups: func(context.Context, string, string, io.Writer) ([]protocol.DatabaseBackup, error) {
			backupsCalled = true
			return nil, nil
		},
	})
	cmd := m.askFactsOf(appKey{server: "prod-01", app: "umami"}, m.detailGen)
	msg := cmd()
	got, ok := msg.(factsMsg)
	if !ok {
		t.Fatalf("msg = %T, want factsMsg", msg)
	}
	if !deploysCalled {
		t.Fatal("expected RollbackDeploys to be called")
	}
	if backupsCalled {
		t.Fatal("askFactsOf must not invoke m.cli.Backups")
	}
	if len(got.deploys) != 1 || got.deploys[0].Number != 2 {
		t.Fatalf("deploys = %+v", got.deploys)
	}
}

func TestConfirmRunRespectsCommandTier(t *testing.T) {
	m := newModel(context.Background(), CLI{})
	simpleJob := &job{command: runner.Command{Words: []string{"env", "rm"}, Confirm: "simple"}, words: []string{"API_KEY"}, flags: map[string]string{"app": "umami", "server": "prod-01"}}
	m.confirmRun(simpleJob, "API_KEY")
	if m.asking == nil {
		t.Fatal("expected asking prompt for simple confirm")
	}
	if _, ok := m.asking.part.(*terminal.Confirm); !ok {
		t.Fatalf("simple confirm used %T, want *terminal.Confirm", m.asking.part)
	}

	m.asking = nil
	typeJob := &job{command: runner.Command{Words: []string{"app", "rm"}, Confirm: "type"}, flags: map[string]string{"app": "umami", "server": "prod-01"}}
	m.confirmRun(typeJob, "umami")
	if m.asking == nil {
		t.Fatal("expected asking prompt for type confirm")
	}
	if _, ok := m.asking.part.(*terminal.Input); !ok {
		t.Fatalf("type confirm used %T, want *terminal.Input", m.asking.part)
	}
}

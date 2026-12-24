package tui

import (
	"context"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/state"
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

func TestPendingChangesSkipsNoOpAndClearsOnUpdateAndRemove(t *testing.T) {
	m := newModel(context.Background(), CLI{})
	key := appKey{server: "prod-01", app: "umami"}

	m.run = &run{
		id: 1,
		job: &job{
			command: runner.Command{Words: []string{"env", "set"}},
			flags:   map[string]string{"server": "prod-01", "app": "umami"},
		},
		lines: []string{terminal.Muted.Render("Nothing changed.")},
		found: -1,
	}
	m.gotEnded(endedMsg{id: 1})
	if _, ok := m.pendingChanges[key]; ok {
		t.Fatalf("Nothing changed. must not record pendingChanges: %+v", m.pendingChanges[key])
	}

	m.run = &run{
		id: 2,
		job: &job{
			command: runner.Command{Words: []string{"env", "set"}},
			flags:   map[string]string{"server": "prod-01", "app": "umami"},
		},
		lines: []string{
			terminal.Done("Saved."),
			terminal.Hint("umami starts with it on its first deploy:", "moin app deploy --app umami --server prod-01"),
		},
		found: -1,
	}
	m.gotEnded(endedMsg{id: 2})
	if _, ok := m.pendingChanges[key]; ok {
		t.Fatalf("first deploy output must not record pendingChanges: %+v", m.pendingChanges[key])
	}

	for i, clearWords := range [][]string{{"app", "update"}, {"app", "rm"}} {
		m.run = &run{
			id: 10 + i*2,
			job: &job{
				command: runner.Command{Words: []string{"env", "set"}},
				flags:   map[string]string{"server": "prod-01", "app": "umami"},
			},
			lines: []string{terminal.Done("Saved.")},
			found: -1,
		}
		m.gotEnded(endedMsg{id: 10 + i*2})
		if _, ok := m.pendingChanges[key]; !ok {
			t.Fatalf("expected pendingChanges after env set")
		}

		m.run = &run{
			id: 11 + i*2,
			job: &job{
				command: runner.Command{Words: clearWords},
				flags:   map[string]string{"server": "prod-01", "app": "umami"},
			},
			found: -1,
		}
		m.gotEnded(endedMsg{id: 11 + i*2})
		if _, ok := m.pendingChanges[key]; ok {
			t.Fatalf("expected %v to clear pendingChanges, got %+v", clearWords, m.pendingChanges[key])
		}
	}
}

func TestAskCloudTTLAndReset(t *testing.T) {
	m := newModel(context.Background(), CLI{Binary: "/nonexistent/moin"})
	if cmd := m.askCloud(); cmd == nil {
		t.Fatal("first askCloud returned nil")
	}
	if !m.cloudAsking {
		t.Fatal("askCloud did not set cloudAsking")
	}
	if cmd := m.askCloud(); cmd != nil {
		t.Fatal("second askCloud while asking must return nil")
	}
	m.gotCloud(cloudMsg{view: state.CloudView{SignedIn: true}})
	if m.cloudAsking || !m.cloudLoaded {
		t.Fatalf("after gotCloud: asking=%v loaded=%v", m.cloudAsking, m.cloudLoaded)
	}
	if cmd := m.askCloud(); cmd != nil {
		t.Fatal("askCloud within factsEvery TTL must return nil")
	}
	m.resetDetailCaches()
	if !m.cloudAsked.IsZero() {
		t.Fatal("resetDetailCaches did not reset cloudAsked")
	}
	if cmd := m.askCloud(); cmd == nil {
		t.Fatal("askCloud after resetDetailCaches must return cmd")
	}
	m.gotCloud(cloudMsg{view: state.CloudView{SignedIn: true}})
	m.cloudAsked = time.Now().Add(-factsEvery - time.Second)
	if cmd := m.askCloud(); cmd == nil {
		t.Fatal("askCloud after TTL expiry must return cmd")
	}
}

func TestAskCatalogDedupe(t *testing.T) {
	m := newModel(context.Background(), CLI{Binary: "/nonexistent/moin"})
	if cmd := m.askCatalog(); cmd == nil {
		t.Fatal("first askCatalog returned nil")
	}
	if !m.catalogAsking {
		t.Fatal("askCatalog did not set catalogAsking")
	}
	if cmd := m.askCatalog(); cmd != nil {
		t.Fatal("second askCatalog while asking must return nil")
	}
	m.gotCatalog(catalogMsg{entries: []state.CatalogEntry{{Name: "umami"}}})
	if m.catalogAsking || !m.catalogLoaded {
		t.Fatalf("after gotCatalog: asking=%v loaded=%v", m.catalogAsking, m.catalogLoaded)
	}
	if cmd := m.askCatalog(); cmd != nil {
		t.Fatal("askCatalog after loaded must return nil")
	}
}

func TestBackupsTabSkipsRollbackDeploys(t *testing.T) {
	deploysCalled := false
	m := newModel(context.Background(), CLI{
		Servers: []string{"prod-01"},
		RollbackDeploys: func(context.Context, string, string, io.Writer) ([]daemon.RollbackDeploy, error) {
			deploysCalled = true
			return nil, nil
		},
	})
	m.servers[0] = server{
		name:     "prod-01",
		answered: true,
		status: daemon.Status{
			Name: "prod-01",
			Apps: []daemon.AppStatus{{Name: "umami", Running: true}},
		},
	}
	m.selected = appKey{server: "prod-01", app: "umami"}
	m.tab = backupsTab

	if cmd := m.askSelectedDetail(); cmd != nil {
		_ = cmd()
	}
	if cmd := m.askTabData(); cmd != nil {
		_ = cmd()
	}
	if deploysCalled {
		t.Fatal("backupsTab must not call RollbackDeploys")
	}
}

func TestRollbackChoicesExcludesFailedDeploys(t *testing.T) {
	m := testModel()
	m.appDeploys[m.selected] = &subCache[[]state.DeployView]{
		loaded: true,
		value: []state.DeployView{
			{Number: 12, Live: true, Status: "live"},
			{Number: 11, Status: "failed"},
			{Number: 10, Status: "done"},
			{Number: 9, Status: "failed"},
			{Number: 8, Status: "done"},
		},
	}
	got := m.rollbackChoices()
	var nums []int
	for _, dep := range got {
		nums = append(nums, dep.Number)
	}
	if !slices.Equal(nums, []int{10, 8}) {
		t.Fatalf("rollbackChoices from appDeploys = %v, want [10 8]", nums)
	}

	delete(m.appDeploys, m.selected)
	m.facts[m.selected] = &facts{
		loaded: true,
		deploys: []daemon.RollbackDeploy{
			{DeployRecord: daemon.DeployRecord{Number: 5, Live: true, Status: "live"}},
			{DeployRecord: daemon.DeployRecord{Number: 4, Status: "failed"}},
			{DeployRecord: daemon.DeployRecord{Number: 3, Status: "done"}},
		},
	}
	got = m.rollbackChoices()
	nums = nil
	for _, dep := range got {
		nums = append(nums, dep.Number)
	}
	if !slices.Equal(nums, []int{3}) {
		t.Fatalf("rollbackChoices from facts = %v, want [3]", nums)
	}
}

func TestAppSettingsIncludesUpdateForCatalogApps(t *testing.T) {
	m := testModel()
	m.tab = appsTab
	m.appTab = appSettingsSubTab

	hasUpdate := func() bool {
		return slices.ContainsFunc(m.appActions(), func(a detailAction) bool {
			return a.label == "Update" && a.hint == "app update"
		})
	}
	if hasUpdate() {
		t.Fatal("non-catalog app must not show Update action in Settings")
	}
	m.servers[0].status.Apps[0].Catalog = "umami"
	if !hasUpdate() {
		t.Fatal("catalog app must show Update action in Settings")
	}
}

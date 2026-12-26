package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/state"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/charmbracelet/x/ansi"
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

func TestAskCatalogRetriesAfterError(t *testing.T) {
	m := newModel(context.Background(), CLI{Binary: "/nonexistent/moin"})
	m.tab = catalogTab
	if cmd := m.askCatalog(); cmd == nil {
		t.Fatal("first askCatalog returned nil")
	}
	m.gotCatalog(catalogMsg{err: errors.New("network down")})
	if m.catalogLoaded {
		t.Fatal("catalogLoaded must stay false after error")
	}
	if m.catalogErr != "network down" {
		t.Fatalf("catalogErr = %q, want network down", m.catalogErr)
	}
	var pane strings.Builder
	for _, row := range m.catalogPane(80) {
		pane.WriteString(ansi.Strip(row.text))
		pane.WriteByte('\n')
	}
	if !strings.Contains(pane.String(), "network down") {
		t.Fatalf("catalogPane must display error instead of loading spinner:\n%s", pane.String())
	}
	if cmd := m.askCatalog(); cmd == nil {
		t.Fatal("askCatalog after error must retry")
	}
	m.gotCatalog(catalogMsg{entries: []state.CatalogEntry{{Name: "umami"}}})
	if !m.catalogLoaded || m.catalogErr != "" {
		t.Fatalf("after retry success: loaded=%v err=%q", m.catalogLoaded, m.catalogErr)
	}
}

func TestCloudActionsSelectTabClearsFilter(t *testing.T) {
	m := testModel()
	m.tab = cloudTab
	m.selectedCloud = ""
	m.filter = "prod"
	m.filtering = true

	actions := m.cloudActions()
	idx := slices.IndexFunc(actions, func(a detailAction) bool { return a.label == "Open Backups" })
	if idx < 0 {
		t.Fatalf("missing Open Backups action in %+v", actions)
	}
	actions[idx].run(m)
	if m.tab != backupsTab || m.filter != "" || m.filtering {
		t.Fatalf("Open Backups gave tab=%d filter=%q filtering=%v", m.tab, m.filter, m.filtering)
	}

	m.tab = cloudTab
	m.selectedCloud = "prod-01"
	m.filter = "prod"
	m.filtering = true
	actions = m.cloudActions()
	idx = slices.IndexFunc(actions, func(a detailAction) bool { return a.label == "Open server" })
	if idx < 0 {
		t.Fatalf("missing Open server action in %+v", actions)
	}
	actions[idx].run(m)
	if m.tab != serversTab || m.selectedServer != "prod-01" || m.filter != "" || m.filtering {
		t.Fatalf("Open server gave tab=%d server=%q filter=%q filtering=%v", m.tab, m.selectedServer, m.filter, m.filtering)
	}
}

func TestBusyWaitMessageShowsAboveBackgroundRun(t *testing.T) {
	m := testModel()
	m.background = &run{
		id:   1,
		job:  &job{command: runner.Command{Words: []string{"app", "deploy"}, Reads: false}},
		line: "moin app deploy --app umami --server prod-01",
	}
	if !m.busy(runner.Command{Words: []string{"app", "restart"}, Reads: false}) {
		t.Fatal("busy must reject concurrent change")
	}
	line := ansi.Strip(m.statusLine())
	if !strings.Contains(line, "Wait for it to finish") {
		t.Fatalf("statusLine hid busy message behind background run: %q", line)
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

func TestAskServerTopAndHistoryTTL(t *testing.T) {
	m := testModel()
	m.cli.Binary = "/nonexistent/moin"
	m.tab = serversTab
	m.serverTab = serverTopSubTab

	if cmd := m.askSelectedDetail(); cmd == nil {
		t.Fatal("first askServerTop returned nil")
	}
	if cmd := m.askSelectedDetail(); cmd != nil {
		t.Fatal("second askServerTop while asking must return nil")
	}
	m.Update(cacheMsg[string, state.ServerTopView]{gen: m.detailGen, key: "prod-01", value: state.ServerTopView{Server: "prod-01", CPU: 12.5}})
	if cmd := m.askSelectedDetail(); cmd != nil {
		t.Fatal("askServerTop within topEvery TTL must return nil")
	}
	m.serverTop["prod-01"].asked = time.Now().Add(-topEvery - time.Second)
	if cmd := m.askSelectedDetail(); cmd == nil {
		t.Fatal("askServerTop after topEvery TTL must refresh on tick")
	}

	m.serverTab = serverHistorySubTab
	if cmd := m.askSelectedDetail(); cmd == nil {
		t.Fatal("first askServerHistory returned nil")
	}
	if cmd := m.askSelectedDetail(); cmd != nil {
		t.Fatal("second askServerHistory while asking must return nil")
	}
	m.Update(cacheMsg[string, []state.HistoryEntryView]{gen: m.detailGen, key: "prod-01", value: []state.HistoryEntryView{{ID: 1, Action: "deploy", OK: true}}})
	if cmd := m.askSelectedDetail(); cmd != nil {
		t.Fatal("askServerHistory within factsEvery TTL must return nil")
	}
	m.serverHistory["prod-01"].asked = time.Now().Add(-factsEvery - time.Second)
	if cmd := m.askSelectedDetail(); cmd == nil {
		t.Fatal("askServerHistory after factsEvery TTL must refresh")
	}
}

func TestBackupFilesPresetSkipsAskAndOpensReview(t *testing.T) {
	m := testModel()
	m.cli.Commands = []runner.Command{
		{
			Words: []string{"backup", "files"},
			Asks:  []runner.Ask{{Question: "Back up app files and volumes? (on or off)", Value: "on"}},
			Flags: []runner.Flag{
				{Name: "app", Value: "<app>"},
				{Name: "server", Value: "<server>"},
			},
		},
	}
	m.tab = appsTab
	m.appTab = appBackupsSubTab
	m.focusDetail = true
	actions := m.detailActions()
	idx := slices.IndexFunc(actions, func(a detailAction) bool { return a.label == "Backup files: on" })
	if idx < 0 {
		t.Fatalf("missing Backup files: on action in %+v", actions)
	}
	m.actionIdx = idx
	m.pressed("enter")
	if m.asking == nil {
		t.Fatal("Backup files: on did not open review overlay")
	}
	if _, ok := m.asking.part.(*terminal.Picker); !ok {
		t.Fatalf("expected review Picker, got %T", m.asking.part)
	}
	if !slices.Contains([]string{m.asking.preview}, "moin backup files on --app umami --server prod-01") {
		t.Fatalf("unexpected preview: %q", m.asking.preview)
	}
}

func TestConfirmAddsYesOnlyAfterConfirmation(t *testing.T) {
	m := testModel()
	m.cli.Binary = "/nonexistent/moin"
	m.cli.Commands = []runner.Command{
		{
			Words:   []string{"env", "rm"},
			Confirm: "simple",
			HasYes:  true,
			Flags: []runner.Flag{
				{Name: "app", Value: "<app>"},
				{Name: "server", Value: "<server>"},
			},
		},
		{
			Words:   []string{"app", "rm"},
			Confirm: "type",
			HasYes:  true,
			Flags: []runner.Flag{
				{Name: "app", Value: "<app>"},
				{Name: "server", Value: "<server>"},
			},
		},
		{
			Words:   []string{"app", "stop"},
			Confirm: "simple",
			HasYes:  false,
			Flags: []runner.Flag{
				{Name: "app", Value: "<app>"},
				{Name: "server", Value: "<server>"},
			},
		},
	}

	m.confirmDirect([]string{"env", "rm", "API_KEY"}, "API_KEY")
	if m.asking == nil {
		t.Fatal("expected simple confirm modal")
	}
	if strings.Contains(m.asking.preview, "--yes") {
		t.Fatalf("pre-confirm preview must not contain --yes: %q", m.asking.preview)
	}
	sure := m.asking.part.(*terminal.Confirm)
	sure.Yes = true
	then := m.asking.then
	m.asking = nil
	then()
	if m.run == nil || !slices.Contains(m.run.job.args(), "--yes") {
		t.Fatalf("post-confirm args missing --yes: %v", m.run)
	}
	m.run = nil

	m.confirmDirect([]string{"app", "rm"}, "umami")
	if m.asking == nil {
		t.Fatal("expected type confirm modal")
	}
	if strings.Contains(m.asking.preview, "--yes") {
		t.Fatalf("pre-confirm preview must not contain --yes: %q", m.asking.preview)
	}
	in := m.asking.part.(*terminal.Input)
	in.Value = "umami"
	then = m.asking.then
	m.asking = nil
	then()
	if m.run == nil || !slices.Contains(m.run.job.args(), "--yes") {
		t.Fatalf("post-confirm type args missing --yes: %v", m.run)
	}
	m.run = nil

	m.confirmDirect([]string{"app", "stop"}, "")
	if m.asking == nil {
		t.Fatal("expected confirm modal for command without HasYes")
	}
	sure = m.asking.part.(*terminal.Confirm)
	sure.Yes = true
	then = m.asking.then
	m.asking = nil
	then()
	if m.run == nil || slices.Contains(m.run.job.args(), "--yes") {
		t.Fatalf("command without HasYes must not receive --yes: %v", m.run.job.args())
	}
}

func TestReloadServersOnWriteCommandEnded(t *testing.T) {
	list := []string{"prod-01", "prod-02"}
	loads := 0
	m := newModel(context.Background(), CLI{
		Servers: []string{"prod-01"},
		LoadServers: func() ([]string, error) {
			loads++
			return slices.Clone(list), nil
		},
		Status: func(context.Context, string) (daemon.Status, error) { return daemon.Status{}, nil },
	})
	m.selectedServer = "prod-01"

	m.run = &run{id: 1, job: &job{command: runner.Command{Words: []string{"app", "logs"}, Reads: true}}, found: -1}
	m.gotEnded(endedMsg{id: 1})
	if loads != 0 {
		t.Fatalf("read command must not call LoadServers, called %d times", loads)
	}

	m.run = &run{id: 2, job: &job{command: runner.Command{Words: []string{"server", "add"}}}, found: -1}
	m.gotEnded(endedMsg{id: 2})
	if loads != 1 {
		t.Fatalf("write command LoadServers calls = %d, want 1", loads)
	}
	if len(m.servers) != 2 || m.servers[1].name != "prod-02" {
		t.Fatalf("servers after add = %+v", m.servers)
	}

	list = []string{"prod-02"}
	m.run = &run{id: 3, job: &job{command: runner.Command{Words: []string{"server", "rm"}}}, found: -1}
	m.gotEnded(endedMsg{id: 3})
	if len(m.servers) != 1 || m.servers[0].name != "prod-02" {
		t.Fatalf("servers after rm = %+v", m.servers)
	}
	if m.selectedServer != "prod-02" {
		t.Fatalf("selectedServer = %q, want prod-02", m.selectedServer)
	}
}

func TestAskSelectedDetailRefreshesCloudOnTick(t *testing.T) {
	m := newModel(context.Background(), CLI{Binary: "/nonexistent/moin"})
	m.tab = cloudTab
	m.cloudLoaded = true
	m.cloudAsked = time.Now()
	if cmd := m.askSelectedDetail(); cmd != nil {
		t.Fatal("askSelectedDetail within factsEvery must return nil")
	}
	m.cloudAsked = time.Now().Add(-factsEvery - time.Second)
	if cmd := m.askSelectedDetail(); cmd == nil {
		t.Fatal("askSelectedDetail on cloudTab after factsEvery must refresh cloud")
	}
}

func TestLaunchAppSQLWriteTreatsRunAsChange(t *testing.T) {
	sqlCmd := runner.Command{
		Words: []string{"app", "sql"},
		Reads: true,
		Flags: []runner.Flag{
			{Name: "app", Value: "<app>"},
			{Name: "server", Value: "<server>"},
			{Name: "write"},
		},
	}

	m := testModel()
	m.cli.Binary = "/nonexistent-binary-for-test"

	readJob := &job{
		command: sqlCmd,
		words:   []string{"SELECT 1"},
		flags:   map[string]string{"app": "umami", "server": "prod-01"},
	}
	m.launch(readJob)
	if m.run == nil || !m.run.job.command.Reads || m.run.changes() {
		t.Fatalf("read app sql should stay Reads=true, got run=%+v", m.run)
	}
	m.closeRun()

	writeJob := &job{
		command: sqlCmd,
		words:   []string{"DELETE FROM sessions"},
		flags:   map[string]string{"app": "umami", "server": "prod-01", "write": "true"},
	}
	m.launch(writeJob)
	if m.run == nil {
		t.Fatal("expected app sql --write to launch")
	}
	if m.run.job.command.Reads {
		t.Fatal("app sql --write must set Reads=false in launch")
	}
	if !m.run.changes() {
		t.Fatal("app sql --write must report changes() == true")
	}
	if m.changeRun() != m.run {
		t.Fatal("changeRun() must return running app sql --write")
	}

	secondWrite := &job{
		command: sqlCmd,
		words:   []string{"UPDATE sessions SET x=1"},
		flags:   map[string]string{"app": "umami", "server": "prod-01", "write": "true"},
	}
	if cmd := m.launch(secondWrite); cmd != nil {
		t.Fatal("busy guard must block concurrent app sql --write")
	}

	if cmd := m.quit(); cmd != nil || m.asking == nil {
		t.Fatalf("quit must prompt while app sql --write runs, cmd=%v asking=%v", cmd, m.asking)
	}
	m.asking = nil

	r := m.run
	m.pressed("esc")
	if m.run != nil || m.background != r || r.stopped {
		t.Fatalf("esc on running app sql --write must background without stopping, run=%v bg=%v stopped=%v", m.run, m.background, r.stopped)
	}
}

func TestPendingChangesClearWhenDeployChangesOnPoll(t *testing.T) {
	m := testModel()
	key := appKey{server: "prod-01", app: "umami"}

	m.run = &run{
		id: 1,
		job: &job{
			command: runner.Command{Words: []string{"env", "set"}},
			flags:   map[string]string{"server": "prod-01", "app": "umami"},
		},
		lines: []string{terminal.Done("Saved.")},
		found: -1,
	}
	m.gotEnded(endedMsg{id: 1})
	if p, ok := m.pendingChanges[key]; !ok || p.Deploy != 12 {
		t.Fatalf("pendingChanges after env set = (%+v, %v), want Deploy=12", p, ok)
	}

	m.gotStatus(statusMsg{
		server: "prod-01",
		status: daemon.Status{
			Name: "prod-01",
			Apps: []daemon.AppStatus{{Name: "umami", Deploy: 12, Running: true}},
		},
	})
	if _, ok := m.pendingChanges[key]; !ok {
		t.Fatal("pendingChanges cleared even though deploy stayed at 12")
	}

	m.gotStatus(statusMsg{server: "prod-01", err: errors.New("ssh timeout")})
	if _, ok := m.pendingChanges[key]; !ok {
		t.Fatal("pendingChanges cleared on transient poll error")
	}

	m.gotStatus(statusMsg{
		server: "prod-01",
		status: daemon.Status{
			Name: "prod-01",
			Apps: []daemon.AppStatus{{Name: "umami", Deploy: 13, Running: true}},
		},
	})
	if _, ok := m.pendingChanges[key]; ok {
		t.Fatalf("pendingChanges stuck after external restart advanced deploy to 13: %+v", m.pendingChanges[key])
	}
}

func TestConfirmNeverPassesYesWithoutTarget(t *testing.T) {
	cases := []struct {
		name  string
		cmd   runner.Command
		flags map[string]string
	}{
		{
			name:  "app rm without app",
			cmd:   runner.Command{Words: []string{"app", "rm"}, Confirm: "type", HasYes: true, Flags: []runner.Flag{{Name: "app", Value: "<app>"}, {Name: "server", Value: "<server>"}}},
			flags: map[string]string{"server": "prod-01"},
		},
		{
			name:  "backup restore without app",
			cmd:   runner.Command{Words: []string{"backup", "restore"}, Confirm: "type", HasYes: true, Flags: []runner.Flag{{Name: "app", Value: "<app>"}, {Name: "server", Value: "<server>"}}},
			flags: map[string]string{"server": "prod-01"},
		},
		{
			name:  "app rollback without to",
			cmd:   runner.Command{Words: []string{"app", "rollback"}, Confirm: "type", HasYes: true, Flags: []runner.Flag{{Name: "to", Value: "<deploy>"}, {Name: "app", Value: "<app>"}, {Name: "server", Value: "<server>"}}},
			flags: map[string]string{"app": "umami", "server": "prod-01"},
		},
		{
			name:  "env rm without target",
			cmd:   runner.Command{Words: []string{"env", "rm"}, Confirm: "simple", HasYes: true, Flags: []runner.Flag{{Name: "app", Value: "<app>"}, {Name: "server", Value: "<server>"}}},
			flags: map[string]string{"app": "umami", "server": "prod-01"},
		},
		{
			name:  "domain rm without target",
			cmd:   runner.Command{Words: []string{"domain", "rm"}, Confirm: "simple", HasYes: true, Flags: []runner.Flag{{Name: "app", Value: "<app>"}, {Name: "server", Value: "<server>"}}},
			flags: map[string]string{"app": "umami", "server": "prod-01"},
		},
		{
			name:  "key rm without target",
			cmd:   runner.Command{Words: []string{"key", "rm"}, Confirm: "simple", HasYes: true, Flags: []runner.Flag{{Name: "server", Value: "<server>"}}},
			flags: map[string]string{"server": "prod-01"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := testModel()
			m.cli.Binary = "/nonexistent/moin"
			m.cli.Commands = []runner.Command{tc.cmd}
			j := &job{command: tc.cmd, flags: tc.flags}
			m.confirmRun(j, confirmTarget(j))
			if m.asking == nil {
				t.Fatal("expected confirm overlay")
			}
			sure, ok := m.asking.part.(*terminal.Confirm)
			if !ok {
				t.Fatalf("expected simple *terminal.Confirm when target empty, got %T", m.asking.part)
			}
			sure.Yes = true
			then := m.asking.then
			m.asking = nil
			then()
			if m.run == nil {
				t.Fatal("expected job to launch")
			}
			if slices.Contains(m.run.job.args(), "--yes") {
				t.Fatalf("launched without target must not pass --yes: %v", m.run.job.args())
			}
		})
	}
}

func TestAppEnvBulkActionAndMultilinePaste(t *testing.T) {
	m := testModel()
	m.cli.Binary = "/nonexistent/moin"
	m.cli.Commands = []runner.Command{
		{
			Words:  []string{"env", "set"},
			Asks:   []runner.Ask{{Question: "Which env var?"}},
			HasYes: true,
			Flags: []runner.Flag{
				{Name: "file", Value: "<file|->"},
				{Name: "app", Value: "<app>"},
				{Name: "server", Value: "<server>"},
			},
		},
	}
	m.tab = appsTab
	m.appTab = appEnvSubTab
	actions := m.detailActions()
	idx := slices.IndexFunc(actions, func(a detailAction) bool { return a.label == "Bulk .env" && a.hint == "env set --file -" })
	if idx < 0 {
		t.Fatalf("missing Bulk .env action on App Env sub-tab: %+v", actions)
	}
	actions[idx].run(m)
	if m.asking != nil {
		t.Fatalf("Bulk .env must launch directly without asking variable name, got asking=%+v", m.asking)
	}
	if m.run == nil {
		t.Fatal("Bulk .env did not launch run")
	}
	wantArgs := []string{"env", "set", "--file", "-", "--app", "umami", "--server", "prod-01"}
	if got := m.run.job.args(); !slices.Equal(got, wantArgs) {
		t.Fatalf("Bulk .env args = %v, want %v", got, wantArgs)
	}

	part := &terminal.Input{Question: "Paste .env lines:", Hidden: true, Multiline: true}
	m.gotQuestion(questionMsg{id: m.run.id, part: part})
	if m.asking == nil {
		t.Fatal("expected multiline input overlay")
	}
	m.Update(tea.PasteMsg{Content: "PORT=3000\r\nAPI_KEY=hunter22\r\n"})
	if part.Value != "PORT=3000\nAPI_KEY=hunter22\n" {
		t.Fatalf("pasted multiline value = %q, want preserved newlines", part.Value)
	}
	screen := ansi.Strip(m.View().Content)
	if !strings.Contains(screen, "2 lines pasted") {
		t.Errorf("multiline overlay missing line count:\n%s", screen)
	}
	if strings.Contains(screen, "hunter22") || strings.Contains(screen, "3000") {
		t.Errorf("multiline overlay leaked secret values:\n%s", screen)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !part.Done() || m.asking != nil {
		t.Fatalf("enter did not submit multiline input: done=%v asking=%v", part.Done(), m.asking)
	}
}

func TestEnvSetSingleRejectsKeyEqualsSecretBeforeLaunch(t *testing.T) {
	m := testModel()
	m.cli.Binary = "/nonexistent/moin"
	m.cli.Commands = []runner.Command{
		{
			Words:  []string{"env", "set"},
			Asks:   []runner.Ask{{Question: "Which env var?"}},
			HasYes: true,
			Flags: []runner.Flag{
				{Name: "file", Value: "<file|->"},
				{Name: "app", Value: "<app>"},
				{Name: "server", Value: "<server>"},
			},
		},
	}

	m.runAction("env set", false)
	if m.asking == nil {
		t.Fatal("expected variable name prompt")
	}
	in, ok := m.asking.part.(*terminal.Input)
	if !ok {
		t.Fatalf("expected *terminal.Input, got %T", m.asking.part)
	}
	in.Value = "API_KEY=hunter22"
	then := m.asking.then
	m.asking = nil
	then()

	if m.run != nil {
		t.Fatalf("env set must not launch when name contains =: %+v", m.run.job.args())
	}
	if m.asking != nil {
		t.Fatalf("env set must stop before review or launch when name contains =, got asking=%+v", m.asking)
	}
	plain := ansi.Strip(m.message)
	if !strings.Contains(plain, "Bulk .env") {
		t.Fatalf("message = %q, want guidance pointing to Bulk .env", plain)
	}
	if strings.Contains(plain, "hunter22") {
		t.Fatalf("message leaked secret value: %q", plain)
	}
	if in.Value != "" {
		t.Fatalf("input value was not cleared: %q", in.Value)
	}
}

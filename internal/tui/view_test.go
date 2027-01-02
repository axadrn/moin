package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/state"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
	"github.com/charmbracelet/x/ansi"
)

func testModel() *model {
	tunnelOn := true
	now := time.Now().Add(-2 * time.Hour)
	m := newModel(context.Background(), CLI{
		Servers:     []string{"prod-01"},
		Latest:      "v1.0.0-beta.51",
		Unreachable: func(err error) string { return err.Error() },
		Check:       func(protocol.DatabaseBackup, time.Time) string { return "Last check passed" },
	})
	m.servers[0] = server{
		name:     "prod-01",
		answered: true,
		status: daemon.Status{
			Name:      "prod-01",
			Version:   "v1.0.0-beta.51",
			PublicSSH: false,
			Tunnel:    &tunnelOn,
			Apps: []daemon.AppStatus{
				{Name: "umami", Deploy: 12, Running: true, Addresses: []string{"https://stats.example.com"}},
			},
		},
	}
	m.selected = appKey{server: "prod-01", app: "umami"}
	m.appBackups[m.selected] = &subCache[state.AppBackups]{
		loaded: true,
		asked:  time.Now(),
		value: state.AppBackups{
			Backups: []state.BackupView{
				state.BackupViewFromDatabase("prod-01", "umami", protocol.DatabaseBackup{
					Database: "postgres",
					Kind:     "postgres",
					Backups: []protocol.Backup{
						{ID: "20261223T120000Z", At: now, Size: 2048, Where: "bucket"},
					},
				}, time.Now(), m.cli.Check),
			},
		},
	}
	return m
}

func TestAppFactsShowsPendingRestartLineAndButton(t *testing.T) {
	m := testModel()
	m.appTab = appOverviewSubTab
	text := ansi.Strip(strings.Join(m.appFacts(m.servers[0].status.Apps[0], 80), "\n"))
	if strings.Contains(text, "Pending changes") {
		t.Fatalf("did not expect pending change line: %s", text)
	}

	m.pendingChanges[m.selected] = pendingState{Kinds: []string{"env", "domains"}, Count: 2}
	text = ansi.Strip(strings.Join(m.appFacts(m.servers[0].status.Apps[0], 80), "\n"))
	if !strings.Contains(text, "Pending changes: env, domains") {
		t.Fatalf("expected quiet pending changes line from local state: %s", text)
	}
	if !slices.ContainsFunc(m.appActions(), func(a detailAction) bool { return a.label == "Restart (apply 2)" }) {
		t.Fatalf("expected Restart (apply 2) action, got %+v", m.appActions())
	}
	var sb strings.Builder
	for _, row := range m.listLines(40) {
		sb.WriteString(ansi.Strip(row.text) + "\n")
	}
	if !strings.Contains(sb.String(), "2 pending") {
		t.Fatalf("expected sidebar pending badge, got:\n%s", sb.String())
	}

	delete(m.pendingChanges, m.selected)
	m.servers[0].status.Apps[0].NeedsRestart = true
	text = ansi.Strip(strings.Join(m.appFacts(m.servers[0].status.Apps[0], 80), "\n"))
	if !strings.Contains(text, "Pending changes") {
		t.Fatalf("expected pending change line from daemon status: %s", text)
	}
	if !slices.ContainsFunc(m.appActions(), func(a detailAction) bool { return a.label == "Restart (apply changes)" }) {
		t.Fatalf("expected Restart (apply changes) action, got %+v", m.appActions())
	}
}

func TestSubTabSnapshots(t *testing.T) {
	m := testModel()
	m.tab = appsTab
	m.focusDetail = true
	m.pendingChanges[m.selected] = pendingState{Kinds: []string{"env"}, Count: 1}
	m.appEnv[m.selected] = &subCache[[]string]{
		loaded: true,
		value:  []string{"API_KEY", "DATABASE_URL"},
	}
	m.appDomains[m.selected] = &subCache[[]state.DomainView]{
		loaded: true,
		value:  []state.DomainView{{Domain: "stats.example.com", Service: "web"}},
	}
	m.appBackups[m.selected].value.Every = "24h"
	m.appBackups[m.selected].value.Keep = "7d"
	m.appDeploys[m.selected] = &subCache[[]state.DeployView]{
		loaded: true,
		value: []state.DeployView{
			{Number: 12, Live: true, Status: "live", When: "1h ago", What: "deploy"},
			{Number: 11, Status: "done", When: "2h ago", What: "deploy"},
		},
	}
	m.appSettings[m.selected] = &subCache[state.AppSettings]{
		loaded: true,
		value: state.AppSettings{
			Password: state.PasswordView{Enabled: true, User: "owner"},
			Networks: []state.NetworkView{{Name: "shared"}},
		},
	}
	m.serverAccess[m.selectedServer] = &subCache[state.ServerAccess]{
		loaded: true,
		value: state.ServerAccess{
			Keys:       []state.KeyView{{Name: "anna", Fingerprint: "SHA256:abc"}},
			Alerts:     []string{"telegram"},
			Registries: []state.RegistryView{{Registry: "ghcr.io", User: "bot"}},
		},
	}
	m.serverBucket[m.selectedServer] = &subCache[state.BucketView]{
		loaded: true,
		value:  state.BucketView{Name: "backups-eu", Locked: true, KeyConfirmed: true},
	}

	renderPane := func() string {
		m.actionIdx = 0
		rows := m.sidePane(64)
		var out strings.Builder
		for _, r := range rows {
			out.WriteString(ansi.Strip(r.text))
			out.WriteByte('\n')
		}
		return out.String()
	}

	for _, tc := range []struct {
		sub  appSubTab
		name string
		want []string
	}{
		{appOverviewSubTab, "Overview", []string{"Pending changes: env", "Overview", "Env", "Domains", "Restart (apply 1)"}},
		{appEnvSubTab, "Env", []string{"API_KEY", "DATABASE_URL", "Set env", "Remove env: API_KEY"}},
		{appDomainsSubTab, "Domains", []string{"stats.example.com", "Edit domains in", "yml and deploy"}},
		{appBackupsSubTab, "Backups", []string{"Schedule", "every 24h, kept 7d", "Edit backups in", "postgres", "Back up", "Restore"}},
		{appDeploysSubTab, "Deploys", []string{"v12", "live", "v11", "Rollback to v11"}},
		{appSettingsSubTab, "Settings", []string{"owner", "shared", "Edit moin.yml, commit and deploy", "Set password", "Run a command", "Compose", "Remove app"}},
	} {
		m.tab = appsTab
		m.appTab = tc.sub
		snap := renderPane()
		t.Logf("\n=== App %s ===\n%s", tc.name, snap)
		for _, w := range tc.want {
			if !strings.Contains(snap, w) {
				t.Errorf("App %s snapshot missing %q:\n%s", tc.name, w, snap)
			}
		}
	}

	for _, tc := range []struct {
		sub  serverSubTab
		name string
		want []string
	}{
		{serverOverviewSubTab, "Overview", []string{"prod-01", "Overview", "Stats", "History", "Access", "Settings", "Tailscale", "Secure", "Add server"}},
		{serverAccessSubTab, "Access", []string{"anna", "telegram", "ghcr.io", "Add key", "Remove key: anna"}},
		{serverSettingsSubTab, "Settings", []string{"Destination", "backups-eu", "confirmed", "Set bucket", "Remove server"}},
	} {
		m.tab = serversTab
		m.serverTab = tc.sub
		snap := renderPane()
		t.Logf("\n=== Server %s ===\n%s", tc.name, snap)
		for _, w := range tc.want {
			if !strings.Contains(snap, w) {
				t.Errorf("Server %s snapshot missing %q:\n%s", tc.name, w, snap)
			}
		}
	}
}

func TestServerTopHistoryAndAddServer(t *testing.T) {
	m := testModel()
	m.tab = serversTab
	now := time.Now().Add(-5 * time.Minute)

	m.serverTop[m.selectedServer] = &subCache[state.ServerTopView]{
		loaded: true,
		asked:  time.Now(),
		value: state.ServerTopView{
			Server:      "prod-01",
			CPU:         23.5,
			CPUs:        4,
			Load1:       0.42,
			MemUsed:     1024 * 1024 * 1024,
			MemTotal:    4 * 1024 * 1024 * 1024,
			MemPercent:  25.0,
			DiskUsed:    20 * 1024 * 1024 * 1024,
			DiskTotal:   80 * 1024 * 1024 * 1024,
			DiskPercent: 25.0,
			Apps: []state.AppTopView{
				{Name: "umami", Containers: 2, CPU: 4.5, MemUsed: 256 * 1024 * 1024, DiskUsed: 128 * 1024 * 1024},
			},
		},
	}
	m.serverTab = serverTopSubTab
	topText := ansi.Strip(strings.Join(m.serverFacts(80), "\n"))
	for _, want := range []string{"CPU", "23.5%", "Load", "0.42 / 4", "Memory", "1.0 GB / 4.0 GB", "Disk", "20 GB / 80 GB", "APP", "RUNNING", "umami", "4.5%", "256 MB", "128 MB"} {
		if !strings.Contains(topText, want) {
			t.Errorf("server Top facts missing %q:\n%s", want, topText)
		}
	}

	m.serverHistory[m.selectedServer] = &subCache[[]state.HistoryEntryView]{
		loaded: true,
		asked:  time.Now(),
		value: []state.HistoryEntryView{
			{ID: 2, At: now, Ago: "5m ago", Who: "anna", App: "umami", Action: "deploy", Detail: "v12", OK: true},
			{ID: 1, At: now, Ago: "10m ago", Who: "bob", App: "umami", Action: "restart", OK: false, Error: "timeout"},
		},
	}
	m.serverTab = serverHistorySubTab
	historyText := ansi.Strip(strings.Join(m.serverFacts(90), "\n"))
	for _, want := range []string{"WHEN", "WHO", "APP", "ACTION", "DETAIL", "5m ago", "anna", "umami", "deploy", "v12", "bob", "restart", "timeout"} {
		if !strings.Contains(historyText, want) {
			t.Errorf("server History facts missing %q:\n%s", want, historyText)
		}
	}

	empty := newModel(context.Background(), CLI{})
	empty.tab = serversTab
	emptyActions := empty.serverActions()
	if !slices.ContainsFunc(emptyActions, func(a detailAction) bool { return a.label == "Add server" }) {
		t.Errorf("empty serverActions = %+v, want Add server", emptyActions)
	}
}

func TestQuestionModalShowsRunOutput(t *testing.T) {
	m := testModel()
	m.width, m.height = 100, 32
	r := &run{
		id:   1,
		line: "moin backup set --server prod-01",
		lines: []string{
			"Save this backup key now. It is shown only once:",
			"AGE-SECRET-KEY-1TESTKEYEXAMPLE1234567890",
		},
		found: -1,
	}
	m.run = r
	m.asking = &asking{
		title: r.line,
		run:   r,
		part:  &terminal.Confirm{Question: "Did you save it?"},
	}
	got := ansi.Strip(m.View().Content)
	for _, want := range []string{"Save this backup key now", "AGE-SECRET-KEY-1TESTKEYEXAMPLE1234567890", "Did you save it?"} {
		if !strings.Contains(got, want) {
			t.Errorf("question modal view missing %q:\n%s", want, got)
		}
	}
}

func TestEmptyViewShowsUnreachableInsteadOfNoApps(t *testing.T) {
	m := newModel(context.Background(), CLI{
		Servers:     []string{"prod-01"},
		Unreachable: func(err error) string { return "unreachable" },
	})
	m.servers[0] = server{
		name:     "prod-01",
		answered: true,
		err:      errors.New("cannot reach prod-01 over SSH"),
	}
	text := ansi.Strip(strings.Join(m.emptyLines(80), "\n"))
	if strings.Contains(text, "No apps yet") {
		t.Fatalf("unreachable server must not show No apps yet:\n%s", text)
	}
	if !strings.Contains(text, "Cannot reach prod-01") || !strings.Contains(text, "cannot reach prod-01 over SSH") {
		t.Fatalf("expected unreachable message, got:\n%s", text)
	}

	m.servers = append(m.servers, server{
		name:     "prod-02",
		answered: true,
		err:      errors.New("cannot reach prod-02 over SSH"),
	})
	multiText := ansi.Strip(strings.Join(m.emptyLines(80), "\n"))
	if strings.Contains(multiText, "No apps yet") || !strings.Contains(multiText, "Cannot reach your servers") {
		t.Fatalf("expected multi-server unreachable message, got:\n%s", multiText)
	}

	m.servers = []server{{name: "prod-01", answered: true, status: daemon.Status{Name: "prod-01"}}}
	okText := ansi.Strip(strings.Join(m.emptyLines(80), "\n"))
	if !strings.Contains(okText, "No apps yet.") {
		t.Fatalf("reachable empty server should show No apps yet., got:\n%s", okText)
	}
}

func TestServerOverviewShowsAllNeeds(t *testing.T) {
	m := testModel()
	m.tab = serversTab
	m.serverTab = serverOverviewSubTab
	m.servers[0].status.PublicSSH = true
	m.servers[0].status.Apps = []daemon.AppStatus{
		{Name: "umami", Running: false},
		{Name: "blog", Running: true, NeedsRestart: true},
	}

	overview := ansi.Strip(strings.Join(m.serverFacts(90), "\n"))
	for _, want := range []string{"Needs you", "umami crashed", "blog has", "port 22 is open to the internet"} {
		if !strings.Contains(overview, want) {
			t.Errorf("server overview missing %q:\n%s", want, overview)
		}
	}
}

func TestConfirmModalWrapsLongCommandPreview(t *testing.T) {
	m := testModel()
	m.width, m.height = 60, 24
	m.asking = &asking{
		title:   "Confirm backup restore",
		preview: "moin backup restore --app very-long-app-name --server production-eu-west-1 --backup 20261223T120000Z",
		part:    &terminal.Confirm{Question: "Run backup restore?"},
	}
	modal, _ := m.askingOverlay(56, 18)
	plain := ansi.Strip(modal)
	if !strings.Contains(plain, "20261223T120000Z") {
		t.Fatalf("confirm modal cut off end of long command preview:\n%s", plain)
	}
}

func TestEmptyServersSaysAddServerFirst(t *testing.T) {
	m := newModel(context.Background(), CLI{})
	m.width, m.height = 100, 28

	appsEmpty := ansi.Strip(strings.Join(m.emptyLines(80), "\n"))
	if !strings.Contains(appsEmpty, "Add a server first") || strings.Contains(appsEmpty, "<server>") {
		t.Fatalf("empty apps detail should say Add a server first without <server>:\n%s", appsEmpty)
	}

	var listText strings.Builder
	for _, row := range m.listLines(36) {
		listText.WriteString(ansi.Strip(row.text))
		listText.WriteByte('\n')
	}
	if !strings.Contains(listText.String(), "Add a server first") {
		t.Fatalf("empty apps list should say Add a server first:\n%s", listText.String())
	}

	m.tab = serversTab
	var srvList strings.Builder
	for _, row := range m.serverRows(36) {
		srvList.WriteString(ansi.Strip(row.text))
		srvList.WriteByte('\n')
	}
	if !strings.Contains(srvList.String(), "Add a server first") {
		t.Fatalf("empty servers list should say Add a server first:\n%s", srvList.String())
	}
}

func TestOutputModalWrapsLongBackupKeyWithoutTruncation(t *testing.T) {
	m := testModel()
	m.width, m.height = 80, 24
	secretKey := "AGE-SECRET-KEY-1" + strings.Repeat("Q", 59) + "ENDZ"
	if len(secretKey) != 79 {
		t.Fatalf("test key length = %d, want 79", len(secretKey))
	}
	solidToken := strings.Repeat("X", 75) + "TAIL"
	m.run = &run{
		id:    1,
		line:  "moin backup set --server prod-01",
		since: time.Now(),
		lines: []string{
			"Save this backup key now:",
			secretKey,
			solidToken,
		},
		found: -1,
	}
	modalText := ansi.Strip(m.outputModal(76, 16))
	if strings.Contains(modalText, "…") {
		t.Fatalf("80-column output modal truncated a long line:\n%s", modalText)
	}
	for _, rendered := range []string{modalText, ansi.Strip(m.View().Content)} {
		compact := strings.NewReplacer("│", "", "┌", "", "┐", "", "└", "", "┘", "", "─", "", " ", "", "\n", "").Replace(rendered)
		if !strings.Contains(compact, secretKey) {
			t.Fatalf("80-column output modal lost characters of 79-char backup key:\n%s", rendered)
		}
		if !strings.Contains(compact, solidToken) {
			t.Fatalf("80-column output modal lost characters of 79-char unbroken token:\n%s", rendered)
		}
	}
}

func TestMultilinePaneErrorsStaySingleLine(t *testing.T) {
	m := testModel()
	m.width, m.height = 100, 30
	errText := "ssh failed:\r\npermission denied\ncheck key"

	m.tab = appsTab
	m.appTab = appEnvSubTab
	m.appEnv[m.selected] = &subCache[[]string]{loaded: true, err: errText}
	screen := ansi.Strip(m.View().Content)
	if got := len(strings.Split(screen, "\n")); got != m.height {
		t.Fatalf("multiline env error shifted screen height to %d, want %d", got, m.height)
	}
	if !strings.Contains(screen, "ssh failed: permission denied check key") {
		t.Fatalf("multiline env error was not collapsed to one line:\n%s", screen)
	}

	m.tab = catalogTab
	m.catalogErr = errText
	screen = ansi.Strip(m.View().Content)
	if got := len(strings.Split(screen, "\n")); got != m.height {
		t.Fatalf("multiline catalog error shifted screen height to %d, want %d", got, m.height)
	}

	m.message = terminal.Failed(errText)
	if strings.ContainsAny(m.statusLine(), "\r\n") {
		t.Fatalf("statusLine leaked newline: %q", m.statusLine())
	}
}

func TestDangerStylingOnDestructiveActions(t *testing.T) {
	m := testModel()
	m.tab = appsTab
	m.appTab = appSettingsSubTab
	m.appSettings[m.selected] = &subCache[state.AppSettings]{
		loaded: true,
		value: state.AppSettings{
			Password: state.PasswordView{Enabled: true, User: "ada"},
		},
	}
	for _, want := range []string{"Remove password", "Remove app"} {
		idx := slices.IndexFunc(m.detailActions(), func(a detailAction) bool { return a.label == want })
		if idx < 0 || !m.detailActions()[idx].danger {
			t.Errorf("app settings action %q must be marked danger", want)
		}
	}

}

func TestCatalogListByCategoryAndSetUp(t *testing.T) {
	m := testModel()
	m.tab = catalogTab
	m.catalogLoaded = true
	m.catalog = []state.CatalogEntry{
		{Name: "ghost", Title: "Ghost", Category: "Websites", Pitch: "Publishing platform", Website: "https://ghost.org"},
		{Name: "umami", Title: "Umami", Category: "Analytics", Pitch: "Simple analytics", Website: "https://umami.is"},
		{Name: "grafana", Title: "Grafana", Category: "Analytics", Pitch: "Dashboards", Website: "https://grafana.com"},
	}

	want := []string{"Analytics 2", "Grafana", "Umami", "", "Websites 1", "Ghost"}
	if got := catalogSidebar(m); !slices.Equal(got, want) {
		t.Fatalf("catalog sidebar = %q, want %q", got, want)
	}

	m.move(1)
	m.move(1)
	if m.selectedCatalog != "ghost" {
		t.Fatalf("after two moves, selectedCatalog = %q, want ghost from the next category", m.selectedCatalog)
	}

	facts := ansi.Strip(strings.Join(m.catalogFacts(80), "\n"))
	if !strings.Contains(facts, "init --catalog ghost") || !strings.Contains(facts, "compose.yml") || !strings.Contains(facts, "Websites") {
		t.Fatalf("catalog facts missing init --catalog guidance:\n%s", facts)
	}
	if strings.Contains(facts, "app deploy --catalog") {
		t.Fatalf("catalog facts must not mention app deploy --catalog:\n%s", facts)
	}

	actions := m.catalogActions()
	if len(actions) != 2 || actions[0].label != "Set up" {
		t.Fatalf("catalog actions = %+v, want Set up + Open website", actions)
	}
	if actions[0].hint != "init --catalog ghost" {
		t.Fatalf("Set up runs %q", actions[0].hint)
	}

	m.move(-1)
	if m.selectedCatalog != "umami" {
		t.Fatalf("after move(-1), selectedCatalog = %q, want umami", m.selectedCatalog)
	}
}

func TestCatalogFilterHidesEmptyCategories(t *testing.T) {
	m := testModel()
	m.tab = catalogTab
	m.catalogLoaded = true
	m.catalog = []state.CatalogEntry{
		{Name: "umami", Title: "Umami", Category: "Analytics", Pitch: "Simple numbers"},
		{Name: "ghost", Title: "Ghost", Category: "Websites", Pitch: "Publishing platform"},
	}
	for filter, want := range map[string][]string{
		"ghost":     {"Websites 1", "Ghost"},
		"analytics": {"Analytics 1", "Umami"},
		"nothing":   {"No matching apps."},
	} {
		m.filter = filter
		if got := catalogSidebar(m); !slices.Equal(got, want) {
			t.Errorf("filter %q shows %q, want %q", filter, got, want)
		}
	}
}

func catalogSidebar(m *model) []string {
	var lines []string
	for _, row := range m.catalogRows(36) {
		lines = append(lines, strings.Join(strings.FieldsFunc(ansi.Strip(row.text), func(r rune) bool {
			return r == ' ' || r == '›' || r == '▌'
		}), " "))
	}
	return lines
}

func TestFolderActionsLeaveTheAppToTheFolder(t *testing.T) {
	m := testModel()
	m.tab = appsTab
	for _, words := range [][]string{{"init"}, {"app", "deploy"}} {
		command := runner.Command{Words: words, Flags: []runner.Flag{{Name: "app"}, {Name: "server"}}}
		if j, ok := m.buildJob(command, nil, false); !ok || len(j.flags) != 0 {
			t.Errorf("%v runs with %v, want no app or server of the selected row", words, j.flags)
		}
	}
	if j, _ := m.buildJob(runner.Command{Words: []string{"app", "stop"}, Flags: []runner.Flag{{Name: "app"}}}, nil, false); j.flags["app"] != m.selected.app {
		t.Errorf("app stop runs with %v, want the selected app", j.flags)
	}
	labels := []string{}
	for _, a := range m.appActions() {
		labels = append(labels, a.label)
	}
	for _, want := range []string{"Deploy", "Deploy from this folder", "Set up an app here"} {
		if !slices.Contains(labels, want) {
			t.Errorf("app actions miss %q: %v", want, labels)
		}
	}
}

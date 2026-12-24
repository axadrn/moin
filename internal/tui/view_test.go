package tui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/state"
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
			Cloud:     true,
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
	m.cloudLoaded = true
	ended := now.Add(30 * time.Minute)
	m.cloud = state.CloudView{
		SignedIn:          true,
		Mail:              "owner@example.com",
		Plan:              "Pro",
		Billing:           "https://moin.run/cloud/billing",
		StorageBytes:      4096,
		StorageLimitBytes: 1048576,
		KeepBackups:       14,
		Servers: []state.CloudServerView{{
			Name:     "prod-01",
			Cloud:    true,
			OK:       true,
			State:    "last report 1m ago",
			Reported: "1m ago",
			Domains: []state.CloudDomainView{
				{Name: "stats.example.com", State: "up", OK: true, StatusCode: 200, Checked: "18s ago"},
				{Name: "www.stats.example.com", State: "up", OK: true, StatusCode: 200, Checked: "19s ago"},
				{Name: "blog.example.com", State: "up", OK: true, Checked: "22s ago"},
				{Name: "down.example.com", State: "down: HTTP 500", OK: false, StatusCode: 500, Checked: "10s ago"},
			},
		}},
		Outages: []state.CloudOutageView{
			{Server: "prod-01", Domain: "old.example.com", Reason: "HTTP 502", StartedAt: now, EndedAt: &ended, Active: false},
			{Server: "prod-01", Domain: "down.example.com", Reason: "timeout", StartedAt: now, Active: true},
		},
		Backups: []state.CloudBackupView{
			{ID: "bk-1", Server: "prod-01", App: "umami", Database: "postgres", Size: 4096, At: now},
		},
	}
	return m
}

func TestUnifiedViewsAndFooter(t *testing.T) {
	sizes := []struct{ w, h int }{
		{120, 36},
		{80, 24},
	}
	for _, sz := range sizes {
		m := testModel()
		m.width, m.height = sz.w, sz.h

		appsView := ansi.Strip(m.View().Content)
		firstLine := strings.Split(appsView, "\n")[0]
		if firstLine != "" {
			t.Errorf("%dx%d top row is %q, want blank line", sz.w, sz.h, firstLine)
		}
		for _, want := range []string{"Apps", "Servers", "Backups", "Catalog", "Cloud", "1-5", "tabs", "move", "enter", "open", "commands", "help"} {
			if !strings.Contains(appsView, want) {
				t.Errorf("%dx%d Apps view missing %q", sz.w, sz.h, want)
			}
		}
		footerLines := universalFooter(sz.w)
		if len(footerLines) != 1 {
			t.Errorf("%dx%d footer wrapped to %d lines, want 1", sz.w, sz.h, len(footerLines))
		}
		detailFooterLines := detailFooter(sz.w)
		if len(detailFooterLines) != 1 {
			t.Errorf("%dx%d detail footer wrapped to %d lines, want 1", sz.w, sz.h, len(detailFooterLines))
		}

		m.focusDetail = true
		detailText := ansi.Strip(m.View().Content)
		for _, want := range []string{"select", "run", "back", "commands", "help"} {
			if !strings.Contains(detailText, want) {
				t.Errorf("%dx%d detail footer missing %q", sz.w, sz.h, want)
			}
		}
		m.focusDetail = false

		m.tab = serversTab
		serversText := ansi.Strip(m.View().Content)
		for _, want := range []string{"Tailscale", "Tunnel", "Cloud", "on"} {
			if !strings.Contains(serversText, want) {
				t.Errorf("%dx%d Servers view missing %q", sz.w, sz.h, want)
			}
		}

		m.tab = backupsTab
		backupsText := ansi.Strip(m.View().Content)
		for _, want := range []string{"20261223T120000Z", "bucket"} {
			if !strings.Contains(backupsText, want) {
				t.Errorf("%dx%d Backups view missing %q", sz.w, sz.h, want)
			}
		}

		m.tab = cloudTab
		m.selectedCloud = ""
		cloudScreen := ansi.Strip(m.View().Content)
		cloudText := ansi.Strip(strings.Join(m.cloudFacts(sz.w), "\n"))
		for _, want := range []string{"Account & Plan", "owner@example.com", "Pro", "Connected servers"} {
			if !strings.Contains(cloudScreen, want) {
				t.Errorf("%dx%d Cloud view missing %q", sz.w, sz.h, want)
			}
		}
		for _, want := range []string{
			"Account & Plan", "owner@example.com", "Pro", "14d lock",
			"Connected servers", "prod-01", "1 down · 3 sites",
			"Outages", "down.example.com", "old.example.com",
			"Locked off-site backups", "Stored copies", "Databases", "14 days",
		} {
			if !strings.Contains(cloudText, want) {
				t.Errorf("%dx%d Cloud account facts missing %q:\n%s", sz.w, sz.h, want, cloudText)
			}
		}
		if strings.Contains(cloudText, "www.stats.example.com") {
			t.Errorf("%dx%d Cloud account view must not dump raw domains", sz.w, sz.h)
		}
		if strings.Contains(cloudText, "/cloud/billing") {
			t.Errorf("%dx%d Cloud view must not show raw /cloud/billing link", sz.w, sz.h)
		}
		if strings.Index(cloudText, "down.example.com") > strings.Index(cloudText, "old.example.com") {
			t.Errorf("%dx%d Cloud view did not list active outage before resolved outage", sz.w, sz.h)
		}

		m.selectedCloud = "prod-01"
		srvCloudText := ansi.Strip(strings.Join(m.cloudFacts(sz.w), "\n"))
		for _, want := range []string{
			"prod-01 · Silence alerts", "Heartbeat", "Sites checked",
			"Uptime alerts", "stats.example.com + www", "200 · 18s ago",
			"blog.example.com", "up · 22s ago", "down: HTTP 500 · 10s ago",
			"Outages", "Locked off-site backups",
		} {
			if !strings.Contains(srvCloudText, want) {
				t.Errorf("%dx%d Cloud server facts missing %q:\n%s", sz.w, sz.h, want, srvCloudText)
			}
		}
		if strings.Contains(srvCloudText, "www.stats.example.com") {
			t.Errorf("%dx%d Cloud server view must group www onto apex row:\n%s", sz.w, sz.h, srvCloudText)
		}
	}
}

func TestDetailActionsCRUDParity(t *testing.T) {
	m := testModel()
	m.catalogLoaded = true
	m.catalog = []state.CatalogEntry{{Name: "umami", Title: "Umami", Category: "Analytics", Pitch: "Simple analytics"}}

	labels := func() []string {
		actions := m.detailActions()
		out := make([]string, len(actions))
		for i, a := range actions {
			out[i] = a.label
		}
		return out
	}
	assertHas := func(tabName string, got, want []string) {
		joined := "|" + strings.Join(got, "|") + "|"
		for _, w := range want {
			if !strings.Contains(joined, "|"+w+"|") {
				t.Errorf("%s detail actions missing %q (got %v)", tabName, w, got)
			}
		}
	}

	m.tab = appsTab
	m.appEnv[m.selected] = &subCache[[]string]{
		loaded: true,
		value:  []string{"DATABASE_URL"},
	}
	m.appDomains[m.selected] = &subCache[[]state.DomainView]{
		loaded: true,
		value:  []state.DomainView{{Domain: "stats.example.com"}},
	}
	m.appDeploys[m.selected] = &subCache[[]state.DeployView]{
		loaded: true,
		value: []state.DeployView{
			{Number: 12, Live: true, When: "1h ago"},
			{Number: 11, When: "2h ago"},
			{Number: 10, When: "3h ago"},
			{Number: 9, When: "4h ago"},
			{Number: 8, When: "5h ago"},
			{Number: 7, When: "6h ago"},
			{Number: 6, When: "7h ago"},
		},
	}
	m.appSettings[m.selected] = &subCache[state.AppSettings]{
		loaded: true,
		value: state.AppSettings{
			Password: state.PasswordView{Enabled: true, User: "admin"},
			Follow:   state.FollowView{Repo: "git@github.com:org/repo.git", Branch: "main"},
			Networks: []state.NetworkView{{Name: "shared"}},
		},
	}

	m.appTab = appOverviewSubTab
	assertHas("Apps Overview", labels(), []string{"Logs", "Restart", "Stop"})
	if slices.Contains(labels(), "Set env") || slices.Contains(labels(), "Add domain") {
		t.Errorf("Apps Overview leaked other sub-tab actions: %v", labels())
	}
	m.appTab = appEnvSubTab
	assertHas("Apps Env", labels(), []string{"Set env", "Remove env: DATABASE_URL"})
	if slices.Contains(labels(), "Add domain") || slices.Contains(labels(), "Remove app") {
		t.Errorf("Apps Env leaked other sub-tab actions: %v", labels())
	}
	m.appTab = appDomainsSubTab
	assertHas("Apps Domains", labels(), []string{"Add domain", "Remove domain: stats.example.com"})
	if slices.Contains(labels(), "Set env") {
		t.Errorf("Apps Domains leaked other sub-tab actions: %v", labels())
	}
	m.appTab = appBackupsSubTab
	assertHas("Apps Backups", labels(), []string{"Back up", "Schedule", "Restore"})
	m.appTab = appDeploysSubTab
	assertHas("Apps Deploys", labels(), []string{"Log", "Rollback to v11", "Rollback to v10", "Rollback to v9", "Rollback to v8", "Rollback to v7"})
	if slices.Contains(labels(), "Rollback to v6") {
		t.Errorf("Apps Deploys should cap rollback choices, got %v", labels())
	}
	m.appTab = appSettingsSubTab
	assertHas("Apps Settings", labels(), []string{
		"Set password", "Remove password", "Set follow", "Remove follow",
		"Add network", "Remove network: shared", "SQL", "Exec", "Compose", "Remove app",
	})

	m.tab = serversTab
	m.srvAccess[m.selectedServer] = &subCache[state.ServerAccess]{
		loaded: true,
		value: state.ServerAccess{
			Keys:       []state.KeyView{{Name: "anna", Fingerprint: "SHA256:abc"}},
			Alerts:     []string{"telegram"},
			Registries: []state.RegistryView{{Registry: "ghcr.io", User: "bot"}},
		},
	}
	m.serverTab = serverOverviewSubTab
	assertHas("Servers Overview", labels(), []string{"Secure", "Disconnect cloud", "Add server"})
	m.serverTab = serverAccessSubTab
	assertHas("Servers Access", labels(), []string{
		"Add key", "Remove key: anna",
		"Add alert", "Remove alert: telegram",
		"Add registry", "Remove registry: ghcr.io",
	})
	m.serverTab = serverSettingsSubTab
	assertHas("Servers Settings", labels(), []string{
		"Set bucket", "Confirm key", "New key", "Update", "Remove server",
	})

	m.tab = backupsTab
	assertHas("Backups", labels(), []string{"Filter: All", "Back up", "Restore", "Download"})
	m.cycleBackupFilter()
	assertHas("Backups bucket", labels(), []string{"Filter: Your S3"})
	m.cycleBackupFilter()
	assertHas("Backups cloud", labels(), []string{"Filter: Cloud (locked)"})
	m.cycleBackupFilter()
	assertHas("Backups all", labels(), []string{"Filter: All"})

	m.tab = catalogTab
	assertHas("Catalog", labels(), []string{"Umami"})

	m.tab = cloudTab
	m.selectedCloud = ""
	assertHas("Cloud account", labels(), []string{"Billing", "Open Backups", "Sign out"})
	m.selectedCloud = "prod-01"
	assertHas("Cloud server", labels(), []string{"Open server", "Disconnect", "Open Backups"})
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
			Follow:   state.FollowView{Repo: "git@github.com:org/repo.git", Branch: "main"},
			Networks: []state.NetworkView{{Name: "shared"}},
		},
	}
	m.srvAccess[m.selectedServer] = &subCache[state.ServerAccess]{
		loaded: true,
		value: state.ServerAccess{
			Keys:       []state.KeyView{{Name: "anna", Fingerprint: "SHA256:abc"}},
			Alerts:     []string{"telegram"},
			Registries: []state.RegistryView{{Registry: "ghcr.io", User: "bot"}},
		},
	}
	m.srvBucket[m.selectedServer] = &subCache[state.BucketView]{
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
		{appDomainsSubTab, "Domains", []string{"stats.example.com", "Add domain", "Remove domain: stats.example.com"}},
		{appBackupsSubTab, "Backups", []string{"Schedule", "every 24h, kept 7d", "postgres", "Back up", "Schedule", "Restore"}},
		{appDeploysSubTab, "Deploys", []string{"v12", "live", "v11", "Rollback to v11"}},
		{appSettingsSubTab, "Settings", []string{"owner", "shared", "Set password", "SQL", "Exec", "Compose", "Remove app"}},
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
		{serverOverviewSubTab, "Overview", []string{"prod-01", "Overview", "Access", "Settings", "Tailscale", "Secure", "Disconnect cloud"}},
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

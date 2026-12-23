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
	m.facts[m.selected] = &facts{
		loaded: true,
		asked:  time.Now(),
		backups: []protocol.DatabaseBackup{
			{
				Database: "postgres",
				Kind:     "postgres",
				Backups: []protocol.Backup{
					{ID: "20261223T120000Z", At: now, Size: 2048, Where: "bucket"},
				},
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
		cloudScreen := ansi.Strip(m.View().Content)
		cloudText := ansi.Strip(strings.Join(m.cloudFacts(sz.w), "\n"))
		for _, want := range []string{"Account & Plan", "owner@example.com", "Pro", "Outages & alerts"} {
			if !strings.Contains(cloudScreen, want) {
				t.Errorf("%dx%d Cloud view missing %q", sz.w, sz.h, want)
			}
		}
		for _, want := range []string{
			"Account & Plan", "owner@example.com", "Pro", "14d retention",
			"Outages & alerts", "down.example.com", "old.example.com",
			"Monitored servers & domains", "prod-01", "stats.example.com", "200 · 18s ago",
			"blog.example.com", "up · 22s ago", "down: HTTP 500 · 10s ago",
			"Cloud backups", "umami",
		} {
			if !strings.Contains(cloudText, want) {
				t.Errorf("%dx%d Cloud facts missing %q", sz.w, sz.h, want)
			}
		}
		if strings.Contains(cloudText, "/cloud/billing") {
			t.Errorf("%dx%d Cloud view must not show raw /cloud/billing link", sz.w, sz.h)
		}
		if strings.Index(cloudText, "down.example.com") > strings.Index(cloudText, "old.example.com") {
			t.Errorf("%dx%d Cloud view did not list active outage before resolved outage", sz.w, sz.h)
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
	m.appDetails[m.selected] = &appDetailState{
		loaded: true,
		detail: state.AppDetail{
			Domains:  []state.DomainView{{Domain: "stats.example.com"}},
			EnvNames: []string{"DATABASE_URL"},
			History: []state.DeployView{
				{Number: 12, Live: true, When: "1h ago"},
				{Number: 11, When: "2h ago"},
				{Number: 10, When: "3h ago"},
				{Number: 9, When: "4h ago"},
				{Number: 8, When: "5h ago"},
				{Number: 7, When: "6h ago"},
				{Number: 6, When: "7h ago"},
			},
			Password: state.PasswordView{Enabled: true},
			Follow:   state.FollowView{Repo: "git@github.com:org/repo.git", Branch: "main"},
			Networks: []state.NetworkView{{Name: "shared"}},
		},
	}
	assertHas("Apps", labels(), []string{
		"Logs", "Restart", "Stop", "Add domain", "Remove domain: stats.example.com", "Set env", "Remove env: DATABASE_URL",
		"Back up", "Backup schedule", "Restore backup",
		"Rollback to v11", "Rollback to v10", "Rollback to v9", "Rollback to v8", "Rollback to v7",
		"Database SQL", "Container exec", "Compose file", "Set password", "Remove password",
		"Set follow", "Remove follow", "Add network", "Remove network: shared", "Remove app",
	})
	if slices.Contains(labels(), "Rollback to v6") {
		t.Errorf("Apps detail actions should cap rollback choices, got %v", labels())
	}

	m.tab = serversTab
	m.serverDetails[m.selectedServer] = &serverDetailState{
		loaded: true,
		detail: state.ServerDetail{
			Keys:       []state.KeyView{{Name: "anna", Fingerprint: "SHA256:abc"}},
			Alerts:     []string{"telegram"},
			Registries: []state.RegistryView{{Registry: "ghcr.io", User: "bot"}},
		},
	}
	assertHas("Servers", labels(), []string{
		"Add server", "Update", "Secure (Tailscale / Tunnel)", "Disconnect cloud",
		"Set bucket", "Confirm key", "New key", "Add key", "Remove key: anna",
		"Add alert", "Remove alert: telegram", "Add registry", "Remove registry: ghcr.io", "Remove server",
	})

	m.tab = backupsTab
	assertHas("Backups", labels(), []string{"Filter: All", "Back up", "Restore", "Download"})
	m.cycleBackupFilter()
	assertHas("Backups bucket", labels(), []string{"Filter: Bucket"})
	m.cycleBackupFilter()
	assertHas("Backups cloud", labels(), []string{"Filter: Cloud"})
	m.cycleBackupFilter()
	assertHas("Backups all", labels(), []string{"Filter: All"})

	m.tab = catalogTab
	assertHas("Catalog", labels(), []string{"Umami"})

	m.tab = cloudTab
	assertHas("Cloud", labels(), []string{"Connect server", "Disconnect server", "Billing", "Logout"})
}

func TestAppFactsShowsPendingRestartBanner(t *testing.T) {
	m := testModel()
	text := ansi.Strip(strings.Join(m.appFacts(m.servers[0].status.Apps[0], 80), "\n"))
	if strings.Contains(text, "pending change") {
		t.Fatalf("did not expect pending change banner: %s", text)
	}

	m.pendingChanges[m.selected] = pendingState{Kinds: []string{"env", "domains"}, Count: 2}
	text = ansi.Strip(strings.Join(m.appFacts(m.servers[0].status.Apps[0], 80), "\n"))
	if !strings.Contains(text, "2 pending changes (env, domains) — Restart to apply") {
		t.Fatalf("expected pending changes banner from local state: %s", text)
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
	if !strings.Contains(text, "1 pending change (env) — Restart to apply") {
		t.Fatalf("expected pending change banner from daemon status: %s", text)
	}
}

package tui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/state"
	"github.com/charmbracelet/x/ansi"
)

func populatedRenderModel() *model {
	m := testModel()
	now := time.Now().Add(-5 * time.Minute)
	m.catalogLoaded = true
	m.catalog = []state.CatalogEntry{
		{Name: "umami", Title: "Umami", Category: "Analytics", Pitch: "Simple analytics"},
	}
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
		value:  []state.DeployView{{Number: 12, Live: true, Status: "live", When: "5m ago", What: "deploy"}},
	}
	m.appSettings[m.selected] = &subCache[state.AppSettings]{
		loaded: true,
		value:  state.AppSettings{Follow: state.FollowView{Repo: "org/umami", Branch: "main"}},
	}
	m.serverTop[m.selectedServer] = &subCache[state.ServerTopView]{
		loaded: true,
		value: state.ServerTopView{
			Server:      "prod-01",
			CPU:         18.5,
			CPUs:        4,
			Load1:       0.35,
			MemUsed:     1024 * 1024 * 1024,
			MemTotal:    4 * 1024 * 1024 * 1024,
			MemPercent:  25,
			DiskUsed:    10 * 1024 * 1024 * 1024,
			DiskTotal:   40 * 1024 * 1024 * 1024,
			DiskPercent: 25,
			Apps:        []state.AppTopView{{Name: "umami", Containers: 1, CPU: 4.0, MemUsed: 128 * 1024 * 1024}},
		},
	}
	m.serverHistory[m.selectedServer] = &subCache[[]state.HistoryEntryView]{
		loaded: true,
		value: []state.HistoryEntryView{
			{ID: 1, At: now, Ago: "5m ago", Who: "anna", App: "umami", Action: "deploy", Detail: "v12", OK: true},
		},
	}
	m.serverAccess[m.selectedServer] = &subCache[state.ServerAccess]{
		loaded: true,
		value:  state.ServerAccess{Keys: []state.KeyView{{Name: "anna", Fingerprint: "SHA256:abc"}}},
	}
	m.serverBucket[m.selectedServer] = &subCache[state.BucketView]{
		loaded: true,
		value:  state.BucketView{KeyPublic: "age1example", KeyConfirmed: false},
	}
	return m
}

func assertScreenClean(t *testing.T, label string, m *model) string {
	t.Helper()
	plain := ansi.Strip(m.View().Content)
	lines := strings.Split(plain, "\n")
	if len(lines) != m.height {
		t.Errorf("%s (%dx%d): rendered %d lines, want %d", label, m.width, m.height, len(lines), m.height)
	}
	lower := strings.ToLower(plain)
	for _, banned := range []string{"tailnet", "unconfirmed", "ssh:22", "\u2014"} {
		if strings.Contains(lower, banned) {
			t.Errorf("%s (%dx%d): screen contains raw jargon %q:\n%s", label, m.width, m.height, banned, plain)
		}
	}
	return plain
}

func TestTUIRendersCleanlyAtNarrowAndWideWidths(t *testing.T) {
	sizes := []struct{ w, h int }{
		{60, 20},
		{80, 24},
		{160, 48},
	}
	type screenCase struct {
		name      string
		tab       tab
		appTab    appSubTab
		serverTab serverSubTab
		cloud     string
	}
	cases := []screenCase{
		{"apps/overview", appsTab, appOverviewSubTab, serverOverviewSubTab, ""},
		{"apps/env", appsTab, appEnvSubTab, serverOverviewSubTab, ""},
		{"apps/domains", appsTab, appDomainsSubTab, serverOverviewSubTab, ""},
		{"apps/backups", appsTab, appBackupsSubTab, serverOverviewSubTab, ""},
		{"apps/deploys", appsTab, appDeploysSubTab, serverOverviewSubTab, ""},
		{"apps/settings", appsTab, appSettingsSubTab, serverOverviewSubTab, ""},
		{"servers/overview", serversTab, appOverviewSubTab, serverOverviewSubTab, ""},
		{"servers/top", serversTab, appOverviewSubTab, serverTopSubTab, ""},
		{"servers/history", serversTab, appOverviewSubTab, serverHistorySubTab, ""},
		{"servers/access", serversTab, appOverviewSubTab, serverAccessSubTab, ""},
		{"servers/settings", serversTab, appOverviewSubTab, serverSettingsSubTab, ""},
		{"backups", backupsTab, appOverviewSubTab, serverOverviewSubTab, ""},
		{"catalog", catalogTab, appOverviewSubTab, serverOverviewSubTab, ""},
		{"cloud/account", cloudTab, appOverviewSubTab, serverOverviewSubTab, ""},
		{"cloud/status", cloudTab, appOverviewSubTab, serverOverviewSubTab, "@status"},
		{"cloud/heartbeats", cloudTab, appOverviewSubTab, serverOverviewSubTab, "@heartbeats"},
		{"cloud/server", cloudTab, appOverviewSubTab, serverOverviewSubTab, "prod-01"},
	}

	for _, sz := range sizes {
		empty := newModel(context.Background(), CLI{})
		empty.width, empty.height = sz.w, sz.h
		empty.catalogLoaded = true
		empty.cloudLoaded = true

		full := populatedRenderModel()
		full.width, full.height = sz.w, sz.h

		for _, tc := range cases {
			for _, focus := range []bool{false, true} {
				empty.tab, empty.appTab, empty.serverTab, empty.selectedCloud, empty.focusDetail = tc.tab, tc.appTab, tc.serverTab, tc.cloud, focus
				assertScreenClean(t, "empty/"+tc.name, empty)

				full.tab, full.appTab, full.serverTab, full.selectedCloud, full.focusDetail = tc.tab, tc.appTab, tc.serverTab, tc.cloud, focus
				assertScreenClean(t, "full/"+tc.name, full)
			}
		}

		full.tab = cloudTab
		full.selectedCloud = ""
		accountFacts := ansi.Strip(strings.Join(full.cloudFacts(sz.w), "\n"))
		if !strings.Contains(accountFacts, "LAST REPORT") || strings.Contains(accountFacts, "HEARTBEAT") {
			t.Errorf("%dx%d cloud account facts must show LAST REPORT instead of HEARTBEAT:\n%s", sz.w, sz.h, accountFacts)
		}

		full.selectedCloud = "prod-01"
		serverFacts := ansi.Strip(strings.Join(full.cloudFacts(sz.w), "\n"))
		if !strings.Contains(serverFacts, "Last report") || strings.Contains(strings.ToLower(serverFacts), "heartbeat") {
			t.Errorf("%dx%d cloud server facts must show Last report instead of Heartbeat:\n%s", sz.w, sz.h, serverFacts)
		}
	}
}

func TestTUIEmptyServerListAllowsCreateAndAddServer(t *testing.T) {
	m := newModel(context.Background(), CLI{})
	m.width, m.height = 100, 30
	m.tab = serversTab

	actions := m.serverActions()
	if !slices.ContainsFunc(actions, func(a detailAction) bool { return a.label == "Create server" }) {
		t.Fatalf("empty serverActions missing Create server: %+v", actions)
	}
	if !slices.ContainsFunc(actions, func(a detailAction) bool { return a.label == "Add server" }) {
		t.Fatalf("empty serverActions missing Add server: %+v", actions)
	}

	screen := ansi.Strip(m.View().Content)
	if !strings.Contains(screen, "Create server") || !strings.Contains(screen, "Add server") {
		t.Fatalf("empty Servers view missing Create server / Add server:\n%s", screen)
	}

	keys := []tea.KeyPressMsg{
		{Code: 'j', Text: "j"},
		{Code: 'k', Text: "k"},
		{Code: tea.KeyEnter},
		{Code: 'j', Text: "j"},
		{Code: 'j', Text: "j"},
		{Code: 'k', Text: "k"},
		{Code: tea.KeyEnter},
		{Code: tea.KeyEscape},
		{Code: tea.KeyTab},
		{Code: 'j', Text: "j"},
		{Code: 'k', Text: "k"},
		{Code: tea.KeyTab},
		{Code: tea.KeyTab},
		{Code: tea.KeyTab},
		{Code: tea.KeyTab},
	}
	for _, msg := range keys {
		m.Update(msg)
		_ = m.View().Content
	}
	if m.tab != serversTab {
		t.Fatalf("tab after full cycle = %d, want serversTab (%d)", m.tab, serversTab)
	}
}

func TestTUIPreviewAppNeverOffersEnablePreviews(t *testing.T) {
	m := testModel()
	m.servers[0].status.Apps = []daemon.AppStatus{
		{Name: "shop", Deploy: 5, Running: true},
		{Name: "shop-pr-9", Deploy: 1, Running: true, PreviewOf: "shop"},
	}
	m.tab = appsTab
	m.appTab = appSettingsSubTab

	m.selected = appKey{server: "prod-01", app: "shop"}
	m.appSettings[m.selected] = &subCache[state.AppSettings]{loaded: true}
	parentActions := m.detailActions()
	if !slices.ContainsFunc(parentActions, func(a detailAction) bool { return a.label == "Enable previews" }) {
		t.Fatalf("parent app settings should offer Enable previews, got %+v", parentActions)
	}

	previewKey := appKey{server: "prod-01", app: "shop-pr-9"}
	m.selected = previewKey
	previewApp, ok := m.appStatus(previewKey)
	if !ok {
		t.Fatal("missing preview app in model")
	}

	settingsVariants := []state.AppSettings{
		{},
		{Preview: &state.PreviewView{Domain: "preview.example.com", Base: "main"}},
	}
	for _, sv := range settingsVariants {
		m.appSettings[previewKey] = &subCache[state.AppSettings]{loaded: true, value: sv}
		actions := m.detailActions()
		for _, a := range actions {
			if a.label == "Enable previews" || a.label == "Disable previews" {
				t.Errorf("preview app must not offer %q in settings actions", a.label)
			}
		}
		factsText := ansi.Strip(strings.Join(m.appFacts(previewApp, 90), "\n"))
		if strings.Contains(factsText, "Preview") || strings.Contains(factsText, "preview.example.com") {
			t.Errorf("preview app Settings must not render preview setup:\n%s", factsText)
		}
		m.width, m.height = 100, 30
		m.focusDetail = true
		screen := ansi.Strip(m.View().Content)
		if strings.Contains(screen, "Enable previews") || strings.Contains(screen, "Disable previews") {
			t.Errorf("preview app Settings screen must not show preview toggle:\n%s", screen)
		}
	}
}

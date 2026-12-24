package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/runner"
)

func TestMouseViewEnablesAllMotion(t *testing.T) {
	m := testModel()
	m.width, m.height = 120, 36
	v := m.View()
	if v.MouseMode != tea.MouseModeAllMotion {
		t.Fatalf("MouseMode = %v, want MouseModeAllMotion", v.MouseMode)
	}
}

func TestMouseHoverHighlightsRowsAndClearsOnKeyPress(t *testing.T) {
	m := testModel()
	m.width, m.height = 120, 36
	m.servers[0].status.Apps = append(m.servers[0].status.Apps, daemon.AppStatus{
		Name:    "blog",
		Deploy:  4,
		Running: true,
	})

	base := m.View().Content
	var blogBox rect
	for _, hit := range m.hits.masterRects {
		if hit.target.kind == rowApp && hit.target.app.app == "blog" {
			blogBox = hit.box
			break
		}
	}
	if blogBox.w == 0 {
		t.Fatal("missing blog master row rect")
	}

	m.Update(tea.MouseMotionMsg{X: blogBox.x + 1, Y: blogBox.y})
	hovered := m.View().Content
	if hovered == base {
		t.Fatal("mouse hover over inactive row did not change rendered view")
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.mouseX != -1 || m.mouseY != -1 {
		t.Fatalf("key press did not clear hover coords: (%d,%d)", m.mouseX, m.mouseY)
	}
}

func TestMouseClicksTabsMasterSubTabsAndActions(t *testing.T) {
	m := testModel()
	m.width, m.height = 120, 36
	m.servers[0].status.Apps = append(m.servers[0].status.Apps, daemon.AppStatus{
		Name:    "blog",
		Deploy:  4,
		Running: true,
	})
	m.cli.Commands = []runner.Command{
		{
			Words:   []string{"app", "restart"},
			Confirm: "simple",
			Review:  true,
			Flags: []runner.Flag{
				{Name: "app", Value: "<app>"},
				{Name: "server", Value: "<server>"},
			},
		},
	}

	m.View()
	if len(m.hits.tabRects) != len(tabNames) {
		t.Fatalf("tabRects = %d, want %d", len(m.hits.tabRects), len(tabNames))
	}

	serversHit := m.hits.tabRects[int(serversTab)]
	m.Update(tea.MouseClickMsg{X: serversHit.box.x + 1, Y: serversHit.box.y, Button: tea.MouseLeft})
	if m.tab != serversTab {
		t.Fatalf("clicking Servers tab resulted in tab %d", m.tab)
	}

	appsHit := m.hits.tabRects[int(appsTab)]
	m.Update(tea.MouseClickMsg{X: appsHit.box.x + 1, Y: appsHit.box.y, Button: tea.MouseLeft})
	if m.tab != appsTab {
		t.Fatalf("clicking Apps tab resulted in tab %d", m.tab)
	}

	m.View()
	var blogHit *masterHit
	for i := range m.hits.masterRects {
		if m.hits.masterRects[i].target.kind == rowApp && m.hits.masterRects[i].target.app.app == "blog" {
			blogHit = &m.hits.masterRects[i]
			break
		}
	}
	if blogHit == nil {
		t.Fatalf("missing master hit rect for blog in %+v", m.hits.masterRects)
	}
	m.Update(tea.MouseClickMsg{X: blogHit.box.x + 1, Y: blogHit.box.y, Button: tea.MouseLeft})
	if m.selected.app != "blog" {
		t.Fatalf("clicking blog row selected %q, want blog", m.selected.app)
	}

	m.View()
	if len(m.hits.subTabRects) != len(appSubTabNames) {
		t.Fatalf("subTabRects = %d, want %d", len(m.hits.subTabRects), len(appSubTabNames))
	}
	domainsHit := m.hits.subTabRects[int(appDomainsSubTab)]
	m.Update(tea.MouseClickMsg{X: domainsHit.box.x + 1, Y: domainsHit.box.y, Button: tea.MouseLeft})
	if m.appTab != appDomainsSubTab {
		t.Fatalf("clicking Domains sub-tab selected %d, want Domains", m.appTab)
	}

	overviewHit := m.hits.subTabRects[int(appOverviewSubTab)]
	m.Update(tea.MouseClickMsg{X: overviewHit.box.x + 1, Y: overviewHit.box.y, Button: tea.MouseLeft})
	m.View()
	if len(m.hits.actionRects) < 2 {
		t.Fatalf("expected action rects on Overview, got %+v", m.hits.actionRects)
	}
	restartHit := m.hits.actionRects[1]
	m.Update(tea.MouseClickMsg{X: restartHit.box.x + 1, Y: restartHit.box.y, Button: tea.MouseLeft})
	if !m.focusDetail || m.actionIdx != 1 {
		t.Fatalf("clicking Restart action set focus=%v idx=%d", m.focusDetail, m.actionIdx)
	}
	if m.asking == nil {
		t.Fatal("clicking Restart action did not open review overlay")
	}
}

func TestMouseOverlayDismissalAndPickerSelection(t *testing.T) {
	prev := launchBrowser
	defer func() { launchBrowser = prev }()
	var opened string
	launchBrowser = func(url string) error {
		opened = url
		return nil
	}

	m := testModel()
	m.width, m.height = 120, 36
	m.cli.Commands = []runner.Command{
		{Words: []string{"app", "restart"}, Does: "restart it"},
		{Words: []string{"app", "stop"}, Does: "stop it"},
	}

	m.openPalette()
	m.View()
	if len(m.hits.pickerRects) != 2 {
		t.Fatalf("pickerRects = %d, want 2", len(m.hits.pickerRects))
	}
	second := m.hits.pickerRects[1]
	m.Update(tea.MouseClickMsg{X: second.box.x + 1, Y: second.box.y, Button: tea.MouseLeft})
	if m.asking == nil || m.asking.title != build.Name+" app stop" {
		t.Fatalf("clicking second palette row opened %+v, want %s app stop review", m.asking, build.Name)
	}

	m.View()
	m.Update(tea.MouseClickMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	if m.asking != nil {
		t.Fatal("clicking outside asking overlay did not dismiss it")
	}

	m.help = true
	m.View()
	if m.hits.helpDocsRect.w == 0 {
		t.Fatal("help overlay did not record helpDocsRect")
	}
	m.Update(tea.MouseClickMsg{X: m.hits.helpDocsRect.x + 1, Y: m.hits.helpDocsRect.y, Button: tea.MouseLeft})
	if m.help {
		t.Fatal("clicking docs link in help did not close help")
	}
	if opened == "" {
		t.Fatal("clicking docs link in help did not open docs")
	}

	m.help = true
	m.View()
	m.Update(tea.MouseClickMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	if m.help {
		t.Fatal("clicking outside help overlay did not close it")
	}

	m.run = &run{
		id:    5,
		job:   &job{command: runner.Command{Words: []string{"app", "logs"}, Reads: true}},
		lines: []string{"line 1", "line 2", "line 3", "line 4", "line 5"},
		found: -1,
	}
	m.View()
	m.Update(tea.MouseClickMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	if m.run != nil {
		t.Fatal("clicking outside output modal did not close it")
	}
}

func TestMouseWheelScrolling(t *testing.T) {
	m := testModel()
	m.width, m.height = 120, 36
	m.servers[0].status.Apps = append(m.servers[0].status.Apps, daemon.AppStatus{
		Name:    "blog",
		Deploy:  2,
		Running: true,
	})
	m.View()

	m.Update(tea.MouseWheelMsg{
		X:      m.hits.masterPane.x + 1,
		Y:      m.hits.masterPane.y + 1,
		Button: tea.MouseWheelDown,
	})
	if m.selected.app != "blog" {
		t.Fatalf("wheel down over master selected %q, want blog", m.selected.app)
	}
	m.Update(tea.MouseWheelMsg{
		X:      m.hits.masterPane.x + 1,
		Y:      m.hits.masterPane.y + 1,
		Button: tea.MouseWheelUp,
	})
	if m.selected.app != "umami" {
		t.Fatalf("wheel up over master selected %q, want umami", m.selected.app)
	}

	m.Update(tea.MouseWheelMsg{
		X:      m.hits.detailPane.x + 1,
		Y:      m.hits.detailPane.y + 1,
		Button: tea.MouseWheelDown,
	})
	if !m.focusDetail || m.actionIdx != 1 {
		t.Fatalf("wheel down over detail gave focus=%v actionIdx=%d", m.focusDetail, m.actionIdx)
	}

	m.run = &run{
		id:    7,
		job:   &job{command: runner.Command{Words: []string{"app", "logs"}, Reads: true}},
		lines: []string{"1", "2", "3", "4", "5", "6", "7"},
		found: -1,
	}
	m.View()
	m.Update(tea.MouseWheelMsg{X: 10, Y: 10, Button: tea.MouseWheelUp})
	if m.run.scroll != 3 {
		t.Fatalf("wheel up in output modal set scroll=%d, want 3", m.run.scroll)
	}
	m.Update(tea.MouseWheelMsg{X: 10, Y: 10, Button: tea.MouseWheelDown})
	if m.run.scroll != 0 {
		t.Fatalf("wheel down in output modal set scroll=%d, want 0", m.run.scroll)
	}
}

func TestMouseStalePickerAndSubTabSafety(t *testing.T) {
	m := testModel()
	m.width, m.height = 120, 36
	m.cli.Commands = []runner.Command{
		{Words: []string{"app", "restart"}, Does: "restart it"},
		{Words: []string{"app", "stop"}, Does: "stop it"},
		{Words: []string{"server", "rm"}, Does: "remove it"},
	}

	m.openPalette()
	m.View()
	if len(m.hits.pickerRects) != 3 {
		t.Fatalf("pickerRects = %d, want 3", len(m.hits.pickerRects))
	}
	staleHit := m.hits.pickerRects[2]
	for _, r := range "restart" {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	m.Update(tea.MouseClickMsg{X: staleHit.box.x + 1, Y: staleHit.box.y, Button: tea.MouseLeft})
	if m.asking == nil || m.asking.title != "Commands" {
		t.Fatalf("clicking stale picker row should be ignored, got asking=%+v", m.asking)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})

	m.tab = appsTab
	m.View()
	if len(m.hits.subTabRects) != len(appSubTabNames) {
		t.Fatalf("subTabRects = %d, want %d", len(m.hits.subTabRects), len(appSubTabNames))
	}
	m.selectTab(serversTab)
	if len(m.hits.subTabRects) != 0 {
		t.Fatalf("selectTab did not clear stale subTabRects: %d", len(m.hits.subTabRects))
	}
	m.hits.subTabRects = []subTabHit{{box: rect{x: 10, y: 5, w: 8, h: 1}, index: 5}}
	m.Update(tea.MouseClickMsg{X: 11, Y: 5, Button: tea.MouseLeft})
	if m.serverTab != serverOverviewSubTab {
		t.Fatalf("out-of-range subTab click changed serverTab to %d", m.serverTab)
	}
}

func TestMouseTallOverlayClipsHitRects(t *testing.T) {
	m := testModel()
	m.width, m.height = 100, 12
	m.help = true
	m.View()

	topRows := 3
	bodyRows := max(m.height-topRows-len(append([]string{"", ""}, m.keys(m.width-4)...)), 3)
	maxY := topRows + bodyRows
	if m.hits.overlayRect.y+m.hits.overlayRect.h > maxY {
		t.Fatalf("overlayRect bottom %d exceeds body bottom %d", m.hits.overlayRect.y+m.hits.overlayRect.h, maxY)
	}
	if m.hits.helpDocsRect.h > 0 && m.hits.helpDocsRect.y >= maxY {
		t.Fatalf("helpDocsRect y=%d not clipped below %d", m.hits.helpDocsRect.y, maxY)
	}
}

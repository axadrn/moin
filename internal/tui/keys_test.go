package tui

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/state"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/charmbracelet/x/ansi"
)

var arrows = map[string]string{"up": "↑", "down": "↓", "left": "←", "right": "→"}

func TestEveryModeShowsItsOwnKeys(t *testing.T) {
	var global []string
	for _, k := range append(globalKeys.keys, backgroundKeys.keys...) {
		global = append(global, k.keys...)
	}
	for _, each := range append(modes, globalKeys, backgroundKeys) {
		shown := strings.Join(footer(0, each), " ")
		var used []string
		for _, k := range each.keys {
			if !strings.Contains(shown, k.label) || !strings.Contains(shown, k.does) {
				t.Errorf("%s: the footer does not show %s %s", each.name, k.label, k.does)
			}
			for _, pressed := range k.keys {
				if slices.Contains(used, pressed) {
					t.Errorf("%s: %s is used twice", each.name, pressed)
				}
				if each.name != globalKeys.name && each.name != backgroundKeys.name && slices.Contains(global, pressed) {
					t.Errorf("%s: %s is a global key too", each.name, pressed)
				}
				if !strings.Contains(k.label, cmp.Or(arrows[pressed], pressed)) {
					t.Errorf("%s: the label %q does not show %s", each.name, k.label, pressed)
				}
				used = append(used, pressed)
			}
		}
	}
	for _, part := range []terminal.Part{&terminal.Picker{}, &terminal.Input{}} {
		keys := part.Keys()
		for index := 0; index < len(keys); index += 2 {
			if runes := []rune(keys[index]); len(runes) == 1 && unicode.IsLetter(runes[0]) {
				t.Errorf("%T types text, but binds the letter %s", part, keys[index])
			}
		}
	}
}

func TestThePaletteListsEveryCommand(t *testing.T) {
	commands := []runner.Command{{Does: "every server"}, {Words: []string{"app", "restart"}, Does: "start it again"}}
	m := newModel(context.Background(), CLI{Commands: commands})
	m.openPalette()
	p, ok := m.asking.part.(*terminal.Picker)
	if !ok || len(p.Choices) != len(commands) {
		t.Fatalf("the palette shows %v", m.asking)
	}
	for index, command := range commands {
		if p.Choices[index].Name != command.Name() {
			t.Errorf("row %d is %q, want %q", index, p.Choices[index].Name, command.Name())
		}
	}
}

func TestEnterFocusesDetailInsteadOfLaunchingLogs(t *testing.T) {
	m := testModel()
	m.pressed("enter")
	if !m.focusDetail {
		t.Fatal("enter on Apps did not focus the detail pane")
	}
	if m.run != nil {
		t.Fatal("enter on Apps blindly launched a command")
	}
	m.pressed("esc")
	if m.focusDetail {
		t.Fatal("esc on detail pane did not return focus to master list")
	}
	m.pressed("right")
	if m.focusDetail {
		t.Fatal("right arrow should switch sub-tab without hijacking focus")
	}
	if m.appTab != appEnvSubTab {
		t.Fatalf("right arrow moved appTab to %d, want Env", m.appTab)
	}
	m.pressed("left")
	if m.appTab != appOverviewSubTab {
		t.Fatalf("left arrow moved appTab to %d, want Overview", m.appTab)
	}
}

func TestConfirmIsCopyOnlyNeverInserts(t *testing.T) {
	prev := copyText
	defer func() { copyText = prev }()

	var copied string
	copyText = func(text string) (tea.Cmd, error) {
		copied = text
		return nil, nil
	}

	m := testModel()
	j := &job{
		command: runner.Command{Words: []string{"app", "rm"}, Confirm: "type", Flags: []runner.Flag{{Name: "app", Value: "<app>"}, {Name: "server", Value: "<server>"}}},
		flags:   map[string]string{"app": "umami", "server": "prod-01"},
	}
	target := confirmTarget(j)
	if target != "umami" {
		t.Fatalf("confirmTarget returned %q, want %q", target, "umami")
	}
	m.confirmRun(j, target)
	if m.asking == nil {
		t.Fatal("confirmRun did not open confirm overlay")
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	input, ok := m.asking.part.(*terminal.Input)
	if !ok {
		t.Fatalf("confirm part is %T, want *terminal.Input", m.asking.part)
	}
	if input.Value != "" {
		t.Fatalf("tab auto-inserted %q into confirm input", input.Value)
	}

	m.Update(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
	if copied != "umami" {
		t.Fatalf("ctrl+y copied %q, want %q", copied, "umami")
	}
	if input.Value != "" {
		t.Fatalf("ctrl+y inserted %q into confirm input instead of copy only", input.Value)
	}
	if !m.asking.copied {
		t.Fatal("ctrl+y did not mark confirm overlay as copied")
	}

	overlay := ansi.Strip(m.View().Content)
	if !strings.Contains(overlay, "$ "+build.Name+" app rm") {
		t.Errorf("confirm overlay missing live CLI preview")
	}
	if strings.Contains(strings.ToLower(overlay), "insert") {
		t.Errorf("confirm overlay still mentions insert")
	}
	if !strings.Contains(overlay, "copied") {
		t.Errorf("confirm overlay missing copied status")
	}
}

func TestDirectRemoveDomainOpensConfirmImmediately(t *testing.T) {
	m := testModel()
	m.cli.Commands = []runner.Command{
		{
			Words:   []string{"domain", "rm"},
			Asks:    []runner.Ask{{Question: "Which domain?"}},
			Confirm: "simple",
			Flags: []runner.Flag{
				{Name: "app", Value: "<app>", Does: "the app"},
				{Name: "server", Value: "<server>", Does: "the server"},
				{Name: "yes", Does: "do it without asking"},
			},
			Review: true,
		},
	}
	m.appDomains[m.selected] = &subCache[[]state.DomainView]{
		loaded: true,
		value:  []state.DomainView{{Domain: "stats.example.com"}},
	}
	m.tab = appsTab
	m.appTab = appDomainsSubTab
	m.focusDetail = true
	actions := m.detailActions()
	idx := slices.IndexFunc(actions, func(a detailAction) bool {
		return a.label == "Remove domain: stats.example.com"
	})
	if idx < 0 {
		t.Fatalf("missing direct Remove domain action in %v", actions)
	}
	m.actionIdx = idx
	m.pressed("enter")
	if m.asking == nil {
		t.Fatal("pressing enter on Remove domain did not open confirm overlay")
	}
	if _, ok := m.asking.part.(*terminal.Confirm); !ok {
		t.Fatalf("expected direct simple Confirm, got %T", m.asking.part)
	}
	if m.asking.copy != "" {
		t.Fatalf("simple confirm copy target is %q, want empty", m.asking.copy)
	}
	if !strings.Contains(m.asking.preview, "domain rm stats.example.com --app umami --server prod-01") || strings.Contains(m.asking.preview, "--yes") {
		t.Fatalf("unexpected preview: %q", m.asking.preview)
	}
	if !strings.HasPrefix(m.asking.title, "Confirm ") {
		t.Fatalf("expected Confirm title, got %q", m.asking.title)
	}
}

func TestEscAndQCloseRunningReadStreamImmediately(t *testing.T) {
	for _, key := range []string{"esc", "q"} {
		t.Run(key, func(t *testing.T) {
			m := testModel()
			r := &run{
				id:    1,
				job:   &job{command: runner.Command{Words: []string{"app", "logs"}, Reads: true}},
				line:  build.Name + " app logs --follow --app umami --server prod-01",
				found: -1,
			}
			m.run = r
			m.pressed(key)
			if m.run != nil {
				t.Fatalf("%s did not close running read stream overlay immediately", key)
			}
			if !r.stopped {
				t.Fatalf("%s did not mark running read stream as stopped", key)
			}
			m.gotEnded(endedMsg{id: 1, err: context.Canceled})
			if strings.Contains(strings.ToLower(m.message), "context canceled") {
				t.Fatalf("%s leaked context canceled message: %q", key, m.message)
			}
		})
	}
}

func TestCancelledMutatingRunShowsCalmStatus(t *testing.T) {
	m := testModel()
	r := &run{
		id:    2,
		job:   &job{command: runner.Command{Words: []string{"app", "restart"}, Reads: false}},
		line:  build.Name + " app restart --app umami --server prod-01",
		found: -1,
	}
	m.run = r
	m.pressed("ctrl+c")
	if !r.stopped {
		t.Fatal("ctrl+c on mutating run did not mark run stopped")
	}
	m.gotEnded(endedMsg{id: 2, err: context.Canceled})
	result := ansi.Strip(r.result())
	if !strings.Contains(result, "stopped watching") {
		t.Fatalf("cancelled run result is %q, want stopped watching", result)
	}
	if strings.Contains(strings.ToLower(result), "context canceled") {
		t.Fatalf("cancelled run result leaked context canceled: %q", result)
	}
	if !strings.Contains(ansi.Strip(m.message), "stopped watching") {
		t.Fatalf("model message is %q, want stopped watching", ansi.Strip(m.message))
	}
	modal := ansi.Strip(m.outputModal(80, 20))
	if !strings.Contains(modal, "stopped watching") {
		t.Fatalf("output modal missing stopped watching badge/status: %q", modal)
	}
	if strings.Contains(strings.ToLower(modal), "context canceled") {
		t.Fatalf("output modal leaked context canceled: %q", modal)
	}
}

func TestQClosesFinishedChangeOutputInsteadOfQuitting(t *testing.T) {
	m := testModel()
	m.run = &run{
		id:    1,
		job:   &job{command: runner.Command{Words: []string{"app", "restart"}, Reads: false}},
		line:  build.Name + " app restart --app umami --server prod-01",
		ended: true,
		found: -1,
	}
	if cmd := m.pressed("q"); cmd != nil {
		t.Fatalf("q on finished change output returned cmd %v, want nil (close, not quit)", cmd)
	}
	if m.run != nil {
		t.Fatal("q did not close finished change output")
	}

	m.run = &run{
		id:    2,
		job:   &job{command: runner.Command{Words: []string{"app", "deploy"}, Reads: false}},
		line:  build.Name + " app deploy --app umami --server prod-01",
		ended: false,
		found: -1,
	}
	m.pressed("q")
	if m.asking == nil || m.asking.title != "Quit" {
		t.Fatalf("q while change is still running should ask Quit confirm, got %+v", m.asking)
	}
}

func TestDetailModeBindsBackupNowShortcut(t *testing.T) {
	m := testModel()
	m.cli.Commands = []runner.Command{
		{
			Words: []string{"backup", "add"},
			Flags: []runner.Flag{
				{Name: "app", Value: "<app>"},
				{Name: "server", Value: "<server>"},
			},
			Review: true,
		},
	}
	m.tab = backupsTab
	m.focusDetail = true
	m.pressed("c")
	if m.asking == nil || !strings.Contains(m.asking.preview, "backup add") {
		t.Fatalf("c in detailMode did not open backup add: %+v", m.asking)
	}
}

func TestHelpScrollsAndClosesOnQEscQuestion(t *testing.T) {
	m := testModel()
	m.width, m.height = 80, 24
	m.pressed("?")
	if !m.help {
		t.Fatal("? did not open help")
	}
	first := ansi.Strip(m.View().Content)
	if m.helpMax == 0 {
		t.Fatal("expected help to require scrolling at 80x24")
	}
	m.pressed("j")
	if !m.help || m.helpScroll != 1 {
		t.Fatalf("j in help gave help=%v scroll=%d, want true and 1", m.help, m.helpScroll)
	}
	m.pressed("down")
	if !m.help || m.helpScroll != 2 {
		t.Fatalf("down in help gave help=%v scroll=%d, want true and 2", m.help, m.helpScroll)
	}
	scrolled := ansi.Strip(m.View().Content)
	if scrolled == first {
		t.Fatal("scrolling help did not change rendered view")
	}
	m.pressed("k")
	if !m.help || m.helpScroll != 1 {
		t.Fatalf("k in help gave help=%v scroll=%d, want true and 1", m.help, m.helpScroll)
	}
	m.pressed("up")
	if !m.help || m.helpScroll != 0 {
		t.Fatalf("up in help gave help=%v scroll=%d, want true and 0", m.help, m.helpScroll)
	}
	m.pressed("x")
	if !m.help {
		t.Fatal("unbound key should not close scrollable help")
	}
	for _, closer := range []string{"q", "esc", "?"} {
		m.help = true
		m.helpScroll = 2
		m.pressed(closer)
		if m.help || m.helpScroll != 0 {
			t.Fatalf("%s did not close help and reset scroll: help=%v scroll=%d", closer, m.help, m.helpScroll)
		}
	}
}

func TestDetailPaneScrollsWithPgUpPgDown(t *testing.T) {
	m := testModel()
	m.width, m.height = 100, 18
	m.tab = cloudTab
	m.selectedCloud = ""
	before := ansi.Strip(m.View().Content)
	if m.detail.max == 0 {
		t.Fatal("expected Cloud Account detail pane to exceed height 18")
	}
	m.pressed("pgdown")
	if !m.detail.pinned || m.detail.offset == 0 {
		t.Fatalf("pgdown did not scroll detail pane: %+v", m.detail)
	}
	after := ansi.Strip(m.View().Content)
	if after == before {
		t.Fatal("pgdown did not change rendered detail pane")
	}
	m.pressed("pgup")
	if m.detail.offset != 0 {
		t.Fatalf("pgup did not scroll back to top: %+v", m.detail)
	}
}

func TestPollKeepsSelectedActionByLabel(t *testing.T) {
	m := testModel()
	m.tab = appsTab
	m.appTab = appSettingsSubTab
	m.appSettings[m.selected] = &subCache[state.AppSettings]{
		loaded: true,
		value:  state.AppSettings{},
	}
	m.pressed("enter")
	actions := m.detailActions()
	for m.actionIdx < len(actions)-1 && actions[m.actionIdx].label != "Remove app" {
		m.pressed("down")
	}
	if m.actionKey != "Remove app" {
		t.Fatalf("selected actionKey = %q, want Remove app", m.actionKey)
	}
	oldIdx := m.actionIdx

	m.Update(cacheMsg[appKey, state.AppSettings]{
		gen: m.detailGen,
		key: m.selected,
		value: state.AppSettings{
			Password: state.PasswordView{Enabled: true, User: "ada"},
			Follow:   state.FollowView{Repo: "git@github.com:org/repo.git", Branch: "main"},
			Networks: []state.NetworkView{{Name: "shared"}},
		},
	})
	updated := m.detailActions()
	if updated[m.actionIdx].label != "Remove app" {
		t.Fatalf("after poll, actionIdx %d points to %q, want Remove app", m.actionIdx, updated[m.actionIdx].label)
	}
	if m.actionIdx <= oldIdx {
		t.Fatalf("expected actionIdx to shift right from %d to stay on Remove app, got %d", oldIdx, m.actionIdx)
	}
}

func TestSubTabNavigationKeys(t *testing.T) {
	m := testModel()
	m.tab = appsTab
	if m.appTab != appOverviewSubTab {
		t.Fatalf("initial appTab = %d, want Overview", m.appTab)
	}
	m.pressed("]")
	if m.appTab != appEnvSubTab {
		t.Fatalf("] from master moved to %d, want Env", m.appTab)
	}
	m.pressed("[")
	if m.appTab != appOverviewSubTab {
		t.Fatalf("[ from master moved to %d, want Overview", m.appTab)
	}
	m.pressed("enter")
	if !m.focusDetail {
		t.Fatal("enter did not focus detail")
	}
	m.pressed("right")
	if m.appTab != appEnvSubTab {
		t.Fatalf("right in detail moved to %d, want Env", m.appTab)
	}
	m.pressed("l")
	if m.appTab != appDomainsSubTab {
		t.Fatalf("l in detail moved to %d, want Domains", m.appTab)
	}
	m.pressed("h")
	if m.appTab != appEnvSubTab {
		t.Fatalf("h in detail moved to %d, want Env", m.appTab)
	}
	m.pressed("left")
	if m.appTab != appOverviewSubTab || !m.focusDetail {
		t.Fatalf("left from Env moved to (%d, focus=%v), want (Overview, focus=true)", m.appTab, m.focusDetail)
	}
	m.pressed("esc")
	if m.focusDetail {
		t.Fatal("esc from detail did not return focus to master")
	}
	m.tab = appsTab
	m.appTab = appOverviewSubTab
	if cmd := m.askSelectedDetail(); cmd != nil {
		t.Fatal("askSelectedDetail on App Overview must not fire extra calls")
	}
	m.tab = serversTab
	m.serverTab = serverOverviewSubTab
	if cmd := m.askSelectedDetail(); cmd != nil {
		t.Fatal("askSelectedDetail on Server Overview must not fire extra calls")
	}
}

func TestCtrlKPaletteAndSlashFilter(t *testing.T) {
	m := testModel()
	m.cli.Commands = []runner.Command{
		{Words: []string{"app", "restart"}, Does: "restart an app"},
		{Words: []string{"server", "rm"}, Does: "remove a server"},
	}
	m.servers[0].status.Apps = append(m.servers[0].status.Apps, daemon.AppStatus{Name: "blog", Deploy: 2, Running: true})

	m.Update(tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
	if m.asking == nil || m.asking.title != "Commands" {
		t.Fatalf("ctrl+k did not open Commands palette: %+v", m.asking)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.asking != nil {
		t.Fatal("esc did not close Commands palette")
	}

	m.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	if m.asking != nil {
		t.Fatal("/ must not open Commands palette")
	}
	if !m.filtering {
		t.Fatal("/ did not enter inline filter mode")
	}
	for _, r := range "blo" {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if m.filter != "blo" {
		t.Fatalf("filter = %q, want %q", m.filter, "blo")
	}
	if m.selected.app != "blog" {
		t.Fatalf("selected app after filter = %q, want blog", m.selected.app)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.filtering {
		t.Fatal("enter did not leave filter input mode")
	}
	if m.filter != "blo" {
		t.Fatalf("enter cleared filter %q", m.filter)
	}
	screen := ansi.Strip(m.View().Content)
	if !strings.Contains(screen, "/ blo") {
		t.Errorf("filtered view missing inline filter indicator:\n%s", screen)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.filter != "" {
		t.Fatalf("esc did not clear active filter: %q", m.filter)
	}

	m.run = &run{
		id:    9,
		job:   &job{command: runner.Command{Words: []string{"app", "logs"}, Reads: true}},
		lines: []string{"hello world"},
		found: -1,
	}
	m.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	if m.asking == nil || m.asking.title != "Find" {
		t.Fatalf("/ in output view did not open Find: %+v", m.asking)
	}
}

func TestContextDocsShortcut(t *testing.T) {
	prev := launchBrowser
	defer func() { launchBrowser = prev }()

	var opened string
	launchBrowser = func(url string) error {
		opened = url
		return nil
	}

	m := testModel()
	cases := []struct {
		tab    tab
		appTab appSubTab
		srvTab serverSubTab
		cloud  string
		want   string
	}{
		{appsTab, appOverviewSubTab, serverOverviewSubTab, "", "https://" + build.Name + ".run/docs/deploy"},
		{appsTab, appEnvSubTab, serverOverviewSubTab, "", "https://" + build.Name + ".run/docs/deploy#env-vars"},
		{appsTab, appDomainsSubTab, serverOverviewSubTab, "", "https://" + build.Name + ".run/docs/deploy#domains"},
		{appsTab, appBackupsSubTab, serverOverviewSubTab, "", "https://" + build.Name + ".run/docs/backups"},
		{appsTab, appDeploysSubTab, serverOverviewSubTab, "", "https://" + build.Name + ".run/docs/deploy#every-deploy"},
		{appsTab, appSettingsSubTab, serverOverviewSubTab, "", "https://" + build.Name + ".run/docs/deploy#password"},
		{serversTab, appOverviewSubTab, serverOverviewSubTab, "", "https://" + build.Name + ".run/docs/security"},
		{serversTab, appOverviewSubTab, serverTopSubTab, "", "https://" + build.Name + ".run/docs/cli"},
		{serversTab, appOverviewSubTab, serverHistorySubTab, "", "https://" + build.Name + ".run/docs/teams"},
		{serversTab, appOverviewSubTab, serverAccessSubTab, "", "https://" + build.Name + ".run/docs/teams"},
		{serversTab, appOverviewSubTab, serverSettingsSubTab, "", "https://" + build.Name + ".run/docs/config"},
		{backupsTab, appOverviewSubTab, serverOverviewSubTab, "", "https://" + build.Name + ".run/docs/backups"},
		{catalogTab, appOverviewSubTab, serverOverviewSubTab, "", "https://" + build.Name + ".run/docs/catalog"},
		{cloudTab, appOverviewSubTab, serverOverviewSubTab, "", "https://" + build.Name + ".run/docs/cloud"},
		{cloudTab, appOverviewSubTab, serverOverviewSubTab, "@status", "https://" + build.Name + ".run/docs/cloud#public-status-pages"},
		{cloudTab, appOverviewSubTab, serverOverviewSubTab, "@heartbeats", "https://" + build.Name + ".run/docs/cloud#cron-heartbeats"},
	}
	for _, tc := range cases {
		m.tab = tc.tab
		m.appTab = tc.appTab
		m.serverTab = tc.srvTab
		m.selectedCloud = tc.cloud
		opened = ""
		m.pressed("D")
		if opened != tc.want {
			t.Errorf("D on (%d,%d,%d,%q) opened %q, want %q", tc.tab, tc.appTab, tc.srvTab, tc.cloud, opened, tc.want)
		}
	}
}

func TestForceRemoveServerAction(t *testing.T) {
	m := testModel()
	m.cli.Commands = []runner.Command{
		{
			Words:   []string{"server", "rm"},
			Confirm: "type",
			Review:  true,
			Flags: []runner.Flag{
				{Name: "server", Value: "<server>", Does: "the server"},
				{Name: "force", Does: "forget even if apps still run or server is gone"},
				{Name: "yes", Does: "do it without asking"},
			},
		},
	}
	m.tab = serversTab
	m.serverTab = serverSettingsSubTab
	m.focusDetail = true
	actions := m.detailActions()
	idx := slices.IndexFunc(actions, func(a detailAction) bool {
		return a.label == "Force remove server"
	})
	if idx < 0 {
		t.Fatalf("missing Force remove server action in %+v", actions)
	}
	if actions[idx].hint != "Forget even if apps still run or server is gone" {
		t.Fatalf("unexpected hint: %q", actions[idx].hint)
	}
	if !actions[idx].danger {
		t.Fatal("Force remove server must be marked danger")
	}
	m.actionIdx = idx
	m.pressed("enter")
	if m.asking == nil {
		t.Fatal("Force remove server did not open review overlay")
	}
	if !strings.Contains(m.asking.preview, "server rm --server prod-01 --force") {
		t.Fatalf("preview = %q, want --server prod-01 --force", m.asking.preview)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.asking == nil || m.asking.copy != "prod-01" {
		t.Fatalf("Force remove server did not require type confirmation for prod-01: %+v", m.asking)
	}
	if _, ok := m.asking.part.(*terminal.Input); !ok {
		t.Fatalf("expected *terminal.Input type confirm, got %T", m.asking.part)
	}
}

func TestSoftBlockTabsWidthStable(t *testing.T) {
	first := ansi.Strip(tabRow(tabNames, 0))
	for i := 1; i < len(tabNames); i++ {
		other := ansi.Strip(tabRow(tabNames, i))
		if len(other) != len(first) {
			t.Errorf("tabRow width jumped on tab %d: %q vs %q", i, other, first)
		}
	}
	styled := tabRow(tabNames, 0)
	if strings.Contains(styled, "\x1b[4m") || strings.Contains(styled, ";4m") {
		t.Errorf("active tab must not use underline: %q", styled)
	}
}

func TestConfirmRunPassesYesAfterTypeConfirm(t *testing.T) {
	m := testModel()
	m.cli.Binary = "/nonexistent-binary-for-test"
	j := &job{
		command: runner.Command{
			Words:   []string{"server", "rm"},
			Confirm: "type",
			HasYes:  true,
			Flags: []runner.Flag{
				{Name: "server", Value: "<server>"},
				{Name: "force"},
			},
		},
		flags: map[string]string{"server": "prod-01", "force": "true"},
	}
	m.confirmRun(j, "prod-01")
	if m.asking == nil {
		t.Fatal("confirmRun did not open type confirmation")
	}
	for _, r := range "prod-01" {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if j.flags["yes"] != "true" {
		t.Fatalf("confirmRun did not set --yes after type confirmation: flags=%v", j.flags)
	}
	if m.run == nil || !strings.Contains(m.run.line, "--yes") {
		t.Fatalf("launched run missing --yes: run=%+v", m.run)
	}
}

func TestSelectionStaysPinnedOnTransientPollError(t *testing.T) {
	m := newModel(context.Background(), CLI{
		Servers:     []string{"prod-01", "prod-02"},
		Unreachable: func(err error) string { return "unreachable" },
	})
	m.gotStatus(statusMsg{
		server: "prod-01",
		status: daemon.Status{
			Name: "prod-01",
			Apps: []daemon.AppStatus{{Name: "umami", Deploy: 3, Running: true}},
		},
	})
	m.gotStatus(statusMsg{
		server: "prod-02",
		status: daemon.Status{
			Name: "prod-02",
			Apps: []daemon.AppStatus{{Name: "blog", Deploy: 1, Running: true}},
		},
	})
	m.selected = appKey{server: "prod-02", app: "blog"}

	m.gotStatus(statusMsg{server: "prod-02", err: errors.New("connection timed out")})
	if m.selected != (appKey{server: "prod-02", app: "blog"}) {
		t.Fatalf("selection jumped to %+v on transient poll error, want prod-02/blog", m.selected)
	}

	m.gotStatus(statusMsg{
		server: "prod-02",
		status: daemon.Status{
			Name: "prod-02",
			Apps: []daemon.AppStatus{{Name: "blog", Deploy: 1, Running: true}},
		},
	})
	if m.selected != (appKey{server: "prod-02", app: "blog"}) {
		t.Fatalf("selection after recovery = %+v, want prod-02/blog", m.selected)
	}

	m.gotStatus(statusMsg{
		server: "prod-02",
		status: daemon.Status{Name: "prod-02"},
	})
	if m.selected != (appKey{server: "prod-01", app: "umami"}) {
		t.Fatalf("selection after app actually removed = %+v, want prod-01/umami", m.selected)
	}
}

func TestOutputShortcutsTargetShownRunInsteadOfSelection(t *testing.T) {
	prev := launchBrowser
	defer func() { launchBrowser = prev }()
	var opened string
	launchBrowser = func(url string) error {
		opened = url
		return nil
	}

	m := testModel()
	m.servers = append(m.servers, server{
		name:     "prod-02",
		answered: true,
		status: daemon.Status{
			Name: "prod-02",
			Apps: []daemon.AppStatus{
				{Name: "blog", Deploy: 2, Running: true, Addresses: []string{"https://blog.example.com"}},
			},
		},
	})
	m.cli.Commands = []runner.Command{
		{
			Words:  []string{"app", "restart"},
			Review: true,
			Flags: []runner.Flag{
				{Name: "app", Value: "<app>"},
				{Name: "server", Value: "<server>"},
			},
		},
	}
	m.selected = appKey{server: "prod-02", app: "blog"}
	m.run = &run{
		id: 1,
		job: &job{
			command: runner.Command{Words: []string{"app", "logs"}, Reads: true},
			flags:   map[string]string{"server": "prod-01", "app": "umami"},
		},
		found: -1,
	}

	m.pressed("o")
	if opened != "https://stats.example.com" {
		t.Fatalf("o in output view opened %q, want https://stats.example.com", opened)
	}

	m.pressed("r")
	if m.asking == nil {
		t.Fatal("r in output view did not open restart review")
	}
	if !strings.Contains(m.asking.preview, "--app umami --server prod-01") {
		t.Fatalf("r in output view targeted wrong app/server: %q", m.asking.preview)
	}
}

func TestCtrlCCancelsRunningChangeWhileSearching(t *testing.T) {
	m := testModel()
	r := &run{
		id:    1,
		job:   &job{command: runner.Command{Words: []string{"app", "deploy"}, Reads: false}},
		lines: []string{"building image", "starting app"},
		find:  "image",
		found: 0,
	}
	m.run = r

	cmd := m.pressed("ctrl+c")
	if cmd != nil {
		t.Fatal("ctrl+c while searching a running change must not quit")
	}
	if m.asking != nil {
		t.Fatalf("ctrl+c while searching a running change opened prompt %+v instead of cancelling", m.asking)
	}
	if !r.stopped {
		t.Fatal("ctrl+c while searching a running change did not cancel the run")
	}

	r.ended = true
	r.stopped = false
	if cmd := m.pressed("ctrl+c"); cmd == nil {
		t.Fatal("ctrl+c while searching an ended run should quit")
	}
}

func TestWatchChangeSwapsInsteadOfDroppingRunningChange(t *testing.T) {
	m := testModel()
	endedBg := &run{
		id:    1,
		job:   &job{command: runner.Command{Words: []string{"app", "restart"}}},
		line:  build.Name + " app restart --app umami --server prod-01",
		ended: true,
		err:   errors.New("restart failed"),
		found: -1,
	}
	running := &run{
		id:      2,
		job:     &job{command: runner.Command{Words: []string{"app", "deploy"}}},
		line:    build.Name + " app deploy --app umami --server prod-01",
		pending: []terminal.Part{&terminal.Confirm{Question: "Continue deploy?"}},
		found:   -1,
	}
	m.background = endedBg
	m.run = running

	m.pressed("w")
	if m.run != endedBg {
		t.Fatalf("after first w, m.run = %+v, want endedBg", m.run)
	}
	if m.background != running {
		t.Fatalf("after first w, m.background = %+v, want running change preserved", m.background)
	}
	if m.changeRun() != running {
		t.Fatalf("changeRun() = %+v, want running", m.changeRun())
	}

	m.pressed("w")
	if m.run != running {
		t.Fatalf("after second w, m.run = %+v, want running", m.run)
	}
	if m.background != nil {
		t.Fatalf("after second w, m.background = %+v, want nil", m.background)
	}
	if m.asking == nil || m.asking.run != running {
		t.Fatalf("after second w, pending question on running change did not open: %+v", m.asking)
	}
}

func TestPaletteAndLaunchBlockServerOnlyCommands(t *testing.T) {
	commands := []runner.Command{
		{Words: []string{"app", "restart"}, Does: "restart an app"},
		{Words: []string{"daemon", "unlock"}, Does: "reopen ssh"},
		{Words: []string{"daemon", "uninstall"}, Does: "remove daemon"},
		{Words: []string{"web"}, Does: "open local web UI"},
		{Words: []string{"on-server", "status"}, Does: "server internal"},
		{Words: []string{"server", "rm"}, Does: "forget a server"},
	}
	m := newModel(context.Background(), CLI{Commands: commands, Binary: "/nonexistent/moin"})
	m.openPalette()
	p, ok := m.asking.part.(*terminal.Picker)
	if !ok {
		t.Fatalf("palette part is %T, want *terminal.Picker", m.asking.part)
	}
	if len(p.Choices) != 2 {
		t.Fatalf("palette listed %d choices %+v, want 2", len(p.Choices), p.Choices)
	}
	if p.Choices[0].Name != build.Name+" app restart" || p.Choices[1].Name != build.Name+" server rm" {
		t.Fatalf("unexpected palette choices: %+v", p.Choices)
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.asking == nil || m.asking.title != build.Name+" server rm" {
		t.Fatalf("picking second filtered palette item opened %+v, want server rm", m.asking)
	}
	m.asking = nil

	for _, blocked := range [][]string{{"daemon", "unlock"}, {"web"}, {"on-server", "status"}} {
		m.message = ""
		m.run = nil
		j := &job{command: runner.Command{Words: blocked}}
		if cmd := m.launch(j); cmd != nil {
			t.Errorf("launch(%v) returned cmd, want nil", blocked)
		}
		if m.run != nil {
			t.Errorf("launch(%v) started a run", blocked)
		}
		if m.message == "" {
			t.Errorf("launch(%v) did not report rejection message", blocked)
		}
	}
}

func TestAppShortcutsScopedToAppsTab(t *testing.T) {
	prev := launchBrowser
	defer func() { launchBrowser = prev }()
	opened := ""
	launchBrowser = func(url string) error {
		opened = url
		return nil
	}

	m := testModel()
	m.cli.Commands = []runner.Command{
		{Words: []string{"app", "restart"}, Review: true},
		{Words: []string{"app", "rollback"}, Review: true},
		{Words: []string{"domain"}, Reads: true},
		{Words: []string{"network"}, Reads: true},
		{Words: []string{"backup", "add"}, Review: true},
		{Words: []string{"backup", "restore"}, Review: true},
		{Words: []string{"app", "compose"}, Reads: true},
	}

	keys := []string{"o", "r", "b", "d", "n", "c", "R", "C"}
	for _, tabCase := range []tab{serversTab, catalogTab, cloudTab} {
		for _, focus := range []bool{false, true} {
			m.tab = tabCase
			m.focusDetail = focus
			for _, k := range keys {
				opened = ""
				m.asking = nil
				m.run = nil
				m.pressed(k)
				if opened != "" || m.asking != nil || m.run != nil {
					t.Errorf("tab=%d focus=%v key=%q triggered app shortcut (opened=%q asking=%v run=%v)", tabCase, focus, k, opened, m.asking != nil, m.run != nil)
				}
			}
		}
	}

	m.tab = appsTab
	m.focusDetail = true
	m.servers[0].status.Apps = nil
	m.selected = appKey{}
	for _, k := range keys {
		opened = ""
		m.asking = nil
		m.run = nil
		m.pressed(k)
		if opened != "" || m.asking != nil || m.run != nil {
			t.Errorf("empty appsTab key=%q triggered app shortcut", k)
		}
	}

	m = testModel()
	m.cli.Commands = []runner.Command{
		{Words: []string{"app", "restart"}, Review: true, Flags: []runner.Flag{{Name: "app", Value: "<app>"}, {Name: "server", Value: "<server>"}}},
		{Words: []string{"app", "rollback"}, Review: true},
		{Words: []string{"domain"}, Reads: true},
		{Words: []string{"network"}, Reads: true},
		{Words: []string{"backup", "add"}, Review: true},
		{Words: []string{"backup", "restore"}, Review: true},
		{Words: []string{"app", "compose"}, Reads: true},
	}
	nonAppRuns := []*run{
		{
			id:    1,
			job:   &job{command: runner.Command{Words: []string{"history"}, Reads: true}, flags: map[string]string{"server": "prod-01"}},
			found: -1,
		},
		{
			id:    2,
			job:   &job{command: runner.Command{Words: []string{"history"}, Reads: true}, flags: map[string]string{"server": "prod-01"}},
			ended: true,
			found: -1,
		},
		{
			id:    3,
			job:   &job{command: runner.Command{Words: []string{"cloud", "billing"}, Reads: true}, flags: map[string]string{}},
			ended: true,
			found: -1,
		},
	}
	for _, r := range nonAppRuns {
		m.tab = appsTab
		m.run = r
		for _, k := range keys {
			opened = ""
			m.asking = nil
			m.pressed(k)
			if opened != "" || m.asking != nil || m.run != r {
				t.Errorf("non-app run %v (ended=%v) key=%q triggered app shortcut", r.job.command.Words, r.ended, k)
			}
		}
	}

	for _, ended := range []bool{false, true} {
		m.run = &run{
			id:    4,
			job:   &job{command: runner.Command{Words: []string{"app", "logs"}, Reads: true}, flags: map[string]string{"server": "prod-01", "app": "umami"}},
			ended: ended,
			found: -1,
		}
		opened = ""
		m.asking = nil
		m.pressed("o")
		if opened != "https://stats.example.com" {
			t.Errorf("app run (ended=%v) o opened %q, want https://stats.example.com", ended, opened)
		}
		m.pressed("r")
		if m.asking == nil || !strings.Contains(m.asking.preview, "app restart") {
			t.Errorf("app run (ended=%v) r did not open app restart review: %+v", ended, m.asking)
		}
	}
}

func TestDisappearingAppResetsDetailFocus(t *testing.T) {
	m := testModel()
	m.servers[0].status.Apps = []daemon.AppStatus{
		{Name: "umami", Deploy: 12, Running: true},
		{Name: "blog", Deploy: 4, Running: true},
	}
	m.selected = appKey{server: "prod-01", app: "blog"}
	m.tab = appsTab
	m.appTab = appSettingsSubTab
	m.focusDetail = true
	m.actionKey = "Remove app"
	m.syncAction()
	if m.actionKey != "Remove app" {
		t.Fatalf("setup failed: actionKey = %q", m.actionKey)
	}

	m.gotStatus(statusMsg{
		server: "prod-01",
		status: daemon.Status{
			Name: "prod-01",
			Apps: []daemon.AppStatus{{Name: "umami", Deploy: 12, Running: true}},
		},
	})
	if m.selected.app != "umami" {
		t.Fatalf("selected app = %q, want umami", m.selected.app)
	}
	if m.focusDetail {
		t.Fatal("focusDetail stayed true after selected app disappeared")
	}
	if m.appTab != appOverviewSubTab {
		t.Fatalf("appTab = %d, want Overview", m.appTab)
	}
	if m.actionIdx != 0 || m.actionKey == "Remove app" {
		t.Fatalf("action cursor not reset: idx=%d key=%q", m.actionIdx, m.actionKey)
	}
}

func TestDuplicateAlertLabelsStayDistinct(t *testing.T) {
	m := testModel()
	m.width, m.height = 120, 36
	m.cli.Binary = "/nonexistent-binary-for-test"
	m.cli.Commands = []runner.Command{
		{
			Words:   []string{"alert", "rm"},
			Confirm: "simple",
			HasYes:  true,
			Flags:   []runner.Flag{{Name: "server", Value: "<server>"}},
		},
	}
	m.tab = serversTab
	m.serverTab = serverAccessSubTab
	m.serverAccess[m.selectedServer] = &subCache[state.ServerAccess]{
		loaded: true,
		value: state.ServerAccess{
			Alerts: []string{"slack hooks.slack.com", "slack hooks.slack.com"},
		},
	}

	m.pressed("enter")
	m.pressed("down")
	m.pressed("down")
	if m.actionIdx != 2 || m.detailActions()[m.actionIdx].hint != "#1" {
		t.Fatalf("expected alert #1 at idx 2, got idx=%d hint=%q", m.actionIdx, m.detailActions()[m.actionIdx].hint)
	}

	m.pressed("down")
	if m.actionIdx != 3 || m.detailActions()[m.actionIdx].hint != "#2" {
		t.Fatalf("down arrow did not move to alert #2: idx=%d hint=%q", m.actionIdx, m.detailActions()[m.actionIdx].hint)
	}

	m.pressed("down")
	if m.actionIdx != 4 || m.detailActions()[m.actionIdx].label != "Add registry" {
		t.Fatalf("down arrow past alert #2 stuck at idx=%d label=%q", m.actionIdx, m.detailActions()[m.actionIdx].label)
	}

	m.pressed("up")
	if m.actionIdx != 3 || m.detailActions()[m.actionIdx].hint != "#2" {
		t.Fatalf("up arrow back to alert #2 got idx=%d hint=%q", m.actionIdx, m.detailActions()[m.actionIdx].hint)
	}

	m.serverAccess[m.selectedServer].value.Keys = []state.KeyView{{Name: "anna", Fingerprint: "SHA256:abc"}}
	m.syncAction()
	if m.actionIdx != 4 || m.detailActions()[m.actionIdx].hint != "#2" {
		t.Fatalf("poll shifted alert #2 away: idx=%d hint=%q", m.actionIdx, m.detailActions()[m.actionIdx].hint)
	}

	m.pressed("enter")
	if m.asking == nil {
		t.Fatal("enter on alert #2 did not open confirm overlay")
	}
	if !strings.Contains(m.asking.preview, "alert rm 2") || strings.Contains(m.asking.preview, "alert rm 1") {
		t.Fatalf("confirm preview targeted wrong alert: %q", m.asking.preview)
	}
	m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if m.run == nil {
		t.Fatal("confirming alert #2 did not launch command")
	}
	if !strings.Contains(m.run.line, "alert rm 2") || !strings.Contains(m.run.line, "--yes") || strings.Contains(m.run.line, "alert rm 1") {
		t.Fatalf("launched wrong alert removal: %q", m.run.line)
	}

	m.run = nil
	m.asking = nil
	m.View()
	var secondHit *actionHit
	for i := range m.hits.actionRects {
		if m.hits.actionRects[i].actionIdx == 4 {
			secondHit = &m.hits.actionRects[i]
			break
		}
	}
	if secondHit == nil {
		t.Fatalf("missing action hit for alert #2 in %+v", m.hits.actionRects)
	}
	m.Update(tea.MouseClickMsg{X: secondHit.box.x + 1, Y: secondHit.box.y, Button: tea.MouseLeft})
	if m.asking == nil || !strings.Contains(m.asking.preview, "alert rm 2") || strings.Contains(m.asking.preview, "alert rm 1") {
		t.Fatalf("clicking alert #2 opened wrong confirm: %+v", m.asking)
	}
}

func TestShortTerminalBlocksInvisibleConfirm(t *testing.T) {
	m := testModel()
	m.width, m.height = 80, 11
	sure := &terminal.Confirm{Question: "Run domain rm?"}
	ran := false
	m.askPreview("Confirm domain rm", build.Name+" domain rm stats.example.com --app umami --server prod-01", "", sure, func() tea.Cmd {
		ran = sure.Yes
		return nil
	})
	if m.overlayVisible() {
		t.Fatal("expected overlayVisible=false for direct confirm at height 11")
	}
	if overlay, _ := m.overlay(5); overlay != "" {
		t.Fatalf("expected no overlay at height 11, got %q", overlay)
	}
	screen := ansi.Strip(m.View().Content)
	if !strings.Contains(screen, "taller") || !strings.Contains(screen, "cancel") {
		t.Fatalf("short terminal screen missing taller/cancel hint:\n%s", screen)
	}
	m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(tea.PasteMsg{Content: "y"})
	if ran || sure.Yes || m.asking == nil {
		t.Fatalf("invisible confirm accepted answer at height 11: ran=%v yes=%v asking=%v", ran, sure.Yes, m.asking != nil)
	}
	if !strings.Contains(ansi.Strip(m.statusLine()), "taller") {
		t.Fatalf("expected taller warning in status line, got %q", m.statusLine())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.asking != nil {
		t.Fatal("esc did not cancel confirm on short terminal")
	}

	m.width, m.height = 80, 13
	m.message = ""
	r := &run{
		id:    1,
		line:  build.Name + " backup set --server prod-01",
		lines: []string{"Save this key:", "line 2", "line 3", "AGE-SECRET-KEY-TEST"},
		found: -1,
	}
	m.run = r
	sureWire := &terminal.Confirm{Question: "Did you save it?"}
	ranWire := false
	m.asking = &asking{
		title: r.line,
		run:   r,
		part:  sureWire,
		then: func() tea.Cmd {
			ranWire = sureWire.Yes
			return nil
		},
	}
	if m.overlayVisible() {
		t.Fatal("expected overlayVisible=false for wire prompt with output at height 13")
	}
	m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(tea.PasteMsg{Content: "y"})
	if ranWire || sureWire.Yes || m.asking == nil {
		t.Fatalf("invisible wire prompt accepted answer at height 13: ran=%v yes=%v asking=%v", ranWire, sureWire.Yes, m.asking != nil)
	}
	if !strings.Contains(ansi.Strip(m.statusLine()), "taller") {
		t.Fatalf("expected taller warning in status line for wire prompt, got %q", m.statusLine())
	}

	m.Update(tea.WindowSizeMsg{Width: 80, Height: 18})
	if !m.overlayVisible() {
		t.Fatal("expected overlayVisible=true after resizing to height 18")
	}
	if strings.Contains(ansi.Strip(m.statusLine()), "taller") {
		t.Fatalf("expected resize warning to clear after resizing, got %q", m.statusLine())
	}
	tall := ansi.Strip(m.View().Content)
	if !strings.Contains(tall, "Did you save it?") || !strings.Contains(tall, "AGE-SECRET-KEY-TEST") {
		t.Fatalf("resized wire prompt missing question or output:\n%s", tall)
	}
	m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if !ranWire || !sureWire.Yes || m.asking != nil {
		t.Fatalf("wire prompt did not accept y after resize: ran=%v yes=%v asking=%v", ranWire, sureWire.Yes, m.asking != nil)
	}
}

func TestNarrowTerminalBlocksInvisibleConfirm(t *testing.T) {
	m := testModel()
	m.width, m.height = 20, 24
	sure := &terminal.Confirm{Question: "Remove umami?"}
	ran := false
	m.ask("Confirm", sure, func() tea.Cmd {
		ran = sure.Yes
		return nil
	})
	if overlay, _ := m.overlay(18); overlay != "" {
		t.Fatalf("expected no overlay at width 20, got %q", overlay)
	}
	m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(tea.PasteMsg{Content: "y"})
	if ran || sure.Yes || m.asking == nil {
		t.Fatalf("invisible confirm accepted answer: ran=%v yes=%v asking=%v", ran, sure.Yes, m.asking != nil)
	}
	if !strings.Contains(ansi.Strip(m.statusLine()), "Widen") {
		t.Fatalf("expected widen warning in status line, got %q", m.statusLine())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.asking != nil {
		t.Fatal("esc did not cancel confirm on narrow terminal")
	}
}

func TestFooterAndHelpAccuracy(t *testing.T) {
	prev := launchBrowser
	defer func() { launchBrowser = prev }()
	opened := ""
	launchBrowser = func(url string) error {
		opened = url
		return nil
	}

	m := testModel()
	m.cli.Commands = []runner.Command{{Words: []string{"app", "restart"}, Does: "restart"}}

	m.focusDetail = true
	for _, tabCase := range []tab{appsTab, serversTab} {
		m.tab = tabCase
		got := ansi.Strip(strings.Join(m.keys(100), " "))
		if !strings.Contains(got, "←→") {
			t.Errorf("tab %d detail footer missing ←→ tabs: %q", tabCase, got)
		}
	}
	for _, tabCase := range []tab{backupsTab, catalogTab, cloudTab} {
		m.tab = tabCase
		got := ansi.Strip(strings.Join(m.keys(100), " "))
		if strings.Contains(got, "←→") {
			t.Errorf("tab %d detail footer must not show ←→ tabs: %q", tabCase, got)
		}
	}

	m.focusDetail = false
	m.run = &run{
		id:    1,
		job:   &job{command: runner.Command{Words: []string{"app", "logs"}, Reads: true}},
		lines: []string{"hello"},
		find:  "hello",
		found: 0,
	}
	searchFoot := ansi.Strip(strings.Join(m.keys(100), " "))
	if !strings.Contains(searchFoot, "n") || !strings.Contains(searchFoot, "next") || !strings.Contains(searchFoot, "clear") {
		t.Errorf("search footer missing n next / esc clear: %q", searchFoot)
	}

	m.help = true
	helpText := ansi.Strip(strings.Join(m.helpLines(), "\n"))
	if !strings.Contains(helpText, "close") || strings.Contains(helpText, "quit") {
		t.Errorf("help over output should show q close instead of q quit:\n%s", helpText)
	}

	m.pressed("D")
	if m.help || opened == "" {
		t.Fatalf("D while help open gave help=%v opened=%q", m.help, opened)
	}

	m.help = true
	m.pressed("ctrl+k")
	if m.help || m.asking == nil || m.asking.title != "Commands" {
		t.Fatalf("ctrl+k while help open gave help=%v asking=%+v", m.help, m.asking)
	}

	m.asking = nil
	m.run = nil
	m.help = true
	if cmd := m.pressed("ctrl+c"); cmd == nil || m.help {
		t.Fatalf("ctrl+c while help open should close help and quit: help=%v cmd=%v", m.help, cmd)
	}
}

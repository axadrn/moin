package tui

import (
	"cmp"
	"context"
	"io"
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
	"github.com/axadrn/moin/protocol"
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
	copyText = func(text string) error {
		copied = text
		return nil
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
	if !strings.Contains(m.asking.preview, "domain rm stats.example.com --app umami --server prod-01 --yes") {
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
	if !strings.Contains(result, "cancelled") {
		t.Fatalf("cancelled run result is %q, want cancelled", result)
	}
	if strings.Contains(strings.ToLower(result), "context canceled") {
		t.Fatalf("cancelled run result leaked context canceled: %q", result)
	}
	if !strings.Contains(ansi.Strip(m.message), "cancelled") {
		t.Fatalf("model message is %q, want cancelled", ansi.Strip(m.message))
	}
	modal := ansi.Strip(m.outputModal(80, 20))
	if !strings.Contains(modal, "cancelled") {
		t.Fatalf("output modal missing cancelled badge/status: %q", modal)
	}
	if strings.Contains(strings.ToLower(modal), "context canceled") {
		t.Fatalf("output modal leaked context canceled: %q", modal)
	}
}

func TestAskFactsIsStrictlyLazyForSelectedAppOnly(t *testing.T) {
	var asked []appKey
	m := newModel(context.Background(), CLI{
		Servers: []string{"prod-01"},
		RollbackDeploys: func(_ context.Context, server, app string, _ io.Writer) ([]daemon.RollbackDeploy, error) {
			asked = append(asked, appKey{server: server, app: app})
			return nil, nil
		},
		Backups: func(context.Context, string, string, io.Writer) ([]protocol.DatabaseBackup, error) {
			return nil, nil
		},
		Unreachable: func(err error) string { return err.Error() },
	})
	m.servers[0] = server{
		name:     "prod-01",
		answered: true,
		status: daemon.Status{
			Name: "prod-01",
			Apps: []daemon.AppStatus{
				{Name: "alpha", Running: true},
				{Name: "beta", Running: true},
				{Name: "gamma", Running: true},
			},
		},
	}
	m.selected = appKey{server: "prod-01", app: "beta"}
	m.tab = backupsTab
	cmd := m.askFacts()
	if cmd == nil {
		t.Fatal("askFacts returned nil for selected app")
	}
	_ = cmd()
	if !slices.Equal(asked, []appKey{{server: "prod-01", app: "beta"}}) {
		t.Fatalf("askFacts fetched %v, want only selected app beta", asked)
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
		want   string
	}{
		{appsTab, appOverviewSubTab, serverOverviewSubTab, "https://" + build.Name + ".run/docs/deploy"},
		{appsTab, appEnvSubTab, serverOverviewSubTab, "https://" + build.Name + ".run/docs/deploy#env-vars"},
		{appsTab, appDomainsSubTab, serverOverviewSubTab, "https://" + build.Name + ".run/docs/deploy#domains"},
		{appsTab, appBackupsSubTab, serverOverviewSubTab, "https://" + build.Name + ".run/docs/backups"},
		{appsTab, appDeploysSubTab, serverOverviewSubTab, "https://" + build.Name + ".run/docs/deploy#every-deploy"},
		{appsTab, appSettingsSubTab, serverOverviewSubTab, "https://" + build.Name + ".run/docs/deploy#password"},
		{serversTab, appOverviewSubTab, serverOverviewSubTab, "https://" + build.Name + ".run/docs/security"},
		{serversTab, appOverviewSubTab, serverAccessSubTab, "https://" + build.Name + ".run/docs/teams"},
		{serversTab, appOverviewSubTab, serverSettingsSubTab, "https://" + build.Name + ".run/docs/config"},
		{backupsTab, appOverviewSubTab, serverOverviewSubTab, "https://" + build.Name + ".run/docs/backups"},
		{catalogTab, appOverviewSubTab, serverOverviewSubTab, "https://" + build.Name + ".run/docs/catalog"},
		{cloudTab, appOverviewSubTab, serverOverviewSubTab, "https://" + build.Name + ".run/docs/cloud"},
	}
	for _, tc := range cases {
		m.tab = tc.tab
		m.appTab = tc.appTab
		m.serverTab = tc.srvTab
		opened = ""
		m.pressed("D")
		if opened != tc.want {
			t.Errorf("D on (%d,%d,%d) opened %q, want %q", tc.tab, tc.appTab, tc.srvTab, opened, tc.want)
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
			Flags: []runner.Flag{
				{Name: "server", Value: "<server>"},
				{Name: "force"},
				{Name: "yes"},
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

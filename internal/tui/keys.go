package tui

import (
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/ui/terminal"
)

type key struct {
	keys  []string
	label string
	does  string
	do    func(m *model, pressed string) tea.Cmd
}

type mode struct {
	name string
	keys []key
}

func shortcut(index int) func(m *model, pressed string) tea.Cmd {
	return func(m *model, _ string) tea.Cmd { return m.runLine(shortcuts[index]) }
}

var shortcuts = []string{"app logs --follow", "app restart", "app rollback", "domain", "network", "backup restore", "backup add"}

var (
	selectKey = key{[]string{"up", "down"}, "↑↓", "select", (*model).moveKey}
	scrollKey = key{[]string{"up", "down"}, "↑↓", "scroll", (*model).scrollKey}

	globalKeys = mode{"Everywhere", []key{
		{[]string{"1", "2", "3"}, "1 2 3", "tabs", (*model).tabKey},
		{[]string{"ctrl+k"}, "ctrl+k", "commands", func(m *model, _ string) tea.Cmd { return m.openPalette() }},
		{[]string{"?"}, "?", "help", func(m *model, _ string) tea.Cmd { m.help = true; return nil }},
		{[]string{"q"}, "q", "quit", func(m *model, _ string) tea.Cmd { return m.quit() }},
	}}
	appsMode = mode{"Apps", []key{
		selectKey,
		{[]string{"l"}, "l", "logs", shortcut(0)},
		{[]string{"r"}, "r", "restart", shortcut(1)},
		{[]string{"b"}, "b", "rollback", shortcut(2)},
		{[]string{"d"}, "d", "domains", shortcut(3)},
		{[]string{"n"}, "n", "networks", shortcut(4)},
	}}
	serversMode = mode{"Servers", []key{
		selectKey,
		{[]string{"enter"}, "enter", "its apps", (*model).serverApps},
	}}
	backupsMode = mode{"Backups", []key{
		selectKey,
		{[]string{"enter"}, "enter", "restore", shortcut(5)},
		{[]string{"c"}, "c", "copy now", shortcut(6)},
	}}
	runningMode = mode{"While a command runs", []key{
		scrollKey,
		{[]string{"esc"}, "esc", "stop", (*model).stopKey},
	}}
	endedMode = mode{"After a command", []key{
		scrollKey,
		{[]string{"esc"}, "esc", "back", func(m *model, _ string) tea.Cmd { m.closeRun(); return nil }},
	}}
	modes = []mode{appsMode, serversMode, backupsMode, runningMode, endedMode}
)

func Shortcuts() []string {
	return shortcuts
}

func (m *model) mode() mode {
	switch {
	case m.run != nil && m.run.ended:
		return endedMode
	case m.run != nil:
		return runningMode
	case m.tab == serversTab:
		return serversMode
	case m.tab == backupsTab:
		return backupsMode
	}
	return appsMode
}

func (m *model) pressed(pressed string) tea.Cmd {
	if m.help {
		m.help = false
		return nil
	}
	for _, each := range append(m.mode().keys, globalKeys.keys...) {
		if slices.Contains(each.keys, pressed) {
			return each.do(m, pressed)
		}
	}
	return nil
}

func footer(width int, modes ...mode) string {
	var pairs []string
	for _, each := range modes {
		for _, key := range each.keys {
			pairs = append(pairs, key.label, key.does)
		}
	}
	return terminal.Keys(width, pairs...)
}

func (m *model) moveKey(pressed string) tea.Cmd {
	if pressed == "up" {
		m.move(-1)
	} else {
		m.move(1)
	}
	return m.askFacts()
}

func (m *model) scrollKey(pressed string) tea.Cmd {
	step := map[string]int{"up": 1, "down": -1}[pressed]
	m.run.scroll = min(max(m.run.scroll+step, 0), max(len(m.run.lines)-1, 0))
	return nil
}

func (m *model) tabKey(pressed string) tea.Cmd {
	m.closeRun()
	m.tab = tab(pressed[0] - '1')
	return m.askFacts()
}

func (m *model) serverApps(string) tea.Cmd {
	for _, key := range m.apps() {
		if key.server == m.selectedServer {
			m.selected = key
			m.tab = appsTab
			return m.askFacts()
		}
	}
	return nil
}

func (m *model) stopKey(string) tea.Cmd {
	m.message = terminal.Muted.Render("Stopped " + m.run.line)
	m.closeRun()
	return nil
}

func (m *model) quit() tea.Cmd {
	m.closeRun()
	return tea.Quit
}

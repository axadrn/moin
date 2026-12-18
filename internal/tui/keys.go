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

var shortcuts = []string{"app logs --follow", "app restart", "app rollback", "domain", "network", "backup add", "backup restore", "app compose"}

var (
	selectKey = key{[]string{"up", "down", "k", "j"}, "↑↓ j k", "select", (*model).moveKey}
	scrollKey = key{[]string{"up", "down", "k", "j", "pgup", "pgdown"}, "↑↓ j k pgup pgdown", "scroll", (*model).scrollKey}
	backKey   = key{[]string{"esc", "backspace"}, "esc backspace", "back", (*model).backKey}

	appKeys = []key{
		{[]string{"l"}, "l", "logs", shortcut(0)},
		{[]string{"r"}, "r", "restart", shortcut(1)},
		{[]string{"b"}, "b", "rollback", shortcut(2)},
		{[]string{"d"}, "d", "domains", shortcut(3)},
		{[]string{"n"}, "n", "networks", shortcut(4)},
		{[]string{"o"}, "o", "open", (*model).openAddress},
		{[]string{"c"}, "c", "copy now", shortcut(5)},
		{[]string{"R"}, "R", "restore", shortcut(6)},
		{[]string{"C"}, "C", "compose", shortcut(7)},
	}

	globalKeys = mode{"Everywhere", []key{
		{[]string{"1", "2", "3"}, "1 2 3", "tabs", (*model).tabKey},
		{[]string{"tab", "right"}, "tab →", "next tab", (*model).tabKey},
		{[]string{"shift+tab", "left", "h"}, "shift+tab ← h", "previous tab", (*model).tabKey},
		{[]string{"ctrl+k"}, "ctrl+k", "commands", func(m *model, _ string) tea.Cmd { return m.openPalette() }},
		{[]string{"?"}, "?", "help", func(m *model, _ string) tea.Cmd { m.help = true; return nil }},
		{[]string{"q"}, "q", "quit", func(m *model, _ string) tea.Cmd { return m.quit() }},
	}}
	appsMode = mode{"Apps", append([]key{
		selectKey,
		{[]string{"enter"}, "enter", "logs", shortcut(0)},
	}, appKeys...)}
	serversMode = mode{"Servers", []key{
		selectKey,
		{[]string{"enter"}, "enter", "its apps", (*model).serverApps},
	}}
	backupsMode = mode{"Backups", append([]key{
		selectKey,
		{[]string{"enter"}, "enter", "restore", shortcut(6)},
	}, appKeys...)}
	readingMode  = mode{"While it reads", append([]key{scrollKey, backKey}, appKeys...)}
	changingMode = mode{"While it changes something", []key{
		scrollKey,
		{[]string{"esc", "backspace"}, "esc backspace", "stop watching", (*model).stopWatching},
	}}
	endedMode = mode{"After a command", append([]key{scrollKey, backKey}, appKeys...)}
	modes     = []mode{appsMode, serversMode, backupsMode, readingMode, changingMode, endedMode}
)

func Shortcuts() []string {
	return shortcuts
}

func (m *model) mode() mode {
	switch {
	case m.shown() && m.run.ended:
		return endedMode
	case m.shown() && m.changing():
		return changingMode
	case m.shown():
		return readingMode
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

func footer(width int, modes ...mode) []string {
	var pairs []string
	for _, each := range modes {
		for _, key := range each.keys {
			pairs = append(pairs, key.label, key.does)
		}
	}
	return terminal.KeyLines(width, pairs...)
}

func (m *model) moveKey(pressed string) tea.Cmd {
	if pressed == "up" || pressed == "k" {
		m.move(-1)
	} else {
		m.move(1)
	}
	return m.askFacts()
}

func (m *model) scrollKey(pressed string) tea.Cmd {
	step := map[string]int{"up": 1, "k": 1, "down": -1, "j": -1, "pgup": 10, "pgdown": -10}[pressed]
	m.run.scroll = min(max(m.run.scroll+step, 0), max(len(m.run.lines)-1, 0))
	return nil
}

func (m *model) tabKey(pressed string) tea.Cmd {
	if m.changing() {
		m.run.hidden = true
	} else {
		m.closeRun()
	}
	switch pressed {
	case "tab", "right":
		m.tab = (m.tab + 1) % 3
	case "shift+tab", "left", "h":
		m.tab = (m.tab + 2) % 3
	default:
		m.tab = tab(pressed[0] - '1')
	}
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

func (m *model) backKey(string) tea.Cmd {
	return m.leave()
}

func (m *model) stopWatching(string) tea.Cmd {
	m.run.stopped = true
	m.run.stop()
	return nil
}

func (m *model) openAddress(string) tea.Cmd {
	app, ok := m.appStatus(m.selected)
	if !ok {
		return nil
	}
	if len(app.Addresses) == 0 {
		m.message = terminal.Failed(app.Name + " has no address yet. Add one with ctrl+k, domain add")
		return nil
	}
	address := app.Addresses[0]
	if err := openBrowser(address); err != nil {
		m.message = "Open it in your browser: " + address
		return nil
	}
	m.message = terminal.Done("Opened " + address)
	return nil
}

func (m *model) quit() tea.Cmd {
	return tea.Quit
}

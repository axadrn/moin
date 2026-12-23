package tui

import (
	"slices"
	"strings"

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
	backKey   = key{[]string{"esc", "backspace", "left", "h"}, "esc backspace ← h", "back", (*model).backKey}
	findKey   = key{[]string{"/"}, "/", "find", (*model).findKey}

	tabKeys = []key{
		{[]string{"1", "2", "3"}, "1 2 3", "tabs", (*model).tabKey},
		{[]string{"tab", "right", "l"}, "tab → l", "next tab", (*model).tabKey},
		{[]string{"shift+tab", "left", "h"}, "shift+tab ← h", "previous tab", (*model).tabKey},
	}

	appKeys = []key{
		{[]string{"r"}, "r", "restart", shortcut(1)},
		{[]string{"b"}, "b", "rollback", shortcut(2)},
		{[]string{"d"}, "d", "domains", shortcut(3)},
		{[]string{"n"}, "n", "networks", shortcut(4)},
		{[]string{"o"}, "o", "open", (*model).openAddress},
		{[]string{"c"}, "c", "back up now", shortcut(5)},
		{[]string{"R"}, "R", "restore", shortcut(6)},
		{[]string{"C"}, "C", "compose", shortcut(7)},
	}

	globalKeys = mode{"Everywhere", []key{
		{[]string{"ctrl+k"}, "ctrl+k", "commands", func(m *model, _ string) tea.Cmd { return m.openPalette() }},
		{[]string{"?"}, "?", "help", func(m *model, _ string) tea.Cmd { m.help = true; return nil }},
		{[]string{"q"}, "q", "quit", func(m *model, _ string) tea.Cmd { return m.quit() }},
	}}
	backgroundKeys = mode{"While a change runs out of sight", []key{
		{[]string{"w"}, "w", "watch the change", (*model).watchChange},
	}}
	appsMode = mode{"Apps", slices.Concat([]key{
		selectKey,
		{[]string{"enter"}, "enter", "logs", shortcut(0)},
	}, appKeys, tabKeys)}
	serversMode = mode{"Servers", slices.Concat([]key{
		selectKey,
		{[]string{"enter"}, "enter", "its apps", (*model).serverApps},
	}, tabKeys)}
	backupsMode = mode{"Backups", slices.Concat([]key{
		selectKey,
		{[]string{"enter"}, "enter", "restore", shortcut(6)},
	}, appKeys, tabKeys)}
	readingMode  = mode{"While it reads", slices.Concat([]key{scrollKey, findKey, backKey}, appKeys)}
	changingMode = mode{"While it changes something", []key{
		scrollKey,
		findKey,
		{[]string{"esc", "backspace", "left", "h"}, "esc backspace ← h", "back, it keeps running", (*model).backKey},
		{[]string{"ctrl+c"}, "ctrl+c", "stop watching", (*model).stopWatching},
	}}
	endedMode = mode{"After a command", slices.Concat([]key{scrollKey, findKey, backKey}, appKeys)}
	foundMode = mode{"After a find", []key{
		scrollKey,
		findKey,
		{[]string{"n"}, "n", "next match", (*model).nextMatch},
		{[]string{"esc", "backspace"}, "esc backspace", "clear the find", (*model).clearFind},
		{[]string{"left", "h"}, "← h", "back", func(m *model, pressed string) tea.Cmd { m.clearFind(pressed); return m.backKey(pressed) }},
	}}
	modes = []mode{appsMode, serversMode, backupsMode, readingMode, changingMode, endedMode, foundMode}
)

func Shortcuts() []string {
	return shortcuts
}

func (m *model) mode() mode {
	switch {
	case m.shown() && m.run.find != "":
		return foundMode
	case m.shown() && m.run.ended:
		return endedMode
	case m.shown() && m.run.changes():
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

func (m *model) keyTables() []mode {
	if m.background != nil {
		return []mode{m.mode(), backgroundKeys, globalKeys}
	}
	return []mode{m.mode(), globalKeys}
}

func (m *model) pressed(pressed string) tea.Cmd {
	if m.help {
		m.help = false
		return nil
	}
	for _, table := range m.keyTables() {
		for _, each := range table.keys {
			if slices.Contains(each.keys, pressed) {
				return each.do(m, pressed)
			}
		}
	}
	if pressed == "ctrl+c" {
		return m.quit()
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
	switch pressed {
	case "tab", "right", "l":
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
	if back := m.run.back; m.run.changes() {
		m.leaveRun()
		if back != nil {
			return m.launch(back)
		}
		return nil
	}
	return m.leave()
}

func (m *model) stopWatching(string) tea.Cmd {
	m.run.stopped = true
	if m.run.proc != nil {
		m.run.proc.Cancel()
	}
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

func (m *model) findKey(string) tea.Cmd {
	r := m.run
	input := &terminal.Input{Question: "Find which text?", Value: r.find}
	m.ask("Find", input, func() tea.Cmd {
		if input.Stopped() || input.Value == "" || m.run != r {
			return nil
		}
		r.find, r.found = input.Value, -1
		return m.nextMatch("")
	})
	return nil
}

func (m *model) nextMatch(string) tea.Cmd {
	r := m.run
	from := len(r.lines) - 1 - r.scroll
	if r.found >= 0 {
		from = r.found - 1
	}
	find := strings.ToLower(r.find)
	for step := range len(r.lines) {
		index := ((from-step)%len(r.lines) + len(r.lines)) % len(r.lines)
		if strings.Contains(strings.ToLower(r.lines[index]), find) {
			r.found, r.scroll = index, len(r.lines)-1-index
			return nil
		}
	}
	r.found = -1
	return nil
}

func (m *model) clearFind(string) tea.Cmd {
	m.run.find, m.run.found = "", -1
	return nil
}

func (m *model) watchChange(string) tea.Cmd {
	r := m.background
	if m.run != nil && m.run.job.command.Reads {
		r.back = m.run.job
	}
	m.closeRun()
	m.run, m.background = r, nil
	m.askPending()
	return nil
}

func (m *model) quit() tea.Cmd {
	if m.changeRun() == nil {
		return tea.Quit
	}
	sure := &terminal.Confirm{Question: "A change is still running. Quit and stop watching? It goes on on the server."}
	m.ask("Quit", sure, func() tea.Cmd {
		if sure.Yes {
			return tea.Quit
		}
		return nil
	})
	return nil
}

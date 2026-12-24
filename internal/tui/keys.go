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
	selectKey = key{[]string{"up", "down", "k", "j"}, "↑↓ j k", "move", (*model).moveKey}
	scrollKey = key{[]string{"up", "down", "k", "j", "pgup", "pgdown"}, "↑↓ j k pgup pgdown", "scroll", (*model).scrollKey}
	backKey   = key{[]string{"esc", "backspace", "left", "h"}, "esc backspace ← h", "back", (*model).backKey}
	findKey   = key{[]string{"/"}, "/", "find", (*model).findKey}
	filterKey = key{[]string{"/"}, "/", "filter", (*model).startFilter}
	clearKey  = key{[]string{"esc"}, "esc", "clear", (*model).clearFilterKey}
	enterKey  = key{[]string{"enter"}, "enter", "open", (*model).enterDetail}

	tabKeys = []key{
		{[]string{"1", "2", "3", "4", "5"}, "1 2 3 4 5", "tabs", (*model).tabKey},
		{[]string{"tab"}, "tab", "next tab", (*model).tabKey},
		{[]string{"shift+tab"}, "shift+tab", "previous tab", (*model).tabKey},
	}

	subTabKeys = []key{
		{[]string{"left", "h", "["}, "← h [", "prev section", (*model).prevSubTab},
		{[]string{"right", "l", "]"}, "→ l ]", "next section", (*model).nextSubTab},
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
		{[]string{"D"}, "D", "docs", (*model).openDocs},
		{[]string{"?"}, "?", "help", func(m *model, _ string) tea.Cmd { m.help = true; m.clearOverlayHits(); return nil }},
		{[]string{"q"}, "q", "quit", func(m *model, _ string) tea.Cmd { return m.quit() }},
	}}
	backgroundKeys = mode{"While a change runs out of sight", []key{
		{[]string{"w"}, "w", "watch the change", (*model).watchChange},
	}}
	appsMode = mode{"Apps", slices.Concat([]key{
		selectKey,
		enterKey,
		filterKey,
		clearKey,
	}, subTabKeys, appKeys, tabKeys)}
	serversMode = mode{"Servers", slices.Concat([]key{
		selectKey,
		enterKey,
		filterKey,
		clearKey,
	}, subTabKeys, tabKeys)}
	backupsMode = mode{"Backups", slices.Concat([]key{
		selectKey,
		enterKey,
		filterKey,
		clearKey,
	}, appKeys, tabKeys)}
	catalogMode = mode{"Catalog", slices.Concat([]key{
		selectKey,
		enterKey,
		filterKey,
		clearKey,
	}, tabKeys)}
	cloudMode = mode{"Cloud", slices.Concat([]key{
		selectKey,
		enterKey,
		filterKey,
		clearKey,
	}, tabKeys)}
	detailMode = mode{"Detail", slices.Concat([]key{
		{[]string{"up", "down", "k", "j"}, "↑↓ j k", "select", (*model).moveActionKey},
		{[]string{"enter"}, "enter", "run", (*model).runDetailAction},
		{[]string{"esc", "backspace"}, "esc backspace", "back", (*model).backToMaster},
	}, subTabKeys, tabKeys)}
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
	modes = []mode{appsMode, serversMode, backupsMode, catalogMode, cloudMode, detailMode, readingMode, changingMode, endedMode, foundMode}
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
	case m.focusDetail:
		return detailMode
	case m.tab == serversTab:
		return serversMode
	case m.tab == backupsTab:
		return backupsMode
	case m.tab == catalogTab:
		return catalogMode
	case m.tab == cloudTab:
		return cloudMode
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
		m.clearOverlayHits()
		return nil
	}
	if pressed == "q" && m.shown() && m.run.job.command.Reads {
		return m.backKey(pressed)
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

func universalFooter(width int) []string {
	return terminal.KeyLines(width,
		"1-5", "tabs",
		"↑↓", "move",
		"/", "filter",
		"enter", "open",
		"ctrl+k", "commands",
		"D", "docs",
		"?", "help",
	)
}

func detailFooter(width int) []string {
	return terminal.KeyLines(width,
		"↑↓", "select",
		"←→", "tabs",
		"enter", "run",
		"esc", "back",
		"ctrl+k", "commands",
		"D", "docs",
		"?", "help",
	)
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
	return m.askTabData()
}

func (m *model) scrollKey(pressed string) tea.Cmd {
	step := map[string]int{"up": 1, "k": 1, "down": -1, "j": -1, "pgup": 10, "pgdown": -10}[pressed]
	m.run.scroll = min(max(m.run.scroll+step, 0), max(len(m.run.lines)-1, 0))
	return nil
}

func (m *model) selectTab(target tab) tea.Cmd {
	m.tab = target
	m.focusDetail = false
	m.actionIdx = 0
	m.filter = ""
	m.filtering = false
	m.clearPaneHits()
	return m.askTabData()
}

func (m *model) tabKey(pressed string) tea.Cmd {
	count := len(tabNames)
	var next tab
	switch pressed {
	case "tab":
		next = tab((int(m.tab) + 1) % count)
	case "shift+tab":
		next = tab((int(m.tab) + count - 1) % count)
	default:
		next = tab(pressed[0] - '1')
	}
	return m.selectTab(next)
}

func (m *model) startFilter(string) tea.Cmd {
	m.filtering = true
	return nil
}

func (m *model) clearFilterKey(string) tea.Cmd {
	if m.filter == "" {
		return nil
	}
	m.filter = ""
	m.keepFilteredSelection()
	return m.askTabData()
}

func (m *model) filterPressed(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.filtering = false
		m.filter = ""
		m.keepFilteredSelection()
		return m.askTabData()
	case "enter":
		m.filtering = false
		m.keepFilteredSelection()
		return m.askTabData()
	case "ctrl+k":
		m.filtering = false
		return m.openPalette()
	case "ctrl+c":
		m.filtering = false
		return m.quit()
	case "up":
		m.move(-1)
		return m.askTabData()
	case "down":
		m.move(1)
		return m.askTabData()
	case "backspace":
		runes := []rune(m.filter)
		if len(runes) > 0 {
			m.filter = string(runes[:len(runes)-1])
		}
		m.keepFilteredSelection()
		return m.askTabData()
	default:
		if msg.Text != "" {
			m.filter += msg.Text
			m.keepFilteredSelection()
			return m.askTabData()
		}
	}
	return nil
}

func (m *model) openDocs(string) tea.Cmd {
	url := m.contextDocsURL()
	if err := launchBrowser(url); err != nil {
		m.message = "Docs: " + url
		return nil
	}
	m.message = terminal.Done("Opened " + url)
	return nil
}

func (m *model) enterDetail(string) tea.Cmd {
	m.focusDetail = true
	m.clampAction()
	return m.askTabData()
}

func (m *model) backToMaster(string) tea.Cmd {
	m.focusDetail = false
	return nil
}

func (m *model) shiftSubTab(delta int) tea.Cmd {
	switch m.tab {
	case appsTab:
		n := len(appSubTabNames)
		m.appTab = appSubTab((int(m.appTab) + delta + n) % n)
		m.actionIdx = 0
		return m.askTabData()
	case serversTab:
		n := len(serverSubTabNames)
		m.serverTab = serverSubTab((int(m.serverTab) + delta + n) % n)
		m.actionIdx = 0
		return m.askTabData()
	default:
		return nil
	}
}

func (m *model) prevSubTab(string) tea.Cmd {
	return m.shiftSubTab(-1)
}

func (m *model) nextSubTab(string) tea.Cmd {
	return m.shiftSubTab(1)
}

func (m *model) moveActionKey(pressed string) tea.Cmd {
	actions := m.detailActions()
	if len(actions) == 0 {
		m.actionIdx = 0
		return nil
	}
	step := 1
	if pressed == "up" || pressed == "k" {
		step = -1
	}
	m.actionIdx = min(max(m.actionIdx+step, 0), len(actions)-1)
	return nil
}

func (m *model) runDetailAction(string) tea.Cmd {
	actions := m.detailActions()
	if len(actions) == 0 {
		return nil
	}
	m.clampAction()
	return actions[m.actionIdx].run(m)
}

func (m *model) backKey(string) tea.Cmd {
	if m.run == nil {
		return nil
	}
	if back := m.run.back; m.run.changes() {
		m.leaveRun()
		if back != nil {
			return m.launch(back)
		}
		return nil
	}
	if !m.run.ended {
		m.run.stopped = true
		if m.run.proc != nil {
			m.run.proc.Cancel()
		}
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
	if err := launchBrowser(address); err != nil {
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

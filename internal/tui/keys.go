package tui

import (
	tea "charm.land/bubbletea/v2"
)

func (m *model) pressed(key string) tea.Cmd {
	if key == "ctrl+c" {
		return m.quit()
	}
	switch {
	case m.help:
		m.help = false
		return nil
	}
	switch key {
	case "q":
		return m.quit()
	case "?":
		m.help = true
		return nil
	case "esc", "backspace":
		m.closeApp()
		return nil
	case "left", "h":
		if m.app != nil {
			m.closeApp()
			return nil
		}
		return m.switchTab((m.tab + 2) % 3)
	}
	if m.app != nil {
		return m.actionKey(key)
	}
	switch key {
	case "tab", "right", "l":
		return m.switchTab((m.tab + 1) % 3)
	case "shift+tab":
		return m.switchTab((m.tab + 2) % 3)
	case "1", "2", "3":
		return m.switchTab(tab(key[0] - '1'))
	case "up", "k":
		m.move(-1)
		return m.askFacts()
	case "down", "j":
		m.move(1)
		return m.askFacts()
	case "enter":
		return m.enter()
	}
	return m.actionKey(key)
}

func (m *model) actionKey(key string) tea.Cmd {
	switch key {
	case "r":
		return m.askRestart()
	case "b":
		return m.askRollback()
	case "o":
		return m.openAddress()
	case "c":
		return m.askBackup()
	case "R":
		return m.askRestore()
	case "C":
		return m.askCompose()
	}
	return nil
}

func (m *model) enter() tea.Cmd {
	switch m.tab {
	case serversTab:
		for _, key := range m.apps() {
			if key.server == m.selectedServer {
				m.selected = key
				return m.switchTab(appsTab)
			}
		}
		return nil
	case backupsTab:
		return m.askRestore()
	}
	if key, ok := m.current(); ok {
		return m.openApp(key)
	}
	return nil
}

func (m *model) switchTab(to tab) tea.Cmd {
	m.tab = to
	return m.askFacts()
}

func (m *model) quit() tea.Cmd {
	m.closeApp()
	return tea.Quit
}

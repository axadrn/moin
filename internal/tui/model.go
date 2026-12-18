package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

type tab int

const (
	appsTab tab = iota
	serversTab
	backupsTab
)

var tabNames = []string{"Apps", "Servers", "Backups"}

type model struct {
	ctx context.Context
	cli CLI

	width, height int
	tab           tab

	servers        []server
	selected       appKey
	selectedServer string
	facts          map[appKey]*facts

	asking *asking
	help   bool

	run        *run
	background *run
	runs       int
	message    string
	frame      int
}

type asking struct {
	title string
	part  terminal.Part
	then  func() tea.Cmd
	run   *run
}

type server struct {
	name     string
	status   daemon.Status
	err      error
	answered bool
	asking   bool
}

type appKey struct {
	server, app string
}

type facts struct {
	releases []daemon.Release
	backups  []protocol.DatabaseBackup
	err      string
	loaded   bool
	asked    time.Time
}

func newModel(ctx context.Context, cli CLI) *model {
	m := &model{ctx: ctx, cli: cli, width: 80, height: 24, facts: map[appKey]*facts{}}
	for _, name := range cli.Servers {
		m.servers = append(m.servers, server{name: name})
	}
	if len(m.servers) > 0 {
		m.selectedServer = m.servers[0].name
	}
	return m
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.askAll(), tick(), spin())
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.BackgroundColorMsg:
		terminal.SetDark(msg.IsDark())
	case tea.PasteMsg:
		if m.asking != nil {
			return m, m.answer(msg)
		}
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			return m, m.quit()
		}
		if m.asking != nil {
			return m, m.answer(msg)
		}
		return m, m.pressed(msg.String())
	case tickMsg:
		return m, tea.Batch(m.askAll(), m.askFacts(), tick())
	case spinMsg:
		m.frame++
		return m, spin()
	case statusMsg:
		m.gotStatus(msg)
		return m, m.askFacts()
	case factsMsg:
		m.gotFacts(msg)
	case outputMsg:
		return m, m.gotOutput(msg)
	case questionMsg:
		return m, m.gotQuestion(msg)
	case endedMsg:
		return m, m.gotEnded(msg)
	}
	return m, nil
}

func (m *model) ask(title string, part terminal.Part, then func() tea.Cmd) {
	m.asking = &asking{title: title, part: part, then: then}
}

func (m *model) answer(msg tea.Msg) tea.Cmd {
	asked := m.asking
	asked.part.Update(msg)
	if !asked.part.Done() {
		return nil
	}
	m.asking = nil
	cmd := asked.then()
	m.askPending()
	return cmd
}

func (m *model) apps() []appKey {
	var keys []appKey
	for _, server := range m.servers {
		if server.err != nil {
			continue
		}
		for _, app := range server.status.Apps {
			keys = append(keys, appKey{server.name, app.Name})
		}
	}
	return keys
}

func (m *model) appStatus(key appKey) (daemon.AppStatus, bool) {
	for _, server := range m.servers {
		if server.name != key.server || server.err != nil {
			continue
		}
		for _, app := range server.status.Apps {
			if app.Name == key.app {
				return app, true
			}
		}
	}
	return daemon.AppStatus{}, false
}

func (m *model) serverNamed(name string) (server, bool) {
	for _, server := range m.servers {
		if server.name == name {
			return server, true
		}
	}
	return server{}, false
}

func (m *model) selection() (appKey, bool) {
	if m.tab == serversTab {
		return appKey{server: m.selectedServer}, m.selectedServer != ""
	}
	_, ok := m.appStatus(m.selected)
	return m.selected, ok
}

func (m *model) move(step int) {
	if m.tab == serversTab {
		names := make([]string, len(m.servers))
		for i, server := range m.servers {
			names[i] = server.name
		}
		m.selectedServer = moved(names, m.selectedServer, step)
		return
	}
	m.selected = moved(m.apps(), m.selected, step)
}

func moved[T comparable](items []T, now T, step int) T {
	if len(items) == 0 {
		return now
	}
	index := 0
	for i, item := range items {
		if item == now {
			index = i
		}
	}
	return items[min(max(index+step, 0), len(items)-1)]
}

func (m *model) keepSelection() {
	if _, ok := m.appStatus(m.selected); ok {
		return
	}
	m.selected = appKey{}
	if keys := m.apps(); len(keys) > 0 {
		m.selected = keys[0]
	}
}

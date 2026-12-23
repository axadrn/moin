package tui

import (
	"bytes"
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/state"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

const (
	refreshEvery = 5 * time.Second
	factsEvery   = 30 * time.Second
)

const askTimeout = 15 * time.Second

const spinEvery = 120 * time.Millisecond

type tickMsg struct{}

type spinMsg struct{}

type statusMsg struct {
	server string
	status daemon.Status
	err    error
}

type factsMsg struct {
	key     appKey
	deploys []daemon.RollbackDeploy
	backups []protocol.DatabaseBackup
	err     error
	said    string
}

type catalogMsg struct {
	entries []state.CatalogEntry
	err     error
}

type cloudMsg struct {
	view state.CloudView
}

func tick() tea.Cmd {
	return tea.Tick(refreshEvery, func(time.Time) tea.Msg { return tickMsg{} })
}

func spin() tea.Cmd {
	return tea.Tick(spinEvery, func(time.Time) tea.Msg { return spinMsg{} })
}

func (m *model) askAll() tea.Cmd {
	var asks []tea.Cmd
	for i := range m.servers {
		if !m.servers[i].asking {
			asks = append(asks, m.askServer(m.servers[i].name))
		}
	}
	return tea.Batch(asks...)
}

func (m *model) askServer(name string) tea.Cmd {
	for i := range m.servers {
		if m.servers[i].name == name {
			m.servers[i].asking = true
		}
	}
	ctx, status := m.ctx, m.cli.Status
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, askTimeout)
		defer cancel()
		answer, err := status(ctx, name)
		return statusMsg{server: name, status: answer, err: err}
	}
}

func (m *model) gotStatus(msg statusMsg) {
	for i := range m.servers {
		if m.servers[i].name == msg.server {
			m.servers[i] = server{name: msg.server, status: msg.status, err: msg.err, answered: true}
		}
	}
	m.keepSelection()
}

func (m *model) askTabData() tea.Cmd {
	switch m.tab {
	case catalogTab:
		return m.askCatalog()
	case cloudTab:
		return m.askCloud()
	default:
		return m.askFacts()
	}
}

func (m *model) askCatalog() tea.Cmd {
	if m.catalogLoaded || m.cli.Binary == "" {
		return nil
	}
	ctx, binary := m.ctx, m.cli.Binary
	return func() tea.Msg {
		var list []state.CatalogEntry
		err := state.ReadJSON(ctx, binary, &list, "catalog")
		return catalogMsg{entries: list, err: err}
	}
}

func (m *model) gotCatalog(msg catalogMsg) {
	m.catalogLoaded = true
	if msg.err != nil {
		m.catalogErr = msg.err.Error()
		return
	}
	m.catalogErr = ""
	m.catalog = msg.entries
}

func (m *model) askCloud() tea.Cmd {
	if m.cloudAsking || m.cli.Binary == "" {
		return nil
	}
	m.cloudAsking = true
	ctx, binary := m.ctx, m.cli.Binary
	return func() tea.Msg {
		return cloudMsg{view: state.ParseCloud(ctx, binary)}
	}
}

func (m *model) gotCloud(msg cloudMsg) {
	m.cloudAsking = false
	m.cloudLoaded = true
	m.cloud = msg.view
}

func (m *model) askFacts() tea.Cmd {
	keys := []appKey{m.selected}
	if m.tab == backupsTab {
		keys = m.apps()
	}
	var asks []tea.Cmd
	for _, key := range keys {
		if _, ok := m.appStatus(key); !ok {
			continue
		}
		known := m.facts[key]
		if known != nil && time.Since(known.asked) < factsEvery {
			continue
		}
		if known == nil {
			known = &facts{}
			m.facts[key] = known
		}
		known.asked = time.Now()
		asks = append(asks, m.askFactsOf(key))
	}
	return tea.Batch(asks...)
}

func (m *model) askFactsOf(key appKey) tea.Cmd {
	ctx, deploys, backups := m.ctx, m.cli.RollbackDeploys, m.cli.Backups
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, askTimeout)
		defer cancel()
		var said bytes.Buffer
		list, err := deploys(ctx, key.server, key.app, &said)
		if err != nil {
			return factsMsg{key: key, err: err, said: said.String()}
		}
		databases, err := backups(ctx, key.server, key.app, &said)
		return factsMsg{key: key, deploys: list, backups: databases, err: err, said: said.String()}
	}
}

func (m *model) gotFacts(msg factsMsg) {
	known := m.facts[msg.key]
	if known == nil {
		known = &facts{asked: time.Now()}
		m.facts[msg.key] = known
	}
	known.loaded, known.err = true, ""
	if msg.err != nil {
		known.err = m.why(msg.err, msg.said)
		return
	}
	known.deploys, known.backups = msg.deploys, msg.backups
}

func (m *model) why(err error, said string) string {
	for line := range strings.Lines(said) {
		if reason, ok := strings.CutPrefix(strings.TrimSpace(line), terminal.SymbolFailed+" "); ok {
			return reason
		}
	}
	return err.Error()
}

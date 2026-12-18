package tui

import (
	"bytes"
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/daemon"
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

func (m *model) forget(key appKey) {
	delete(m.facts, key)
}

func (m *model) why(err error, said string) string {
	for line := range strings.Lines(said) {
		if reason, ok := strings.CutPrefix(strings.TrimSpace(line), terminal.SymbolFailed+" "); ok {
			return reason
		}
	}
	return m.cli.Explain(err)
}

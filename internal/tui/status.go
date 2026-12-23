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
	gen     int
	key     appKey
	deploys []daemon.RollbackDeploy
	backups []protocol.DatabaseBackup
	err     error
	said    string
}

type appDetailMsg struct {
	gen    int
	key    appKey
	detail state.AppDetail
	err    error
}

type appBackupsMsg struct {
	gen     int
	key     appKey
	backups state.AppBackups
}

type serverDetailMsg struct {
	gen    int
	server string
	detail state.ServerDetail
	err    error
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

func (m *model) askSelectedDetail() tea.Cmd {
	switch m.tab {
	case serversTab:
		return m.askServerDetail()
	case catalogTab, cloudTab:
		return nil
	default:
		return tea.Batch(m.askFacts(), m.askAppDetail())
	}
}

func (m *model) askTabData() tea.Cmd {
	switch m.tab {
	case catalogTab:
		return m.askCatalog()
	case cloudTab:
		return m.askCloud()
	case serversTab:
		return m.askServerDetail()
	default:
		return tea.Batch(m.askFacts(), m.askAppDetail())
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
	if m.cli.RollbackDeploys == nil || m.cli.Backups == nil {
		return nil
	}
	key := m.selected
	if _, ok := m.appStatus(key); !ok {
		return nil
	}
	known := m.facts[key]
	if known != nil && time.Since(known.asked) < factsEvery {
		return nil
	}
	if known == nil {
		known = &facts{}
		m.facts[key] = known
	}
	known.asked = time.Now()
	return m.askFactsOf(key, m.detailGen)
}

func (m *model) askFactsOf(key appKey, gen int) tea.Cmd {
	ctx, deploys, backups := m.ctx, m.cli.RollbackDeploys, m.cli.Backups
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, askTimeout)
		defer cancel()
		var said bytes.Buffer
		list, err := deploys(ctx, key.server, key.app, &said)
		if err != nil {
			return factsMsg{gen: gen, key: key, err: err, said: said.String()}
		}
		databases, err := backups(ctx, key.server, key.app, &said)
		return factsMsg{gen: gen, key: key, deploys: list, backups: databases, err: err, said: said.String()}
	}
}

func (m *model) gotFacts(msg factsMsg) {
	if msg.gen != m.detailGen {
		return
	}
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

func (m *model) scopedStore(srv server) *state.Store {
	return state.NewStore(state.Options{
		Binary:      m.cli.Binary,
		Servers:     func() ([]string, error) { return []string{srv.name}, nil },
		Latest:      m.cli.Latest,
		Unreachable: m.cli.Unreachable,
		Check:       m.cli.Check,
		Status: func(context.Context, string) (daemon.Status, error) {
			return srv.status, srv.err
		},
	})
}

func (m *model) askAppDetail() tea.Cmd {
	if m.cli.Binary == "" {
		return nil
	}
	key := m.selected
	srv, ok := m.serverNamed(key.server)
	if !ok || !srv.answered || srv.err != nil {
		return nil
	}
	if _, ok := m.appStatus(key); !ok {
		return nil
	}
	known := m.appDetails[key]
	if known != nil && (known.asking || time.Since(known.asked) < factsEvery) {
		return nil
	}
	if known == nil {
		known = &appDetailState{}
		m.appDetails[key] = known
	}
	known.asking = true
	known.asked = time.Now()
	store := m.scopedStore(srv)
	ctx, gen := m.ctx, m.detailGen
	return tea.Batch(
		func() tea.Msg {
			ctx, cancel := context.WithTimeout(ctx, askTimeout)
			defer cancel()
			detail, err := store.AppDetail(ctx, key.server, key.app, true)
			return appDetailMsg{gen: gen, key: key, detail: detail, err: err}
		},
		func() tea.Msg {
			ctx, cancel := context.WithTimeout(ctx, askTimeout)
			defer cancel()
			return appBackupsMsg{gen: gen, key: key, backups: store.AppBackups(ctx, key.server, key.app, true)}
		},
	)
}

func (m *model) gotAppBackups(msg appBackupsMsg) {
	if msg.gen != m.detailGen || msg.backups.Error != "" {
		return
	}
	known := m.appDetails[msg.key]
	if known == nil {
		known = &appDetailState{asked: time.Now()}
		m.appDetails[msg.key] = known
	}
	known.detail.Every = msg.backups.Every
	known.detail.Keep = msg.backups.Keep
	known.detail.Backups = msg.backups.Backups
	known.detail.BackupsLoaded = true
}

func (m *model) gotAppDetail(msg appDetailMsg) {
	if msg.gen != m.detailGen {
		return
	}
	known := m.appDetails[msg.key]
	if known == nil {
		known = &appDetailState{asked: time.Now()}
		m.appDetails[msg.key] = known
	}
	known.asking = false
	known.loaded = true
	if msg.err != nil {
		known.err = msg.err.Error()
		return
	}
	known.err = ""
	if known.detail.BackupsLoaded && !msg.detail.BackupsLoaded {
		msg.detail.Every = known.detail.Every
		msg.detail.Keep = known.detail.Keep
		msg.detail.Backups = known.detail.Backups
		msg.detail.BackupsLoaded = true
	}
	known.detail = msg.detail
}

func (m *model) askServerDetail() tea.Cmd {
	if m.cli.Binary == "" {
		return nil
	}
	srv, ok := m.serverNamed(m.selectedServer)
	if !ok || !srv.answered || srv.err != nil {
		return nil
	}
	known := m.serverDetails[srv.name]
	if known != nil && (known.asking || time.Since(known.asked) < factsEvery) {
		return nil
	}
	if known == nil {
		known = &serverDetailState{}
		m.serverDetails[srv.name] = known
	}
	known.asking = true
	known.asked = time.Now()
	store := m.scopedStore(srv)
	ctx, gen := m.ctx, m.detailGen
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, askTimeout)
		defer cancel()
		detail, err := store.ServerDetail(ctx, srv.name, true)
		return serverDetailMsg{gen: gen, server: srv.name, detail: detail, err: err}
	}
}

func (m *model) gotServerDetail(msg serverDetailMsg) {
	if msg.gen != m.detailGen {
		return
	}
	known := m.serverDetails[msg.server]
	if known == nil {
		known = &serverDetailState{asked: time.Now()}
		m.serverDetails[msg.server] = known
	}
	known.asking = false
	known.loaded = true
	if msg.err != nil {
		known.err = msg.err.Error()
		return
	}
	known.err = ""
	known.detail = msg.detail
}

func (m *model) why(err error, said string) string {
	for line := range strings.Lines(said) {
		if reason, ok := strings.CutPrefix(strings.TrimSpace(line), terminal.SymbolFailed+" "); ok {
			return reason
		}
	}
	return err.Error()
}

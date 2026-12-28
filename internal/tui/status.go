package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/state"
)

const (
	refreshEvery = 5 * time.Second
	factsEvery   = 30 * time.Second
	topEvery     = 4 * time.Second
	askTimeout   = 15 * time.Second
	spinEvery    = 120 * time.Millisecond
)

type tickMsg struct{}

type spinMsg struct{}

type statusMsg struct {
	server string
	status daemon.Status
	err    error
}

type cacheMsg[K comparable, T any] struct {
	gen   int
	key   K
	value T
	err   error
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
	var prevApps []daemon.AppStatus
	for i := range m.servers {
		if m.servers[i].name == msg.server {
			prevApps = m.servers[i].status.Apps
			m.servers[i] = server{name: msg.server, status: msg.status, err: msg.err, answered: true}
		}
	}
	if msg.err == nil {
		m.syncPendingDeploys(msg.server, prevApps, msg.status.Apps)
	}
	m.keepSelection()
	m.syncAction()
}

func (m *model) askSelectedDetail() tea.Cmd {
	switch m.tab {
	case serversTab:
		return m.askServerSubTab()
	case backupsTab:
		return m.askAppBackups()
	case cloudTab:
		return m.askCloud()
	case catalogTab:
		return nil
	default:
		return m.askAppSubTab()
	}
}

func (m *model) askTabData() tea.Cmd {
	if m.tab == catalogTab {
		return m.askCatalog()
	}
	return m.askSelectedDetail()
}

func (m *model) askAppBackups() tea.Cmd {
	key := m.selected
	store, ok := m.readyAppStore(key)
	if !ok {
		return nil
	}
	return askCache(m, m.appBackups, key, factsEvery, func(ctx context.Context) (state.AppBackups, error) {
		return store.AppBackups(ctx, key.server, key.app, true), nil
	})
}

func (m *model) askAppSubTab() tea.Cmd {
	if m.appTab == appOverviewSubTab {
		return nil
	}
	key := m.selected
	store, ok := m.readyAppStore(key)
	if !ok {
		return nil
	}
	switch m.appTab {
	case appEnvSubTab:
		return askCache(m, m.appEnv, key, factsEvery, func(ctx context.Context) ([]string, error) {
			return store.AppEnv(ctx, key.server, key.app, true)
		})
	case appDomainsSubTab:
		return askCache(m, m.appDomains, key, factsEvery, func(ctx context.Context) ([]state.DomainView, error) {
			return store.AppDomains(ctx, key.server, key.app, true)
		})
	case appBackupsSubTab:
		return m.askAppBackups()
	case appDeploysSubTab:
		return askCache(m, m.appDeploys, key, factsEvery, func(ctx context.Context) ([]state.DeployView, error) {
			return store.AppHistory(ctx, key.server, key.app, true)
		})
	case appSettingsSubTab:
		return askCache(m, m.appSettings, key, factsEvery, func(ctx context.Context) (state.AppSettings, error) {
			return store.AppSettings(ctx, key.server, key.app, true)
		})
	}
	return nil
}

func (m *model) askServerSubTab() tea.Cmd {
	if m.serverTab == serverOverviewSubTab {
		return nil
	}
	name := m.selectedServer
	store, ok := m.readyServerStore(name)
	if !ok {
		return nil
	}
	switch m.serverTab {
	case serverTopSubTab:
		return askCache(m, m.serverTop, name, topEvery, func(ctx context.Context) (state.ServerTopView, error) {
			return store.ServerTop(ctx, name, true)
		})
	case serverHistorySubTab:
		return askCache(m, m.serverHistory, name, factsEvery, func(ctx context.Context) ([]state.HistoryEntryView, error) {
			return store.ServerHistory(ctx, name, true)
		})
	case serverAccessSubTab:
		return askCache(m, m.serverAccess, name, factsEvery, func(ctx context.Context) (state.ServerAccess, error) {
			return store.ServerAccess(ctx, name, true)
		})
	case serverSettingsSubTab:
		return askCache(m, m.serverBucket, name, factsEvery, func(ctx context.Context) (state.BucketView, error) {
			return store.ServerBucket(ctx, name, true)
		})
	}
	return nil
}

func askCache[K comparable, T any](
	m *model,
	cache map[K]*subCache[T],
	key K,
	every time.Duration,
	load func(context.Context) (T, error),
) tea.Cmd {
	entry := cache[key]
	if entry != nil && (entry.asking || time.Since(entry.asked) < every) {
		return nil
	}
	if entry == nil {
		entry = &subCache[T]{}
		cache[key] = entry
	}
	entry.asking, entry.asked = true, time.Now()
	ctx, gen := m.ctx, m.detailGen
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, askTimeout)
		defer cancel()
		val, err := load(ctx)
		return cacheMsg[K, T]{gen: gen, key: key, value: val, err: err}
	}
}

func gotCache[K comparable, T any](m *model, cache map[K]*subCache[T], msg cacheMsg[K, T]) {
	if msg.gen != m.detailGen {
		return
	}
	entry := cache[msg.key]
	if entry == nil {
		entry = &subCache[T]{asked: time.Now()}
		cache[msg.key] = entry
	}
	entry.asking, entry.loaded = false, true
	if msg.err != nil {
		entry.err = msg.err.Error()
		m.syncAction()
		return
	}
	entry.err, entry.value = "", msg.value
	m.syncAction()
}

func (m *model) askCatalog() tea.Cmd {
	if m.catalogLoaded || m.catalogAsking || m.cli.Binary == "" {
		return nil
	}
	m.catalogAsking = true
	m.catalogErr = ""
	ctx, binary := m.ctx, m.cli.Binary
	return func() tea.Msg {
		var list []state.CatalogEntry
		err := state.ReadJSON(ctx, binary, &list, "catalog")
		return catalogMsg{entries: list, err: err}
	}
}

func (m *model) gotCatalog(msg catalogMsg) {
	m.catalogAsking = false
	if msg.err != nil {
		m.catalogErr = msg.err.Error()
		m.syncAction()
		return
	}
	m.catalogLoaded = true
	m.catalogErr = ""
	m.catalog = msg.entries
	if entry, ok := m.selectedCatalogEntry(); ok {
		m.selectedCatalog = entry.Name
	}
	m.syncAction()
}

func (m *model) askCloud() tea.Cmd {
	if m.cloudAsking || m.cli.Binary == "" || (m.cloudLoaded && time.Since(m.cloudAsked) < factsEvery) {
		return nil
	}
	m.cloudAsking = true
	m.cloudAsked = time.Now()
	ctx, binary := m.ctx, m.cli.Binary
	return func() tea.Msg {
		return cloudMsg{view: state.ParseCloud(ctx, binary)}
	}
}

func (m *model) gotCloud(msg cloudMsg) {
	m.cloudAsking = false
	m.cloudLoaded = true
	m.cloud = msg.view
	m.syncAction()
}

func (m *model) readyAppStore(key appKey) (*state.Store, bool) {
	if _, ok := m.appStatus(key); !ok {
		return nil, false
	}
	return m.readyServerStore(key.server)
}

func (m *model) readyServerStore(name string) (*state.Store, bool) {
	if m.cli.Binary == "" {
		return nil, false
	}
	srv, ok := m.serverNamed(name)
	if !ok || !srv.answered || srv.err != nil {
		return nil, false
	}
	return state.NewStore(state.Options{
		Binary:      m.cli.Binary,
		Servers:     func() ([]string, error) { return []string{srv.name}, nil },
		Latest:      m.cli.Latest,
		Unreachable: m.cli.Unreachable,
		Check:       m.cli.Check,
		Status: func(context.Context, string) (daemon.Status, error) {
			return srv.status, srv.err
		},
	}), true
}

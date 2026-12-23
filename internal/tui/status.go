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
	err     error
	said    string
}

type appEnvMsg struct {
	gen   int
	key   appKey
	names []string
	err   error
}

type appDomainsMsg struct {
	gen     int
	key     appKey
	domains []state.DomainView
	err     error
}

type appBackupsMsg struct {
	gen     int
	key     appKey
	backups state.AppBackups
}

type appHistoryMsg struct {
	gen     int
	key     appKey
	history []state.DeployView
	err     error
}

type appSettingsMsg struct {
	gen      int
	key      appKey
	settings state.AppSettings
	err      error
}

type serverAccessMsg struct {
	gen    int
	server string
	access state.ServerAccess
	err    error
}

type serverBucketMsg struct {
	gen    int
	server string
	bucket state.BucketView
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
		return m.askServerSubTab()
	case backupsTab:
		return m.askAppBackups()
	case catalogTab, cloudTab:
		return nil
	default:
		return m.askAppSubTab()
	}
}

func (m *model) askTabData() tea.Cmd {
	switch m.tab {
	case catalogTab:
		return m.askCatalog()
	case cloudTab:
		return m.askCloud()
	case serversTab:
		return m.askServerSubTab()
	case backupsTab:
		return m.askAppBackups()
	default:
		return m.askAppSubTab()
	}
}

func (m *model) askAppSubTab() tea.Cmd {
	switch m.appTab {
	case appEnvSubTab:
		return m.askAppEnv()
	case appDomainsSubTab:
		return m.askAppDomains()
	case appBackupsSubTab:
		return m.askAppBackups()
	case appDeploysSubTab:
		if m.cli.Binary == "" {
			return m.askFacts()
		}
		return m.askAppHistory()
	case appSettingsSubTab:
		return m.askAppSettings()
	default:
		return nil
	}
}

func (m *model) askServerSubTab() tea.Cmd {
	switch m.serverTab {
	case serverAccessSubTab:
		return m.askServerAccess()
	case serverSettingsSubTab:
		return m.askServerBucket()
	default:
		return nil
	}
}

func (m *model) askCatalog() tea.Cmd {
	if m.catalogLoaded || m.catalogAsking || m.cli.Binary == "" {
		return nil
	}
	m.catalogAsking = true
	ctx, binary := m.ctx, m.cli.Binary
	return func() tea.Msg {
		var list []state.CatalogEntry
		err := state.ReadJSON(ctx, binary, &list, "catalog")
		return catalogMsg{entries: list, err: err}
	}
}

func (m *model) gotCatalog(msg catalogMsg) {
	m.catalogAsking = false
	m.catalogLoaded = true
	if msg.err != nil {
		m.catalogErr = msg.err.Error()
		return
	}
	m.catalogErr = ""
	m.catalog = msg.entries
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
}

func (m *model) askFacts() tea.Cmd {
	if m.cli.RollbackDeploys == nil {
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
	ctx, deploys := m.ctx, m.cli.RollbackDeploys
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, askTimeout)
		defer cancel()
		var said bytes.Buffer
		list, err := deploys(ctx, key.server, key.app, &said)
		return factsMsg{gen: gen, key: key, deploys: list, err: err, said: said.String()}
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
	known.deploys = msg.deploys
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

func (m *model) readyAppStore(key appKey) (*state.Store, bool) {
	if m.cli.Binary == "" {
		return nil, false
	}
	srv, ok := m.serverNamed(key.server)
	if !ok || !srv.answered || srv.err != nil {
		return nil, false
	}
	if _, ok := m.appStatus(key); !ok {
		return nil, false
	}
	return m.scopedStore(srv), true
}

func (m *model) readyServerStore(name string) (*state.Store, bool) {
	if m.cli.Binary == "" {
		return nil, false
	}
	srv, ok := m.serverNamed(name)
	if !ok || !srv.answered || srv.err != nil {
		return nil, false
	}
	return m.scopedStore(srv), true
}

func (m *model) askAppEnv() tea.Cmd {
	key := m.selected
	store, ok := m.readyAppStore(key)
	if !ok {
		return nil
	}
	entry := m.appEnv[key]
	if entry != nil && (entry.asking || time.Since(entry.asked) < factsEvery) {
		return nil
	}
	if entry == nil {
		entry = &subCache[[]string]{}
		m.appEnv[key] = entry
	}
	entry.asking, entry.asked = true, time.Now()
	ctx, gen := m.ctx, m.detailGen
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, askTimeout)
		defer cancel()
		names, err := store.AppEnv(ctx, key.server, key.app, true)
		return appEnvMsg{gen: gen, key: key, names: names, err: err}
	}
}

func (m *model) gotAppEnv(msg appEnvMsg) {
	if msg.gen != m.detailGen {
		return
	}
	entry := m.appEnv[msg.key]
	if entry == nil {
		entry = &subCache[[]string]{asked: time.Now()}
		m.appEnv[msg.key] = entry
	}
	entry.asking, entry.loaded = false, true
	if msg.err != nil {
		entry.err = msg.err.Error()
		return
	}
	entry.err, entry.value = "", msg.names
}

func (m *model) askAppDomains() tea.Cmd {
	key := m.selected
	store, ok := m.readyAppStore(key)
	if !ok {
		return nil
	}
	entry := m.appDomains[key]
	if entry != nil && (entry.asking || time.Since(entry.asked) < factsEvery) {
		return nil
	}
	if entry == nil {
		entry = &subCache[[]state.DomainView]{}
		m.appDomains[key] = entry
	}
	entry.asking, entry.asked = true, time.Now()
	ctx, gen := m.ctx, m.detailGen
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, askTimeout)
		defer cancel()
		domains, err := store.AppDomains(ctx, key.server, key.app, true)
		return appDomainsMsg{gen: gen, key: key, domains: domains, err: err}
	}
}

func (m *model) gotAppDomains(msg appDomainsMsg) {
	if msg.gen != m.detailGen {
		return
	}
	entry := m.appDomains[msg.key]
	if entry == nil {
		entry = &subCache[[]state.DomainView]{asked: time.Now()}
		m.appDomains[msg.key] = entry
	}
	entry.asking, entry.loaded = false, true
	if msg.err != nil {
		entry.err = msg.err.Error()
		return
	}
	entry.err, entry.value = "", msg.domains
}

func (m *model) askAppBackups() tea.Cmd {
	key := m.selected
	store, ok := m.readyAppStore(key)
	if !ok {
		return nil
	}
	entry := m.appBackups[key]
	if entry != nil && (entry.asking || time.Since(entry.asked) < factsEvery) {
		return nil
	}
	if entry == nil {
		entry = &subCache[state.AppBackups]{}
		m.appBackups[key] = entry
	}
	entry.asking, entry.asked = true, time.Now()
	ctx, gen := m.ctx, m.detailGen
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, askTimeout)
		defer cancel()
		return appBackupsMsg{gen: gen, key: key, backups: store.AppBackups(ctx, key.server, key.app, true)}
	}
}

func (m *model) gotAppBackups(msg appBackupsMsg) {
	if msg.gen != m.detailGen {
		return
	}
	entry := m.appBackups[msg.key]
	if entry == nil {
		entry = &subCache[state.AppBackups]{asked: time.Now()}
		m.appBackups[msg.key] = entry
	}
	entry.asking, entry.loaded = false, true
	entry.err = msg.backups.Error
	entry.value = msg.backups
}

func (m *model) askAppHistory() tea.Cmd {
	key := m.selected
	store, ok := m.readyAppStore(key)
	if !ok {
		return nil
	}
	entry := m.appDeploys[key]
	if entry != nil && (entry.asking || time.Since(entry.asked) < factsEvery) {
		return nil
	}
	if entry == nil {
		entry = &subCache[[]state.DeployView]{}
		m.appDeploys[key] = entry
	}
	entry.asking, entry.asked = true, time.Now()
	ctx, gen := m.ctx, m.detailGen
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, askTimeout)
		defer cancel()
		history, err := store.AppHistory(ctx, key.server, key.app, true)
		return appHistoryMsg{gen: gen, key: key, history: history, err: err}
	}
}

func (m *model) gotAppHistory(msg appHistoryMsg) {
	if msg.gen != m.detailGen {
		return
	}
	entry := m.appDeploys[msg.key]
	if entry == nil {
		entry = &subCache[[]state.DeployView]{asked: time.Now()}
		m.appDeploys[msg.key] = entry
	}
	entry.asking, entry.loaded = false, true
	if msg.err != nil {
		entry.err = msg.err.Error()
		return
	}
	entry.err, entry.value = "", msg.history
}

func (m *model) askAppSettings() tea.Cmd {
	key := m.selected
	store, ok := m.readyAppStore(key)
	if !ok {
		return nil
	}
	entry := m.appSettings[key]
	if entry != nil && (entry.asking || time.Since(entry.asked) < factsEvery) {
		return nil
	}
	if entry == nil {
		entry = &subCache[state.AppSettings]{}
		m.appSettings[key] = entry
	}
	entry.asking, entry.asked = true, time.Now()
	ctx, gen := m.ctx, m.detailGen
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, askTimeout)
		defer cancel()
		settings, err := store.AppSettings(ctx, key.server, key.app, true)
		return appSettingsMsg{gen: gen, key: key, settings: settings, err: err}
	}
}

func (m *model) gotAppSettings(msg appSettingsMsg) {
	if msg.gen != m.detailGen {
		return
	}
	entry := m.appSettings[msg.key]
	if entry == nil {
		entry = &subCache[state.AppSettings]{asked: time.Now()}
		m.appSettings[msg.key] = entry
	}
	entry.asking, entry.loaded = false, true
	if msg.err != nil {
		entry.err = msg.err.Error()
		return
	}
	entry.err, entry.value = "", msg.settings
}

func (m *model) askServerAccess() tea.Cmd {
	name := m.selectedServer
	store, ok := m.readyServerStore(name)
	if !ok {
		return nil
	}
	entry := m.srvAccess[name]
	if entry != nil && (entry.asking || time.Since(entry.asked) < factsEvery) {
		return nil
	}
	if entry == nil {
		entry = &subCache[state.ServerAccess]{}
		m.srvAccess[name] = entry
	}
	entry.asking, entry.asked = true, time.Now()
	ctx, gen := m.ctx, m.detailGen
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, askTimeout)
		defer cancel()
		access, err := store.ServerAccess(ctx, name, true)
		return serverAccessMsg{gen: gen, server: name, access: access, err: err}
	}
}

func (m *model) gotServerAccess(msg serverAccessMsg) {
	if msg.gen != m.detailGen {
		return
	}
	entry := m.srvAccess[msg.server]
	if entry == nil {
		entry = &subCache[state.ServerAccess]{asked: time.Now()}
		m.srvAccess[msg.server] = entry
	}
	entry.asking, entry.loaded = false, true
	if msg.err != nil {
		entry.err = msg.err.Error()
		return
	}
	entry.err, entry.value = "", msg.access
}

func (m *model) askServerBucket() tea.Cmd {
	name := m.selectedServer
	store, ok := m.readyServerStore(name)
	if !ok {
		return nil
	}
	entry := m.srvBucket[name]
	if entry != nil && (entry.asking || time.Since(entry.asked) < factsEvery) {
		return nil
	}
	if entry == nil {
		entry = &subCache[state.BucketView]{}
		m.srvBucket[name] = entry
	}
	entry.asking, entry.asked = true, time.Now()
	ctx, gen := m.ctx, m.detailGen
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, askTimeout)
		defer cancel()
		bucket, err := store.ServerBucket(ctx, name, true)
		return serverBucketMsg{gen: gen, server: name, bucket: bucket, err: err}
	}
}

func (m *model) gotServerBucket(msg serverBucketMsg) {
	if msg.gen != m.detailGen {
		return
	}
	entry := m.srvBucket[msg.server]
	if entry == nil {
		entry = &subCache[state.BucketView]{asked: time.Now()}
		m.srvBucket[msg.server] = entry
	}
	entry.asking, entry.loaded = false, true
	if msg.err != nil {
		entry.err = msg.err.Error()
		return
	}
	entry.err, entry.value = "", msg.bucket
}

func (m *model) why(err error, said string) string {
	for line := range strings.Lines(said) {
		if reason, ok := strings.CutPrefix(strings.TrimSpace(line), terminal.SymbolFailed+" "); ok {
			return reason
		}
	}
	return err.Error()
}

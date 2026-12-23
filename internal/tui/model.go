package tui

import (
	"context"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/state"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

type tab int

const (
	appsTab tab = iota
	serversTab
	backupsTab
	catalogTab
	cloudTab
)

var tabNames = []string{"Apps", "Servers", "Backups", "Catalog", "Cloud"}

type appSubTab int

const (
	appOverviewSubTab appSubTab = iota
	appEnvSubTab
	appDomainsSubTab
	appBackupsSubTab
	appDeploysSubTab
	appSettingsSubTab
)

var appSubTabNames = []string{"Overview", "Env", "Domains", "Backups", "Deploys", "Settings"}

type serverSubTab int

const (
	serverOverviewSubTab serverSubTab = iota
	serverAccessSubTab
	serverSettingsSubTab
)

var serverSubTabNames = []string{"Overview", "Access", "Settings"}

type pendingState struct {
	Kinds []string
	Count int
}

func (p *pendingState) record(kind string) {
	if kind == "" {
		return
	}
	if !slices.Contains(p.Kinds, kind) {
		p.Kinds = append(p.Kinds, kind)
	}
	p.Count++
}

type model struct {
	ctx context.Context
	cli CLI

	width, height int
	tab           tab
	appTab        appSubTab
	serverTab     serverSubTab
	focusDetail   bool
	actionIdx     int
	backupFilter  int

	servers         []server
	selected        appKey
	selectedServer  string
	selectedCat     string
	selectedCatalog string
	selectedCloud   string
	facts           map[appKey]*facts
	appEnv          map[appKey]*subCache[[]string]
	appDomains      map[appKey]*subCache[[]state.DomainView]
	appBackups      map[appKey]*subCache[state.AppBackups]
	appDeploys      map[appKey]*subCache[[]state.DeployView]
	appSettings     map[appKey]*subCache[state.AppSettings]
	srvAccess       map[string]*subCache[state.ServerAccess]
	srvBucket       map[string]*subCache[state.BucketView]
	pendingChanges  map[appKey]pendingState
	detailGen       int

	catalog       []state.CatalogEntry
	catalogLoaded bool
	catalogErr    string

	cloud       state.CloudView
	cloudLoaded bool
	cloudAsking bool

	asking *asking
	help   bool

	run        *run
	background *run
	runs       int
	message    string
	frame      int
}

type asking struct {
	title   string
	preview string
	copy    string
	copied  bool
	part    terminal.Part
	then    func() tea.Cmd
	run     *run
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
	deploys []daemon.RollbackDeploy
	backups []protocol.DatabaseBackup
	err     string
	loaded  bool
	asked   time.Time
}

type subCache[T any] struct {
	value  T
	err    string
	loaded bool
	asking bool
	asked  time.Time
}

func newModel(ctx context.Context, cli CLI) *model {
	m := &model{
		ctx:            ctx,
		cli:            cli,
		width:          80,
		height:         24,
		facts:          map[appKey]*facts{},
		appEnv:         map[appKey]*subCache[[]string]{},
		appDomains:     map[appKey]*subCache[[]state.DomainView]{},
		appBackups:     map[appKey]*subCache[state.AppBackups]{},
		appDeploys:     map[appKey]*subCache[[]state.DeployView]{},
		appSettings:    map[appKey]*subCache[state.AppSettings]{},
		srvAccess:      map[string]*subCache[state.ServerAccess]{},
		srvBucket:      map[string]*subCache[state.BucketView]{},
		pendingChanges: map[appKey]pendingState{},
	}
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
		if m.asking != nil {
			if m.asking.copy != "" && msg.String() == "ctrl+y" {
				return m, m.copyConfirmTarget()
			}
			return m, m.answer(msg)
		}
		return m, m.pressed(msg.String())
	case tickMsg:
		return m, tea.Batch(m.askAll(), m.askSelectedDetail(), tick())
	case spinMsg:
		m.frame++
		return m, spin()
	case statusMsg:
		m.gotStatus(msg)
		return m, m.askSelectedDetail()
	case factsMsg:
		m.gotFacts(msg)
	case appEnvMsg:
		m.gotAppEnv(msg)
	case appDomainsMsg:
		m.gotAppDomains(msg)
	case appBackupsMsg:
		m.gotAppBackups(msg)
	case appHistoryMsg:
		m.gotAppHistory(msg)
	case appSettingsMsg:
		m.gotAppSettings(msg)
	case serverAccessMsg:
		m.gotServerAccess(msg)
	case serverBucketMsg:
		m.gotServerBucket(msg)
	case catalogMsg:
		m.gotCatalog(msg)
	case cloudMsg:
		m.gotCloud(msg)
	case outputMsg:
		return m, m.gotOutput(msg)
	case questionMsg:
		return m, m.gotQuestion(msg)
	case endedMsg:
		return m, m.gotEnded(msg)
	}
	return m, nil
}

func (m *model) copyConfirmTarget() tea.Cmd {
	if m.asking == nil || m.asking.copy == "" {
		return nil
	}
	if err := copyText(m.asking.copy); err != nil {
		m.message = terminal.Failed("could not copy: " + err.Error())
		return nil
	}
	m.asking.copied = true
	m.message = terminal.Done("copied")
	return nil
}

func (m *model) ask(title string, part terminal.Part, then func() tea.Cmd) {
	m.asking = &asking{title: title, part: part, then: then}
}

func (m *model) askPreview(title, preview, copyTarget string, part terminal.Part, then func() tea.Cmd) {
	m.asking = &asking{title: title, preview: preview, copy: copyTarget, part: part, then: then}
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

func (m *model) serverView(s server) state.ServerView {
	return state.ServerViewFromStatus(s.name, s.status, s.err, m.cli.Latest, m.cli.Unreachable)
}

func (m *model) backupViews(key appKey, known *facts) []state.BackupView {
	if known == nil || len(known.backups) == 0 {
		return nil
	}
	now := time.Now()
	out := make([]state.BackupView, 0, len(known.backups))
	for _, db := range known.backups {
		out = append(out, state.BackupViewFromDatabase(key.server, key.app, db, now, m.cli.Check))
	}
	return out
}

func (m *model) catalogCategories() []string {
	var cats []string
	for _, entry := range m.catalog {
		cat := entry.Category
		if cat == "" {
			cat = "Other"
		}
		if !slices.Contains(cats, cat) {
			cats = append(cats, cat)
		}
	}
	slices.Sort(cats)
	return append([]string{""}, cats...)
}

func (m *model) catalogInCategory(cat string) []state.CatalogEntry {
	var out []state.CatalogEntry
	for _, entry := range m.catalog {
		ec := entry.Category
		if ec == "" {
			ec = "Other"
		}
		if cat == "" || ec == cat {
			out = append(out, entry)
		}
	}
	return out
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
	switch m.tab {
	case serversTab:
		return appKey{server: m.selectedServer}, m.selectedServer != ""
	case catalogTab:
		srv := m.selectedServer
		if srv == "" {
			srv = m.selected.server
		}
		return appKey{server: srv}, srv != ""
	case cloudTab:
		name := m.selectedCloud
		if name == "" {
			name = m.selectedServer
		}
		return appKey{server: name}, name != ""
	}
	_, ok := m.appStatus(m.selected)
	return m.selected, ok
}

func (m *model) move(step int) {
	m.actionIdx = 0
	switch m.tab {
	case serversTab:
		names := make([]string, len(m.servers))
		for i, server := range m.servers {
			names[i] = server.name
		}
		next := moved(names, m.selectedServer, step)
		if next != m.selectedServer {
			m.selectedServer = next
			m.serverTab = serverOverviewSubTab
		}
	case catalogTab:
		m.selectedCat = moved(m.catalogCategories(), m.selectedCat, step)
	case cloudTab:
		items := []string{""}
		for _, s := range m.cloud.Servers {
			items = append(items, s.Name)
		}
		if len(items) == 1 {
			for _, s := range m.servers {
				items = append(items, s.name)
			}
		}
		m.selectedCloud = moved(items, m.selectedCloud, step)
	default:
		next := moved(m.apps(), m.selected, step)
		if next != m.selected {
			m.selected = next
			m.appTab = appOverviewSubTab
		}
	}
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

func (m *model) resetDetailCaches() {
	m.detailGen++
	m.facts = map[appKey]*facts{}
	m.appEnv = map[appKey]*subCache[[]string]{}
	m.appDomains = map[appKey]*subCache[[]state.DomainView]{}
	m.appBackups = map[appKey]*subCache[state.AppBackups]{}
	m.appDeploys = map[appKey]*subCache[[]state.DeployView]{}
	m.appSettings = map[appKey]*subCache[state.AppSettings]{}
	m.srvAccess = map[string]*subCache[state.ServerAccess]{}
	m.srvBucket = map[string]*subCache[state.BucketView]{}
}

func (m *model) pendingOf(key appKey, app daemon.AppStatus) (kinds []string, count int, ok bool) {
	p, hasLocal := m.pendingChanges[key]
	kinds = slices.Clone(app.PendingChanges)
	count = app.PendingCount
	if hasLocal {
		for _, kind := range p.Kinds {
			if !slices.Contains(kinds, kind) {
				kinds = append(kinds, kind)
			}
		}
		count = max(count, p.Count)
	}
	ok = app.NeedsRestart || count > 0 || len(kinds) > 0 || hasLocal
	return kinds, count, ok
}

func (m *model) pendingSummary(key appKey, app daemon.AppStatus) string {
	kinds, count, ok := m.pendingOf(key, app)
	if !ok {
		return ""
	}
	summary := daemon.PendingSummary(kinds, count)
	if summary == "" {
		return daemon.PendingSummary([]string{"env"}, 1)
	}
	return summary
}

func (m *model) appBackupViews(key appKey) (views []state.BackupView, loaded bool, errText string) {
	if ab, ok := m.appBackups[key]; ok && ab.loaded {
		if ab.err != "" {
			return nil, true, ab.err
		}
		return ab.value.Backups, true, ab.value.Error
	}
	if known := m.facts[key]; known != nil && len(known.backups) > 0 {
		return m.backupViews(key, known), true, ""
	}
	if known := m.facts[key]; known != nil && known.loaded && m.cli.Binary == "" {
		return m.backupViews(key, known), true, known.err
	}
	return nil, false, ""
}

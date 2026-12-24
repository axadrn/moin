package tui

import (
	"context"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/state"
	"github.com/axadrn/moin/internal/ui/terminal"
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
	filter        string
	filtering     bool
	mouseX        int
	mouseY        int
	hits          hitMap

	servers        []server
	selected       appKey
	selectedServer string
	selectedCat    string
	selectedCloud  string
	facts          map[appKey]*facts
	appEnv         map[appKey]*subCache[[]string]
	appDomains     map[appKey]*subCache[[]state.DomainView]
	appBackups     map[appKey]*subCache[state.AppBackups]
	appDeploys     map[appKey]*subCache[[]state.DeployView]
	appSettings    map[appKey]*subCache[state.AppSettings]
	srvAccess      map[string]*subCache[state.ServerAccess]
	srvBucket      map[string]*subCache[state.BucketView]
	pendingChanges map[appKey]pendingState
	detailGen      int

	catalog       []state.CatalogEntry
	catalogLoaded bool
	catalogAsking bool
	catalogErr    string

	cloud       state.CloudView
	cloudLoaded bool
	cloudAsking bool
	cloudAsked  time.Time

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
		mouseX:         -1,
		mouseY:         -1,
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
		if m.filtering {
			m.filter += strings.TrimRight(msg.Content, "\r\n")
			m.keepFilteredSelection()
			return m, m.askTabData()
		}
	case tea.MouseMotionMsg:
		m.mouseX, m.mouseY = msg.X, msg.Y
	case tea.MouseClickMsg:
		m.mouseX, m.mouseY = msg.X, msg.Y
		return m, m.clicked(msg)
	case tea.MouseWheelMsg:
		return m, m.wheeled(msg)
	case tea.KeyPressMsg:
		m.mouseX, m.mouseY = -1, -1
		if m.asking != nil {
			if m.asking.copy != "" && msg.String() == "ctrl+y" {
				return m, m.copyConfirmTarget()
			}
			return m, m.answer(msg)
		}
		if m.filtering {
			return m, m.filterPressed(msg)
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
	m.clearOverlayHits()
	m.asking = &asking{title: title, part: part, then: then}
}

func (m *model) askPreview(title, preview, copyTarget string, part terminal.Part, then func() tea.Cmd) {
	m.clearOverlayHits()
	m.asking = &asking{title: title, preview: preview, copy: copyTarget, part: part, then: then}
}

func (m *model) answer(msg tea.Msg) tea.Cmd {
	asked := m.asking
	asked.part.Update(msg)
	if !asked.part.Done() {
		return nil
	}
	m.asking = nil
	m.clearOverlayHits()
	cmd := asked.then()
	m.askPending()
	return cmd
}

func (m *model) serverView(s server) state.ServerView {
	return state.ServerViewFromStatus(s.name, s.status, s.err, m.cli.Latest, m.cli.Unreachable)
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

func (m *model) matchesFilter(parts ...string) bool {
	q := strings.TrimSpace(strings.ToLower(m.filter))
	if q == "" {
		return true
	}
	for _, p := range parts {
		if strings.Contains(strings.ToLower(p), q) {
			return true
		}
	}
	return false
}

func (m *model) filteredApps() []appKey {
	var keys []appKey
	for _, srv := range m.servers {
		if srv.err != nil {
			continue
		}
		for _, app := range srv.status.Apps {
			if !m.matchesFilter(app.Name, srv.name, app.Catalog) {
				continue
			}
			keys = append(keys, appKey{srv.name, app.Name})
		}
	}
	return keys
}

func (m *model) filteredServers() []server {
	var out []server
	for _, srv := range m.servers {
		if !m.matchesFilter(srv.name, srv.status.Version) {
			continue
		}
		out = append(out, srv)
	}
	return out
}

func (m *model) filteredCatalogInCategory(cat string) []state.CatalogEntry {
	var out []state.CatalogEntry
	for _, entry := range m.catalogInCategory(cat) {
		if !m.matchesFilter(entry.Name, entry.Title, entry.Category, entry.Pitch) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func (m *model) filteredCatalogCategories() []string {
	all := m.catalogCategories()
	if strings.TrimSpace(m.filter) == "" {
		return all
	}
	out := []string{""}
	for _, cat := range all[1:] {
		if len(m.filteredCatalogInCategory(cat)) > 0 {
			out = append(out, cat)
		}
	}
	return out
}

func (m *model) filteredCloudItems() []string {
	items := []string{""}
	if len(m.cloud.Servers) > 0 {
		for _, s := range m.cloud.Servers {
			if m.matchesFilter(s.Name) {
				items = append(items, s.Name)
			}
		}
	} else {
		for _, s := range m.servers {
			if m.matchesFilter(s.name) {
				items = append(items, s.name)
			}
		}
	}
	return items
}

func (m *model) keepFilteredSelection() {
	switch m.tab {
	case serversTab:
		srvs := m.filteredServers()
		if len(srvs) == 0 {
			return
		}
		for _, s := range srvs {
			if s.name == m.selectedServer {
				return
			}
		}
		m.selectedServer = srvs[0].name
		m.serverTab = serverOverviewSubTab
	case catalogTab:
		cats := m.filteredCatalogCategories()
		if !slices.Contains(cats, m.selectedCat) {
			m.selectedCat = ""
		}
	case cloudTab:
		items := m.filteredCloudItems()
		if !slices.Contains(items, m.selectedCloud) {
			m.selectedCloud = ""
		}
	default:
		keys := m.filteredApps()
		if len(keys) == 0 {
			return
		}
		if slices.Contains(keys, m.selected) {
			return
		}
		m.selected = keys[0]
		m.appTab = appOverviewSubTab
	}
}

func (m *model) move(step int) {
	m.actionIdx = 0
	switch m.tab {
	case serversTab:
		srvs := m.filteredServers()
		names := make([]string, len(srvs))
		for i, server := range srvs {
			names[i] = server.name
		}
		next := moved(names, m.selectedServer, step)
		if next != m.selectedServer {
			m.selectedServer = next
			m.serverTab = serverOverviewSubTab
		}
	case catalogTab:
		m.selectedCat = moved(m.filteredCatalogCategories(), m.selectedCat, step)
	case cloudTab:
		m.selectedCloud = moved(m.filteredCloudItems(), m.selectedCloud, step)
	default:
		next := moved(m.filteredApps(), m.selected, step)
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
	m.cloudAsked = time.Time{}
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
	return nil, false, ""
}

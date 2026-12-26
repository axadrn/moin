package tui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/state"
	"github.com/axadrn/moin/internal/ui/terminal"
)

const maxRollbackActions = 5

const (
	backupFilterAll = iota
	backupFilterBucket
	backupFilterCloud
)

var backupFilterNames = []string{"All", "Your S3", "Cloud (locked)"}

type detailAction struct {
	key     string
	label   string
	hint    string
	primary bool
	danger  bool
	run     func(m *model) tea.Cmd
}

func (a detailAction) identity() string {
	return cmp.Or(a.key, a.label)
}

func (m *model) backupFilterName() string {
	if m.backupFilter < 0 || m.backupFilter >= len(backupFilterNames) {
		return backupFilterNames[0]
	}
	return backupFilterNames[m.backupFilter]
}

func (m *model) cycleBackupFilter() tea.Cmd {
	m.backupFilter = (m.backupFilter + 1) % len(backupFilterNames)
	m.actionKey = "backup-filter"
	m.message = terminal.Muted.Render("Backups filter: " + m.backupFilterName())
	return nil
}

func matchesBackupTarget(target, where, want string) bool {
	return target == "both" ||
		target == want ||
		strings.Contains(strings.ToLower(target), want) ||
		strings.Contains(strings.ToLower(where), want)
}

func filterSnapshots(snaps []state.SnapshotView, want string) []state.SnapshotView {
	var out []state.SnapshotView
	for _, snap := range snaps {
		if matchesBackupTarget(snap.Target, snap.Where, want) {
			out = append(out, snap)
		}
	}
	return out
}

func (m *model) filterBackupViews(views []state.BackupView) []state.BackupView {
	if m.backupFilter == backupFilterAll {
		return views
	}
	want := "bucket"
	if m.backupFilter == backupFilterCloud {
		want = "cloud"
	}
	var out []state.BackupView
	for _, bv := range views {
		snaps := filterSnapshots(bv.Snapshots, want)
		if len(snaps) == 0 && !matchesBackupTarget(bv.Target, bv.Where, want) {
			continue
		}
		filtered := bv
		filtered.Snapshots = snaps
		filtered.Count = len(snaps)
		out = append(out, filtered)
	}
	return out
}

func (m *model) detailActions() []detailAction {
	switch m.tab {
	case serversTab:
		return m.serverActions()
	case backupsTab:
		return m.backupActions()
	case catalogTab:
		return m.catalogActions()
	case cloudTab:
		return m.cloudActions()
	default:
		return m.appActions()
	}
}

func (m *model) resetAction() {
	m.actionIdx = 0
	m.actionKey = ""
	m.detail = paneScroll{}
}

func (m *model) syncAction() {
	actions := m.detailActions()
	if len(actions) == 0 {
		m.actionIdx = 0
		m.actionKey = ""
		return
	}
	if m.actionKey != "" {
		if idx := slices.IndexFunc(actions, func(a detailAction) bool { return a.identity() == m.actionKey }); idx >= 0 {
			m.actionIdx = idx
			return
		}
	}
	m.actionIdx = min(max(m.actionIdx, 0), len(actions)-1)
	m.actionKey = actions[m.actionIdx].identity()
}

func action(label, hint, line string, review bool) detailAction {
	return detailAction{
		label: label,
		hint:  hint,
		run:   func(m *model) tea.Cmd { return m.runAction(line, review) },
	}
}

func dangerAction(label, hint, line string) detailAction {
	return detailAction{
		label:  label,
		hint:   hint,
		danger: true,
		run:    func(m *model) tea.Cmd { return m.runAction(line, true) },
	}
}

func confirmAction(label, hint string, danger bool, words []string, target string) detailAction {
	args := slices.Clone(words)
	return detailAction{
		key:    strings.Join(args, "\x00"),
		label:  label,
		hint:   hint,
		danger: danger,
		run:    func(m *model) tea.Cmd { return m.confirmDirect(args, target) },
	}
}

func (m *model) rollbackChoices() []state.DeployView {
	var out []state.DeployView
	if entry, ok := m.appDeploys[m.selected]; ok && entry.loaded {
		for _, dep := range entry.value {
			if !dep.Live && dep.Number > 0 && dep.Status != "failed" {
				out = append(out, dep)
			}
		}
	}
	slices.SortFunc(out, func(a, b state.DeployView) int {
		return b.Number - a.Number
	})
	if len(out) > maxRollbackActions {
		out = out[:maxRollbackActions]
	}
	return out
}

func (m *model) appActions() []detailAction {
	app, ok := m.appStatus(m.selected)
	if !ok {
		return nil
	}
	switch m.appTab {
	case appEnvSubTab:
		return m.appEnvActions()
	case appDomainsSubTab:
		return m.appDomainActions()
	case appBackupsSubTab:
		return m.appBackupActions()
	case appDeploysSubTab:
		return m.appDeployActions()
	case appSettingsSubTab:
		return m.appSettingsActions(app)
	default:
		return m.appOverviewActions(app)
	}
}

func (m *model) appOverviewActions(app daemon.AppStatus) []detailAction {
	stopStart := action("Stop", "app stop", "app stop", true)
	if app.Stopped {
		stopStart = action("Start", "app start", "app start", true)
	}
	restart := action("Restart", "app restart", "app restart", true)
	if _, count, pending := m.pendingOf(m.selected, app); pending {
		restart.primary = true
		if count > 0 {
			restart.label = "Restart (apply " + strconv.Itoa(count) + ")"
		} else {
			restart.label = "Restart (apply changes)"
		}
	}
	return []detailAction{
		action("Logs", "app logs --follow", "app logs --follow", false),
		restart,
		stopStart,
	}
}

func (m *model) appEnvActions() []detailAction {
	actions := []detailAction{
		action("Set env", "env set", "env set", false),
		action("Bulk .env", "env set --file -", "env set --file -", false),
	}
	entry, ok := m.appEnv[m.selected]
	if !ok || !entry.loaded {
		return actions
	}
	for _, name := range entry.value {
		actions = append(actions, confirmAction("Remove env: "+name, "env rm", true, []string{"env", "rm", name}, name))
	}
	return actions
}

func (m *model) appDomainActions() []detailAction {
	actions := []detailAction{action("Add domain", "domain add", "domain add", false)}
	entry, ok := m.appDomains[m.selected]
	if !ok || !entry.loaded {
		return actions
	}
	for _, d := range entry.value {
		hint := cmp.Or(d.Service, "domain rm")
		actions = append(actions, confirmAction("Remove domain: "+d.Domain, hint, true, []string{"domain", "rm", d.Domain}, d.Domain))
	}
	return actions
}

func (m *model) appBackupActions() []detailAction {
	filesAction := action("Backup files: on", "backup files on", "backup files on", true)
	if ab, ok := m.appBackups[m.selected]; ok && ab.loaded && ab.value.Files {
		filesAction = action("Backup files: off", "backup files off", "backup files off", true)
	}
	return []detailAction{
		action("Back up", "backup add", "backup add", true),
		action("Schedule", "backup set --every --keep", "backup set", true),
		filesAction,
		action("Restore", "backup restore", "backup restore", true),
	}
}

func (m *model) appDeployActions() []detailAction {
	actions := []detailAction{action("Log", "app history", "app history", false)}
	for _, dep := range m.rollbackChoices() {
		tag := "v" + strconv.Itoa(dep.Number)
		hint := "app rollback --to " + tag
		if dep.When != "" {
			hint = dep.When
			if dep.From != "" {
				hint += " · " + dep.From
			}
		}
		actions = append(actions, confirmAction("Rollback to "+tag, hint, false, []string{"app", "rollback", "--to", tag}, tag))
	}
	return actions
}

func (m *model) appSettingsActions(app daemon.AppStatus) []detailAction {
	entry, ok := m.appSettings[m.selected]
	loaded := ok && entry.loaded
	settings := state.AppSettings{}
	if loaded {
		settings = entry.value
	}

	actions := []detailAction{action("Set password", "password set", "password set", false)}
	if app.Password || settings.Password.Enabled {
		actions = append(actions, dangerAction("Remove password", "password rm", "password rm"))
	}
	actions = append(actions, action("Set follow", "follow add", "follow add", true))
	if settings.Follow.Repo != "" || settings.Follow.Image != "" {
		actions = append(actions, dangerAction("Remove follow", "follow rm", "follow rm"))
	}
	if app.PreviewOf == "" {
		if settings.Preview != nil && settings.Preview.Domain != "" {
			actions = append(actions, confirmAction("Disable previews", "preview rm", true, []string{"preview", "rm"}, app.Name))
		} else {
			actions = append(actions, action("Enable previews", "preview add", "preview add", true))
		}
	}
	actions = append(actions, action("Add network", "network add", "network add", false))
	for _, n := range settings.Networks {
		actions = append(actions, confirmAction("Remove network: "+n.Name, "network rm", true, []string{"network", "rm", n.Name}, n.Name))
	}
	actions = append(actions,
		action("SQL", "app sql", "app sql", true),
		action("Run a command", "app exec", "app exec", true),
		action("Compose", "app compose", "app compose", false),
	)
	if app.Catalog != "" {
		actions = append(actions, action("Update", "app update", "app update", true))
	}
	return append(actions, dangerAction("Remove app", "app rm", "app rm"))
}

func (m *model) serverActions() []detailAction {
	s, ok := m.serverNamed(m.selectedServer)
	if !ok {
		return []detailAction{
			action("Create server", "server create", "server create", true),
			action("Add server", "server add", "server add", false),
		}
	}
	switch m.serverTab {
	case serverTopSubTab:
		return []detailAction{action("Watch live", "top --watch", "top --watch", false)}
	case serverHistorySubTab:
		return []detailAction{action("Full history", "history", "history", false)}
	case serverAccessSubTab:
		return m.serverAccessActions()
	case serverSettingsSubTab:
		return []detailAction{
			action("Set bucket", "backup set --bucket", "backup set", true),
			action("Confirm key", "backup confirm", "backup confirm", true),
			action("New key", "backup set --new-key", "backup set --new-key", true),
			action("Update", "server update", "server update", true),
			dangerAction("Remove server", "server rm", "server rm"),
			dangerAction("Force remove server", "Forget even if apps still run or server is gone", "server rm --force"),
		}
	default:
		cloudAct := action("Connect cloud", "cloud connect", "cloud connect", true)
		if s.answered && s.err == nil && s.status.Cloud {
			cloudAct = dangerAction("Disconnect cloud", "cloud disconnect", "cloud disconnect")
		}
		return []detailAction{
			action("Secure", "server secure", "server secure", true),
			cloudAct,
			action("Create server", "server create", "server create", true),
			action("Add server", "server add", "server add", false),
		}
	}
}

func (m *model) serverAccessActions() []detailAction {
	var access state.ServerAccess
	if entry, ok := m.serverAccess[m.selectedServer]; ok && entry.loaded {
		access = entry.value
	}
	actions := []detailAction{action("Add key", "key add", "key add", false)}
	for _, k := range access.Keys {
		target, hint := k.Name, k.Fingerprint
		if target == "" {
			target, hint = k.Fingerprint, "unnamed"
		}
		if target == "" {
			continue
		}
		actions = append(actions, confirmAction("Remove key: "+target, hint, true, []string{"key", "rm", target}, target))
	}
	actions = append(actions, action("Add alert", "alert add", "alert add", false))
	for i, label := range access.Alerts {
		index := strconv.Itoa(i + 1)
		target := cmp.Or(label, index)
		actions = append(actions, confirmAction("Remove alert: "+target, "#"+index, true, []string{"alert", "rm", index}, target))
	}
	actions = append(actions, action("Add registry", "registry add", "registry add", false))
	for _, r := range access.Registries {
		hint := cmp.Or(r.User, "registry rm")
		actions = append(actions, confirmAction("Remove registry: "+r.Registry, hint, true, []string{"registry", "rm", r.Registry}, r.Registry))
	}
	return actions
}

func (m *model) backupActions() []detailAction {
	actions := []detailAction{
		{
			key:   "backup-filter",
			label: "Filter: " + m.backupFilterName(),
			hint:  "All / Your S3 / Cloud (locked)",
			run:   func(m *model) tea.Cmd { return m.cycleBackupFilter() },
		},
	}
	if _, ok := m.appStatus(m.selected); !ok {
		return actions
	}
	return append(actions,
		action("Back up", "backup add", "backup add", true),
		action("Restore", "backup restore", "backup restore", true),
		action("Download", "backup download", "backup download", true),
	)
}

func (m *model) catalogActions() []detailAction {
	if !m.catalogLoaded || m.catalogErr != "" {
		return nil
	}
	entries := m.filteredCatalogInCategory(m.selectedCat)
	actions := make([]detailAction, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name
		title := cmp.Or(entry.Title, name)
		var parts []string
		if entry.Category != "" {
			parts = append(parts, entry.Category)
		}
		if entry.Pitch != "" {
			parts = append(parts, entry.Pitch)
		}
		actions = append(actions, detailAction{
			key:   "catalog:" + name,
			label: title,
			hint:  strings.Join(parts, " · "),
			run: func(m *model) tea.Cmd {
				return m.runAction("app deploy --catalog "+name+" --app "+name, true)
			},
		})
	}
	return actions
}

func (m *model) selectedCloudServer() (state.CloudServerView, bool) {
	if m.selectedCloud == "" || strings.HasPrefix(m.selectedCloud, "@") {
		return state.CloudServerView{}, false
	}
	for _, s := range m.cloud.Servers {
		if s.Name == m.selectedCloud {
			return s, true
		}
	}
	for _, s := range m.servers {
		if s.name == m.selectedCloud {
			return state.CloudServerView{
				Name:    s.name,
				Cloud:   s.answered && s.status.Cloud,
				Version: s.status.Version,
			}, true
		}
	}
	return state.CloudServerView{}, false
}

func (m *model) cloudActions() []detailAction {
	switch m.selectedCloud {
	case "@status":
		return m.cloudStatusActions()
	case "@heartbeats":
		return m.cloudHeartbeatActions()
	}
	openBackups := detailAction{
		label: "Open Backups",
		hint:  "view & restore in Backups tab",
		run: func(m *model) tea.Cmd {
			return m.selectTab(backupsTab)
		},
	}
	if srv, ok := m.selectedCloudServer(); ok {
		return m.cloudServerActions(srv, openBackups)
	}
	billing := action("Billing", build.Name+" cloud billing", "cloud billing", false)
	if !m.cloud.SignedIn {
		connect := action("Connect server", "cloud connect", "cloud connect", true)
		if len(m.cloud.Servers) > 0 {
			name := m.cloud.Servers[0].Name
			connect = action("Connect "+name, "cloud connect --server "+name, "cloud connect --server "+name, true)
		}
		return []detailAction{connect, billing}
	}
	return []detailAction{
		billing,
		openBackups,
		dangerAction("Sign out", "cloud logout", "cloud logout"),
	}
}

func (m *model) cloudStatusActions() []detailAction {
	actions := []detailAction{action("Add status page", "cloud status add", "cloud status add", true)}
	for _, p := range m.cloud.StatusPages {
		if p.Slug == "" {
			continue
		}
		actions = append(actions, confirmAction("Remove: "+p.Slug, "cloud status rm", true, []string{"cloud", "status", "rm", p.Slug}, p.Slug))
	}
	return actions
}

func (m *model) cloudHeartbeatActions() []detailAction {
	actions := []detailAction{action("Add heartbeat", "cloud heartbeat add", "cloud heartbeat add", true)}
	for _, hb := range m.cloud.Heartbeats {
		if hb.Name == "" {
			continue
		}
		actions = append(actions, confirmAction("Remove: "+hb.Name, "cloud heartbeat rm", true, []string{"cloud", "heartbeat", "rm", hb.Name}, hb.Name))
	}
	return actions
}

func (m *model) cloudServerActions(srv state.CloudServerView, openBackups detailAction) []detailAction {
	name := srv.Name
	actions := []detailAction{
		{
			label: "Open server",
			hint:  "Servers tab",
			run: func(m *model) tea.Cmd {
				m.selectedServer = name
				m.serverTab = serverOverviewSubTab
				return m.selectTab(serversTab)
			},
		},
	}
	if srv.Cloud {
		actions = append(actions, dangerAction("Disconnect", "cloud disconnect --server "+name, "cloud disconnect --server "+name))
	} else {
		actions = append(actions, action("Connect", "cloud connect --server "+name, "cloud connect --server "+name, true))
	}
	return append(actions, openBackups)
}

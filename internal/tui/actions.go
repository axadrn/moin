package tui

import (
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/runner"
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
	label   string
	hint    string
	primary bool
	danger  bool
	run     func(m *model) tea.Cmd
}

func (m *model) backupFilterName() string {
	if m.backupFilter < 0 || m.backupFilter >= len(backupFilterNames) {
		return backupFilterNames[0]
	}
	return backupFilterNames[m.backupFilter]
}

func (m *model) cycleBackupFilter() tea.Cmd {
	m.backupFilter = (m.backupFilter + 1) % len(backupFilterNames)
	m.message = terminal.Muted.Render("Backups filter: " + m.backupFilterName())
	return nil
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
		var snaps []state.SnapshotView
		for _, snap := range bv.Snapshots {
			if snap.Target == "both" || snap.Target == want || strings.Contains(strings.ToLower(snap.Where), want) {
				snaps = append(snaps, snap)
			}
		}
		if len(snaps) == 0 && !strings.Contains(strings.ToLower(bv.Target), want) && !strings.Contains(strings.ToLower(bv.Where), want) {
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

func (m *model) clampAction() {
	actions := m.detailActions()
	if len(actions) == 0 {
		m.actionIdx = 0
		return
	}
	m.actionIdx = min(max(m.actionIdx, 0), len(actions)-1)
}

func act(label, hint, line string, review bool) detailAction {
	return detailAction{
		label: label,
		hint:  hint,
		run:   func(m *model) tea.Cmd { return m.runAction(line, review) },
	}
}

func actDanger(label, hint, line string) detailAction {
	return detailAction{
		label:  label,
		hint:   hint,
		danger: true,
		run:    func(m *model) tea.Cmd { return m.runAction(line, true) },
	}
}

func actConfirm(label, hint string, danger bool, words []string, target string) detailAction {
	args := slices.Clone(words)
	return detailAction{
		label:  label,
		hint:   hint,
		danger: danger,
		run:    func(m *model) tea.Cmd { return m.confirmDirect(args, target) },
	}
}

func (m *model) rollbackChoices() []state.DeployView {
	var out []state.DeployView
	if entry, ok := m.appDeploys[m.selected]; ok && entry.loaded && len(entry.value) > 0 {
		for _, dep := range entry.value {
			if !dep.Live && dep.Number > 0 && dep.Status != "failed" {
				out = append(out, dep)
			}
		}
	} else if known := m.facts[m.selected]; known != nil && known.loaded {
		for _, dep := range known.deploys {
			if !dep.Live && dep.Number > 0 && dep.Status != "failed" {
				out = append(out, state.DeployView{Number: dep.Number, Status: dep.Status})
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
		actions := []detailAction{act("Set env", "env set", "env set", false)}
		if entry, ok := m.appEnv[m.selected]; ok && entry.loaded {
			for _, name := range entry.value {
				actions = append(actions, actConfirm("Remove env: "+name, "env rm", true, []string{"env", "rm", name}, name))
			}
		}
		return actions
	case appDomainsSubTab:
		actions := []detailAction{act("Add domain", "domain add", "domain add", false)}
		if entry, ok := m.appDomains[m.selected]; ok && entry.loaded {
			for _, d := range entry.value {
				hint := "domain rm"
				if d.Service != "" {
					hint = d.Service
				}
				actions = append(actions, actConfirm("Remove domain: "+d.Domain, hint, true, []string{"domain", "rm", d.Domain}, d.Domain))
			}
		}
		return actions
	case appBackupsSubTab:
		return []detailAction{
			act("Back up", "backup add", "backup add", true),
			act("Schedule", "backup set --every --keep", "backup set", true),
			act("Restore", "backup restore", "backup restore", true),
		}
	case appDeploysSubTab:
		actions := []detailAction{act("Log", "app history", "app history", false)}
		for _, dep := range m.rollbackChoices() {
			tag := "v" + strconv.Itoa(dep.Number)
			hint := "app rollback --to " + tag
			if dep.When != "" {
				hint = dep.When
				if dep.From != "" {
					hint += " · " + dep.From
				}
			}
			actions = append(actions, actConfirm("Rollback to "+tag, hint, false, []string{"app", "rollback", "--to", tag}, tag))
		}
		return actions
	case appSettingsSubTab:
		settingsEntry, settingsLoaded := m.appSettings[m.selected]
		actions := []detailAction{act("Set password", "password set", "password set", false)}
		if app.Password || (settingsLoaded && settingsEntry.loaded && settingsEntry.value.Password.Enabled) {
			actions = append(actions, act("Remove password", "password rm", "password rm", true))
		}
		actions = append(actions, act("Set follow", "follow add", "follow add", true))
		if settingsLoaded && settingsEntry.loaded && (settingsEntry.value.Follow.Repo != "" || settingsEntry.value.Follow.Image != "") {
			actions = append(actions, act("Remove follow", "follow rm", "follow rm", true))
		}
		actions = append(actions, act("Add network", "network add", "network add", false))
		if settingsLoaded && settingsEntry.loaded {
			for _, n := range settingsEntry.value.Networks {
				actions = append(actions, actConfirm("Remove network: "+n.Name, "network rm", true, []string{"network", "rm", n.Name}, n.Name))
			}
		}
		actions = append(actions,
			act("SQL", "app sql", "app sql", true),
			act("Exec", "app exec", "app exec", true),
			act("Compose", "app compose", "app compose", false),
		)
		if app.Catalog != "" {
			actions = append(actions, act("Update", "app update", "app update", true))
		}
		actions = append(actions, actDanger("Remove app", "app rm", "app rm"))
		return actions
	default:
		stopStart := act("Stop", "app stop", "app stop", true)
		if app.Stopped {
			stopStart = act("Start", "app start", "app start", true)
		}
		restart := act("Restart", "app restart", "app restart", true)
		if _, count, pending := m.pendingOf(m.selected, app); pending {
			restart.primary = true
			if count > 0 {
				restart.label = "Restart (apply " + strconv.Itoa(count) + ")"
			} else {
				restart.label = "Restart (apply changes)"
			}
		}
		return []detailAction{
			act("Logs", "app logs --follow", "app logs --follow", false),
			restart,
			stopStart,
		}
	}
}

func (m *model) serverActions() []detailAction {
	s, ok := m.serverNamed(m.selectedServer)
	if !ok {
		return []detailAction{
			act("Add server", "server add", "server add", false),
		}
	}
	switch m.serverTab {
	case serverAccessSubTab:
		actions := []detailAction{act("Add key", "key add", "key add", false)}
		accessEntry, accessLoaded := m.srvAccess[m.selectedServer]
		if accessLoaded && accessEntry.loaded {
			for _, k := range accessEntry.value.Keys {
				target := k.Name
				hint := k.Fingerprint
				if target == "" {
					target = k.Fingerprint
					hint = "unnamed"
				}
				if target == "" {
					continue
				}
				actions = append(actions, actConfirm("Remove key: "+target, hint, true, []string{"key", "rm", target}, target))
			}
		}
		actions = append(actions, act("Add alert", "alert add", "alert add", false))
		if accessLoaded && accessEntry.loaded {
			for i, label := range accessEntry.value.Alerts {
				index := strconv.Itoa(i + 1)
				target := label
				if target == "" {
					target = index
				}
				actions = append(actions, actConfirm("Remove alert: "+target, "#"+index, true, []string{"alert", "rm", index}, target))
			}
		}
		actions = append(actions, act("Add registry", "registry add", "registry add", false))
		if accessLoaded && accessEntry.loaded {
			for _, r := range accessEntry.value.Registries {
				hint := "registry rm"
				if r.User != "" {
					hint = r.User
				}
				actions = append(actions, actConfirm("Remove registry: "+r.Registry, hint, true, []string{"registry", "rm", r.Registry}, r.Registry))
			}
		}
		return actions
	case serverSettingsSubTab:
		return []detailAction{
			act("Set bucket", "backup set --bucket", "backup set", true),
			act("Confirm key", "backup confirm", "backup confirm", true),
			act("New key", "backup set --new-key", "backup set --new-key", true),
			act("Update", "server update", "server update", true),
			actDanger("Remove server", "server rm", "server rm"),
			actDanger("Force remove server", "Forget even if apps still run or server is gone", "server rm --force"),
		}
	default:
		cloudAct := act("Connect cloud", "cloud connect", "cloud connect", true)
		if s.answered && s.err == nil && s.status.Cloud {
			cloudAct = act("Disconnect cloud", "cloud disconnect", "cloud disconnect", true)
		}
		return []detailAction{
			act("Secure", "server secure", "server secure", true),
			cloudAct,
			act("Add server", "server add", "server add", false),
		}
	}
}

func (m *model) backupActions() []detailAction {
	actions := []detailAction{
		{
			label: "Filter: " + m.backupFilterName(),
			hint:  "All / Your S3 / Cloud (locked)",
			run:   func(m *model) tea.Cmd { return m.cycleBackupFilter() },
		},
	}
	if _, ok := m.appStatus(m.selected); !ok {
		return actions
	}
	return append(actions,
		act("Back up", "backup add", "backup add", true),
		act("Restore", "backup restore", "backup restore", true),
		act("Download", "backup download", "backup download", true),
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
		title := entry.Title
		if title == "" {
			title = name
		}
		hint := entry.Category
		if entry.Pitch != "" {
			if hint != "" {
				hint += " · " + entry.Pitch
			} else {
				hint = entry.Pitch
			}
		}
		actions = append(actions, detailAction{
			label: title,
			hint:  hint,
			run: func(m *model) tea.Cmd {
				return m.runAction("app deploy --catalog "+name+" --app "+name, true)
			},
		})
	}
	return actions
}

func (m *model) selectedCloudServer() (state.CloudServerView, bool) {
	if m.selectedCloud == "" {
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
	openBackups := detailAction{
		label: "Open Backups",
		hint:  "view & restore in Backups tab",
		run: func(m *model) tea.Cmd {
			m.tab = backupsTab
			m.focusDetail = false
			m.actionIdx = 0
			return m.askTabData()
		},
	}
	if srv, ok := m.selectedCloudServer(); ok {
		name := srv.Name
		actions := []detailAction{
			{
				label: "Open server",
				hint:  "Servers tab",
				run: func(m *model) tea.Cmd {
					m.tab = serversTab
					m.selectedServer = name
					m.serverTab = serverOverviewSubTab
					m.focusDetail = false
					m.actionIdx = 0
					return m.askSelectedDetail()
				},
			},
		}
		if srv.Cloud {
			actions = append(actions, actDanger("Disconnect", "cloud disconnect --server "+name, "cloud disconnect --server "+name))
		} else {
			actions = append(actions, act("Connect", "cloud connect --server "+name, "cloud connect --server "+name, true))
		}
		return append(actions, openBackups)
	}
	if !m.cloud.SignedIn {
		connect := act("Connect server", "cloud connect", "cloud connect", true)
		if len(m.cloud.Servers) > 0 {
			name := m.cloud.Servers[0].Name
			connect = act("Connect "+name, "cloud connect --server "+name, "cloud connect --server "+name, true)
		}
		return []detailAction{
			connect,
			{
				label: "Billing",
				hint:  build.Name + " cloud billing",
				run:   (*model).openCloudBilling,
			},
		}
	}
	return []detailAction{
		{
			label: "Billing",
			hint:  build.Name + " cloud billing",
			run:   (*model).openCloudBilling,
		},
		openBackups,
		actDanger("Sign out", "cloud logout", "cloud logout"),
	}
}

func (m *model) openCloudBilling() tea.Cmd {
	if _, ok := runner.Match(m.cli.Commands, []string{"cloud", "billing"}); ok {
		return m.runAction("cloud billing", false)
	}
	if strings.HasPrefix(m.cloud.Billing, "https://") {
		if err := launchBrowser(m.cloud.Billing); err != nil {
			m.message = "Open it in your browser: " + m.cloud.Billing
			return nil
		}
		m.message = terminal.Done("Opened " + m.cloud.Billing)
		return nil
	}
	if m.cloud.Billing != "" {
		m.message = terminal.Muted.Render("Billing: " + m.cloud.Billing)
		return nil
	}
	m.message = terminal.Muted.Render("Billing is managed in " + build.Name + " cloud")
	return nil
}

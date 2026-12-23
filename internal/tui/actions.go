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

var backupFilterNames = []string{"All", "Bucket", "Cloud"}

type detailAction struct {
	label  string
	hint   string
	danger bool
	run    func(m *model) tea.Cmd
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
	if d, ok := m.selectedAppDetail(); ok && len(d.detail.History) > 0 {
		for _, dep := range d.detail.History {
			if !dep.Live && dep.Number > 0 {
				out = append(out, dep)
			}
		}
	} else if known := m.facts[m.selected]; known != nil && known.loaded {
		for _, dep := range known.deploys {
			if !dep.Live && dep.Number > 0 {
				out = append(out, state.DeployView{Number: dep.Number})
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
	stopStart := act("Stop", "app stop", "app stop", true)
	if app.Stopped {
		stopStart = act("Start", "app start", "app start", true)
	}
	actions := []detailAction{
		act("Logs", "app logs --follow", "app logs --follow", false),
		act("Restart", "app restart", "app restart", true),
		stopStart,
		act("Add domain", "domain add", "domain add", false),
	}
	detail, detailLoaded := m.selectedAppDetail()
	if detailLoaded {
		for _, d := range detail.detail.Domains {
			hint := "domain rm"
			if d.Service != "" {
				hint = d.Service
			}
			actions = append(actions, actConfirm("Remove domain: "+d.Domain, hint, true, []string{"domain", "rm", d.Domain}, d.Domain))
		}
	}
	actions = append(actions, act("Set env", "env set", "env set", false))
	if detailLoaded {
		for _, name := range detail.detail.EnvNames {
			actions = append(actions, actConfirm("Remove env: "+name, "env rm", true, []string{"env", "rm", name}, name))
		}
	}
	actions = append(actions,
		act("Back up", "backup add", "backup add", true),
		act("Backup schedule", "backup set --every --keep", "backup set", true),
		act("Restore backup", "backup restore", "backup restore", true),
	)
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
	actions = append(actions,
		act("Database SQL", "app sql", "app sql", true),
		act("Container exec", "app exec", "app exec", true),
		act("Compose file", "app compose", "app compose", false),
		act("Set password", "password set", "password set", false),
	)
	if app.Password || (detailLoaded && detail.detail.Password.Enabled) {
		actions = append(actions, act("Remove password", "password rm", "password rm", true))
	}
	actions = append(actions, act("Set follow", "follow add", "follow add", true))
	if detailLoaded && (detail.detail.Follow.Repo != "" || detail.detail.Follow.Image != "") {
		actions = append(actions, act("Remove follow", "follow rm", "follow rm", true))
	}
	actions = append(actions,
		act("Add network", "network add", "network add", false),
	)
	if detailLoaded {
		for _, n := range detail.detail.Networks {
			actions = append(actions, actConfirm("Remove network: "+n.Name, "network rm", true, []string{"network", "rm", n.Name}, n.Name))
		}
	}
	actions = append(actions, actDanger("Remove app", "app rm", "app rm"))
	return actions
}

func (m *model) serverActions() []detailAction {
	s, ok := m.serverNamed(m.selectedServer)
	if !ok {
		return []detailAction{
			act("Add server", "server add", "server add", false),
		}
	}
	cloudAct := act("Connect cloud", "cloud connect", "cloud connect", true)
	if s.answered && s.err == nil && s.status.Cloud {
		cloudAct = act("Disconnect cloud", "cloud disconnect", "cloud disconnect", true)
	}
	actions := []detailAction{
		act("Add server", "server add", "server add", false),
		act("Update", "server update", "server update", true),
		act("Secure (Tailscale / Tunnel)", "server secure", "server secure", true),
		cloudAct,
		act("Set bucket", "backup set --bucket", "backup set", true),
		act("Confirm key", "backup confirm", "backup confirm", true),
		act("New key", "backup set --new-key", "backup set --new-key", true),
		act("Add key", "key add", "key add", false),
	}
	detail, detailLoaded := m.selectedServerDetail()
	if detailLoaded {
		for _, k := range detail.detail.Keys {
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
	if detailLoaded {
		for i, label := range detail.detail.Alerts {
			index := strconv.Itoa(i + 1)
			target := label
			if target == "" {
				target = index
			}
			actions = append(actions, actConfirm("Remove alert: "+target, "#"+index, true, []string{"alert", "rm", index}, target))
		}
	}
	actions = append(actions, act("Add registry", "registry add", "registry add", false))
	if detailLoaded {
		for _, r := range detail.detail.Registries {
			hint := "registry rm"
			if r.User != "" {
				hint = r.User
			}
			actions = append(actions, actConfirm("Remove registry: "+r.Registry, hint, true, []string{"registry", "rm", r.Registry}, r.Registry))
		}
	}
	actions = append(actions, actDanger("Remove server", "server rm", "server rm"))
	return actions
}

func (m *model) backupActions() []detailAction {
	actions := []detailAction{
		{
			label: "Filter: " + m.backupFilterName(),
			hint:  "All / Bucket / Cloud",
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
	entries := m.catalogInCategory(m.selectedCat)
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

func (m *model) cloudActions() []detailAction {
	return []detailAction{
		act("Connect server", "cloud connect", "cloud connect", true),
		act("Disconnect server", "cloud disconnect", "cloud disconnect", true),
		{
			label: "Billing",
			hint:  build.Name + " cloud billing",
			run:   (*model).openCloudBilling,
		},
		actDanger("Logout", "cloud logout", "cloud logout"),
	}
}

func (m *model) openCloudBilling() tea.Cmd {
	if _, ok := runner.Match(m.cli.Commands, []string{"cloud", "billing"}); ok {
		return m.runAction("cloud billing", false)
	}
	if strings.HasPrefix(m.cloud.Billing, "https://") {
		if err := openBrowser(m.cloud.Billing); err != nil {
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

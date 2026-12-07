package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

// The screen, top to bottom:
//
//	  moin   Apps 8   Servers 2   Backups 8                 ✓ all good
//	  ────────────────────────────────────────────────────────────────
//	  8/8 apps running · 2/2 servers online
//
//	  server-1                     │  crm
//	  ▌ crm      ● running   v14   │  ● running   v14 · deployed 16h ago
//	    finances ● running   v10   │  ──────────────────────────────────
//	                               │  Server    server-1
//	                               │  Domain    https://crm.example.com
//	  ────────────────────────────────────────────────────────────────
//	  ◐ restarting crm · health check · 3s
//	  ↑↓ select · enter logs · r restart · b rollback · ? help · q quit

// rule is a hairline across width.
func rule(width int) string {
	return lipgloss.NewStyle().Foreground(terminal.Line).Render(strings.Repeat("─", max(width, 0)))
}

// vbar is the hairline between the list and the side.
func vbar() string {
	return lipgloss.NewStyle().Foreground(terminal.Line).Render("│")
}

func (m *model) View() tea.View {
	margin := 2
	if m.width < 60 {
		margin = 1
	}
	cw := max(m.width-2*margin, 1)
	padSide := strings.Repeat(" ", margin)

	// Top: header + hairline (2 rows). Bottom: hairline + status + keys (3 rows).
	head := []string{
		padSide + m.header(cw),
		padSide + rule(cw),
	}
	bodyRows := max(m.height-5, 3)

	var body []string
	if m.app != nil {
		body = m.logsView(cw, bodyRows)
	} else {
		body = m.splitBody(cw, bodyRows)
	}
	for len(body) < bodyRows {
		body = append(body, "")
	}
	body = body[:bodyRows]
	for i := range body {
		body[i] = padSide + body[i]
	}

	screen := strings.Join(append(head, body...), "\n")
	if overlay := m.overlay(); overlay != "" {
		x := max((m.width-lipgloss.Width(overlay))/2, 0)
		y := 2 + max((bodyRows-lipgloss.Height(overlay))/2, 0)
		screen = lipgloss.NewCompositor(
			lipgloss.NewLayer(screen),
			lipgloss.NewLayer(overlay).X(x).Y(y).Z(1),
		).Render()
	}

	lines := strings.Split(screen, "\n")
	for len(lines) < 2+bodyRows {
		lines = append(lines, "")
	}
	lines = append(lines[:2+bodyRows],
		padSide+rule(cw),
		padSide+m.statusLine(),
		padSide+m.keys(cw),
	)
	for len(lines) < m.height {
		lines = append(lines, "")
	}
	lines = lines[:m.height]
	for i, line := range lines {
		lines[i] = terminal.Fit(line, m.width)
	}
	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true
	return view
}

// header is one line: the mark of moin, the tabs with their counts, and
// at the right how everything is.
func (m *model) header(width int) string {
	left := terminal.Mark.Render(build.Name) + "   " + m.tabs()
	right := m.summary()
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 2 {
		return terminal.Fit(left, width)
	}
	return left + strings.Repeat(" ", gap) + right
}

// summary says in one chip how everything is: the worst thing first.
func (m *model) summary() string {
	asking, down, needs := 0, 0, 0
	for _, server := range m.servers {
		switch {
		case !server.answered:
			asking++
		case server.err != nil:
			down++
		default:
			needs += len(m.needs(server))
		}
	}
	switch {
	case down > 0:
		return terminal.Danger.Render(terminal.SymbolFailed + " " + human.Counted(down, "server") + " unreachable")
	case needs == 1:
		return terminal.Warning.Render(terminal.SymbolWarn + " 1 thing needs you")
	case needs > 1:
		return terminal.Warning.Render(terminal.SymbolWarn + " " + strconv.Itoa(needs) + " things need you")
	case asking > 0:
		return terminal.Warning.Render(m.spinner() + " asking " + human.Counted(asking, "server"))
	}
	return terminal.Success.Render(terminal.SymbolDone + " all good")
}

// tabs are the names of the three views with their counts, the open one
// bold and underlined.
func (m *model) tabs() string {
	counts := []int{len(m.apps()), len(m.servers), len(m.apps())}
	parts := make([]string, 0, len(tabNames))
	for index, name := range tabNames {
		number := terminal.Dim.Render(" " + strconv.Itoa(counts[index]))
		if tab(index) == m.tab && m.app == nil {
			parts = append(parts, lipgloss.NewStyle().Bold(true).Underline(true).Render(name)+terminal.Muted.Render(" "+strconv.Itoa(counts[index])))
			continue
		}
		parts = append(parts, terminal.Muted.Render(name)+number)
	}
	return strings.Join(parts, "   ")
}

// kpiLine is a quiet summary strip at the top of the body when there is
// vertical room: how many apps run and how many servers answered.
func (m *model) kpiLine() string {
	if len(m.servers) == 0 {
		return ""
	}
	answered, online, totalApps, runningApps := 0, 0, 0, 0
	for _, s := range m.servers {
		if !s.answered {
			continue
		}
		answered++
		if s.err != nil {
			continue
		}
		online++
		for _, app := range s.status.Apps {
			totalApps++
			if app.Running {
				runningApps++
			}
		}
	}
	if answered == 0 {
		return ""
	}
	frac := func(a, b int) string {
		if b > 0 && a < b {
			return terminal.Warning.Bold(true).Render(strconv.Itoa(a)) + terminal.Dim.Render("/"+strconv.Itoa(b))
		}
		return terminal.Bold.Render(strconv.Itoa(a)) + terminal.Dim.Render("/"+strconv.Itoa(b))
	}
	parts := []string{
		frac(runningApps, totalApps) + " " + terminal.Muted.Render("apps running"),
		frac(online, len(m.servers)) + " " + terminal.Muted.Render("servers online"),
	}
	return strings.Join(parts, terminal.Dim.Render("  ·  "))
}

// splitBody is the borderless master-detail split, with an optional KPI
// strip when the terminal is tall enough.
func (m *model) splitBody(cw, rows int) []string {
	var out []string
	if rows >= 12 {
		if kpi := m.kpiLine(); kpi != "" {
			out = append(out, kpi, "")
			rows -= 2
		}
	}
	if cw < 68 {
		list := scrolled(m.listLines(cw), rows)
		for i := range rows {
			line := ""
			if i < len(list) {
				line = terminal.Fit(list[i], cw)
			}
			out = append(out, line)
		}
		return out
	}
	leftW := min(max(cw*40/100, 26), 44)
	sep := " " + vbar() + "  "
	rightW := max(cw-leftW-3, 16)

	list := scrolled(m.listLines(leftW), rows)
	side := m.sidePane(rightW)

	for i := range rows {
		l, r := "", ""
		if i < len(list) {
			l = list[i]
		}
		if i < len(side) {
			r = side[i]
		}
		out = append(out, terminal.Pad(terminal.Fit(l, leftW), leftW)+sep+terminal.Fit(r, rightW))
	}
	return out
}

// listRow is one row of a list: what it shows and whether it is selected.
type listRow struct {
	text     string
	selected bool
}

// listLines are the rows of the open tab's list.
func (m *model) listLines(width int) []listRow {
	if m.tab == serversTab {
		return m.serverRows(width)
	}
	nameWidth := 0
	for _, key := range m.apps() {
		nameWidth = max(nameWidth, lipgloss.Width(key.app))
	}
	nameWidth = min(nameWidth, max(width-18, 8))
	var rows []listRow
	for _, server := range m.servers {
		head := terminal.Muted.Bold(true).Render(server.name)
		switch {
		case !server.answered:
			head += "  " + terminal.Warning.Render(m.spinner())
		case server.err != nil:
			head += "  " + terminal.Danger.Render(terminal.SymbolFailed+" unreachable")
		}
		if len(rows) > 0 {
			rows = append(rows, listRow{})
		}
		rows = append(rows, listRow{text: head})
		if server.answered && server.err == nil && len(server.status.Apps) == 0 {
			rows = append(rows, listRow{text: "  " + terminal.Dim.Render("no apps yet")})
		}
		for _, app := range server.status.Apps {
			if server.err != nil {
				break
			}
			key := appKey{server.name, app.Name}
			name := terminal.Pad(terminal.Fit(app.Name, nameWidth), nameWidth)
			state := appState(app) + "  " + terminal.Dim.Render(releaseName(app.Release))
			switch {
			case m.action != nil && m.action.key == key:
				state = terminal.Warning.Render(m.spinner() + " " + m.action.verb)
			case m.tab == backupsTab:
				state = m.backupChip(key)
			}
			rows = append(rows, m.row(key == m.selected, name+"  "+state, width))
		}
	}
	return rows
}

// serverRows are the rows of the servers tab.
func (m *model) serverRows(width int) []listRow {
	nameWidth := 0
	for _, server := range m.servers {
		nameWidth = max(nameWidth, lipgloss.Width(server.name))
	}
	nameWidth = min(nameWidth, max(width-20, 8))
	var rows []listRow
	for _, server := range m.servers {
		state := terminal.Badge(terminal.StatusLive, "online") + "  " + terminal.Muted.Render(human.Counted(len(server.status.Apps), "app"))
		switch {
		case !server.answered:
			state = terminal.Warning.Render(m.spinner() + " asking")
		case server.err != nil:
			state = terminal.Badge(terminal.StatusFailed, "unreachable")
		case len(m.needs(server)) > 0:
			state = terminal.Warning.Render(terminal.SymbolWarn+" needs you") + "  " + terminal.Muted.Render(human.Counted(len(server.status.Apps), "app"))
		}
		rows = append(rows, m.row(server.name == m.selectedServer, terminal.Pad(terminal.Fit(server.name, nameWidth), nameWidth)+"  "+state, width))
	}
	return rows
}

// row is one list item, the selected one marked, cut to width.
func (m *model) row(selected bool, text string, width int) listRow {
	return listRow{text: terminal.Fit(terminal.Row(text, selected), width), selected: selected}
}

// scrolled are the rows that fit, scrolled so the selected one shows.
func scrolled(rows []listRow, room int) []string {
	if room <= 0 {
		return nil
	}
	first := 0
	for index, row := range rows {
		if row.selected && index >= room {
			first = index - room + 1
		}
	}
	lines := make([]string, 0, min(len(rows)-first, room))
	for _, row := range rows[first:] {
		lines = append(lines, row.text)
	}
	return lines
}

// sideTitle is the heading of the right detail pane.
func (m *model) sideTitle() string {
	if m.tab == serversTab {
		return m.selectedServer
	}
	if _, ok := m.appStatus(m.selected); ok {
		return m.selected.app
	}
	return build.Name
}

// sidePane draws the right detail pane: hero title, hairline divider,
// and wrapped content.
func (m *model) sidePane(width int) []string {
	if m.tab == serversTab {
		return m.serverFacts(width)
	}
	app, ok := m.appStatus(m.selected)
	if !ok {
		return m.emptyLines(width)
	}
	if m.tab == backupsTab {
		return m.backupFacts(m.selected, width)
	}
	known := m.facts[m.selected]
	lines := []string{
		terminal.Bold.Render(app.Name) + "   " + appState(app) + "  " + terminal.Muted.Render(releaseName(app.Release)+m.deployedAgo(known)),
		rule(width),
	}
	switch {
	case app.Stopped:
		lines = append(lines, "")
		lines = append(lines, wrapStyled(app.Name+" is stopped. Start it with "+build.Name+" start --app "+app.Name+" --server "+m.selected.server, width, terminal.Muted)...)
	case !app.Running:
		lines = append(lines, "")
		lines = append(lines, wrapPrefixed(terminal.Failed(""), "  ", app.Name+" crashed. Its logs say why: press enter", width, lipgloss.NewStyle())...)
	}
	lines = append(lines, "", fact("Server", m.selected.server))
	addresses := app.Addresses
	if len(addresses) == 0 {
		lines = append(lines, fact("Domain", terminal.Muted.Render("none yet")))
		lines = append(lines, fact("", terminal.Accent.Render(build.Name+" domains add <domain> --app "+app.Name+" --server "+m.selected.server)))
	} else {
		for index, address := range addresses {
			label := "Domain"
			if index > 0 {
				label = ""
			}
			lines = append(lines, fact(label, address))
		}
	}
	if app.Password {
		lines = append(lines, fact("Password", "on"))
	}
	lines = append(lines, fact("Deploys", m.releasesLine(known)))
	switch {
	case known == nil || !known.loaded:
		lines = append(lines, fact("Backups", terminal.Warning.Render(m.spinner())+" "+terminal.Muted.Render("asking")))
	case known.err != "":
		lines = append(lines, fact("Backups", terminal.Failed(known.err)))
	case len(known.backups) == 0:
		lines = append(lines, fact("Backups", terminal.Muted.Render("no database to copy")))
	default:
		for index, database := range known.backups {
			label := "Backups"
			if index > 0 {
				label = ""
			}
			state := backupState(database, time.Now())
			one := database.Database + "  " + state
			if lipgloss.Width(one) <= max(width-10, 12) {
				lines = append(lines, fact(label, one))
			} else {
				lines = append(lines, fact(label, database.Database), fact("", state))
			}
		}
	}
	server, _ := m.serverNamed(m.selected.server)
	return append(lines, needSection(serverNeeds(server), width)...)
}

// deployedAgo says when the live release was deployed, from the facts.
func (m *model) deployedAgo(known *facts) string {
	if known == nil {
		return ""
	}
	for _, release := range known.releases {
		if release.Live {
			return " · deployed " + human.Ago(release.At, time.Now())
		}
	}
	return ""
}

// releasesLine says how many releases a rollback can go back to.
func (m *model) releasesLine(known *facts) string {
	switch {
	case known == nil || !known.loaded:
		return terminal.Warning.Render(m.spinner()) + " " + terminal.Muted.Render("asking")
	case known.err != "":
		return terminal.Failed(known.err)
	}
	older := 0
	for _, release := range known.releases {
		if !release.Live {
			older++
		}
	}
	if older == 0 {
		return terminal.Muted.Render("only this one")
	}
	return fmt.Sprintf("%d older", older) + terminal.Muted.Render(" · b rollback")
}

// emptyLines are the side before there is any app: how to deploy one.
func (m *model) emptyLines(width int) []string {
	for _, server := range m.servers {
		if !server.answered {
			return []string{terminal.Warning.Render(m.spinner()) + " Asking your servers what runs there."}
		}
	}
	server := "<server>"
	if len(m.servers) > 0 {
		server = m.servers[0].name
	}
	return []string{
		terminal.Bold.Render("No apps yet."),
		rule(width),
		"",
		terminal.Muted.Render("Deploy one from its folder:"),
		"",
		"  " + terminal.Accent.Render(build.Name+" deploy --app my-app --server "+server),
	}
}

// serverFacts are the facts of the selected server.
func (m *model) serverFacts(width int) []string {
	server, ok := m.serverNamed(m.selectedServer)
	switch {
	case !ok:
		return nil
	case !server.answered:
		return []string{terminal.Bold.Render(server.name), rule(width), "", terminal.Warning.Render(m.spinner()) + " Asking " + server.name + "."}
	case server.err != nil:
		lines := []string{
			terminal.Bold.Render(server.name) + "   " + terminal.Badge(terminal.StatusFailed, "unreachable"),
			rule(width),
			"",
		}
		return append(lines, wrapStyled(m.cli.Explain(server.err), width, lipgloss.NewStyle())...)
	}
	status := server.status
	running := 0
	for _, app := range status.Apps {
		if app.Running {
			running++
		}
	}
	apps := human.Counted(len(status.Apps), "app")
	if len(status.Apps) > 0 {
		apps += terminal.Muted.Render(fmt.Sprintf(", %d running", running))
	}
	lines := []string{
		terminal.Bold.Render(server.name) + "   " + terminal.Badge(terminal.StatusLive, "online") + "  " + terminal.Muted.Render(build.Name+" "+status.Version),
		rule(width),
		"",
		fact("Apps", apps),
	}
	if build.NewerVersion(m.cli.Latest, status.Version) {
		lines = append(lines, fact("Outdated", terminal.Muted.Render("newest "+m.cli.Latest)))
		for _, command := range m.cli.Update(server.name) {
			lines = append(lines, fact("", terminal.Accent.Render(command)))
		}
	}
	if len(status.Watchers) == 0 {
		lines = append(lines,
			fact("Watchers", terminal.Warning.Render(daemon.NoWatcher)),
			fact("", terminal.Accent.Render(build.Name+" watcher connect --server "+server.name)))
	}
	for index, watcher := range status.Watchers {
		label := "Watchers"
		if index > 0 {
			label = ""
		}
		lines = append(lines, fact(label, watcher))
	}
	if status.PublicSSH {
		lines = append(lines,
			fact("SSH", terminal.Danger.Render("port 22 is open to the internet")),
			fact("", terminal.Accent.Render(build.Name+" secure --server "+server.name)))
	} else {
		lines = append(lines, fact("SSH", terminal.Success.Render(terminal.SymbolDone)+" only over Tailscale"))
	}
	knocks := terminal.Muted.Render("none today")
	if status.KnocksToday > 0 {
		knocks = human.Knocks(status.KnocksToday)
	}
	lines = append(lines, fact("Knocks", knocks))
	return append(lines, needSection(status.Needs, width)...)
}

// backupFacts are the backups of an app: each database with its check
// and its copies (bucket and moin cloud).
func (m *model) backupFacts(key appKey, width int) []string {
	known := m.facts[key]
	head := []string{
		terminal.Bold.Render(key.app) + "   " + terminal.Muted.Render("backups on "+key.server),
		rule(width),
		"",
	}
	switch {
	case known == nil || !known.loaded:
		return append(head, terminal.Warning.Render(m.spinner())+" Asking "+key.server+" for the copies of "+key.app+".")
	case known.err != "":
		return append(head, wrapPrefixed(terminal.Failed(""), "  ", known.err, width, lipgloss.NewStyle())...)
	case len(known.backups) == 0:
		msg := key.app + " has no database " + build.Name + " can copy: no SQLite file on a volume, no Postgres, MySQL, MariaDB, MongoDB, ClickHouse or Redis service."
		return append(head, wrapStyled(msg, width, terminal.Muted)...)
	}
	now := time.Now()
	lines := head
	for i, database := range known.backups {
		if i > 0 {
			lines = append(lines, "")
		}
		title := terminal.Bold.Render(database.Database)
		if database.Kind != "" {
			title += "  " + terminal.Dim.Render(database.Kind)
		}
		lines = append(lines, title)
		lines = append(lines, m.checkStateLines(database, now, width)...)
		if database.Error != "" {
			lines = append(lines, wrapPrefixed(terminal.Failed(""), "  ", database.Error, width, lipgloss.NewStyle())...)
		}
		if database.CloudError != "" {
			lines = append(lines, wrapPrefixed(terminal.Warn(""), "  ", "moin cloud: "+database.CloudError, width, lipgloss.NewStyle())...)
		}
		switch {
		case len(database.Copies) == 0 && database.CopiedAt != nil:
			lines = append(lines, wrapStyled("Last copy "+human.Ago(*database.CopiedAt, now)+" (at a watcher). Sign in with "+build.Name+" watcher connect --server "+key.server+" to list them here.", width, terminal.Muted)...)
			continue
		case len(database.Copies) == 0:
			lines = append(lines, terminal.Warn("no copy yet")+terminal.Muted.Render(" · c takes one now"))
			continue
		}
		lines = append(lines, "")
		var rows [][]string
		for _, copy := range database.Copies[:min(len(database.Copies), 6)] {
			var meta []string
			if copy.Size > 0 {
				meta = append(meta, terminal.Muted.Render(human.Size(float64(copy.Size))))
			}
			if copy.Where != "" {
				meta = append(meta, terminal.Dim.Render(copy.Where))
			}
			if copy.ID == database.CheckedCopy && database.CheckError == "" {
				meta = append(meta, terminal.Success.Render(terminal.SymbolDone+" checked"))
			}
			rows = append(rows, []string{"  " + copy.ID, human.Ago(copy.At, now), strings.Join(meta, "  ")})
		}
		for _, undo := range database.Undos {
			rows = append(rows, []string{"  undo-" + undo.ID, human.Ago(undo.At, now), terminal.Muted.Render("before a restore")})
		}
		lines = append(lines, strings.Split(terminal.Table(nil, rows, width), "\n")...)
		if older := len(database.Copies) - 6; older > 0 {
			lines = append(lines, terminal.Note(fmt.Sprintf("and %d older · enter to restore", older)))
		}
	}
	return lines
}

// backupChip is how the backups of an app are, in a few words for the
// list.
func (m *model) backupChip(key appKey) string {
	known := m.facts[key]
	switch {
	case known == nil || !known.loaded:
		return terminal.Warning.Render(m.spinner())
	case known.err != "":
		return terminal.Badge(terminal.StatusFailed, "unknown")
	case len(known.backups) == 0:
		return terminal.Dim.Render("no database")
	}
	worst := ""
	for _, database := range known.backups {
		state := backupState(database, time.Now())
		if worst == "" || strings.Contains(state, terminal.SymbolFailed) || (strings.Contains(state, terminal.SymbolWarn) && !strings.Contains(worst, terminal.SymbolFailed)) {
			worst = state
		}
	}
	return worst
}

// backupState is how one database is backed up, in a few words.
func backupState(database protocol.DatabaseBackup, now time.Time) string {
	switch {
	case database.Error != "":
		return terminal.Badge(terminal.StatusFailed, "backup failed")
	case database.CheckError != "":
		return terminal.Badge(terminal.StatusFailed, "check failed")
	case len(database.Copies) == 0 && database.CopiedAt == nil:
		return terminal.Warning.Render(terminal.SymbolWarn + " no copy yet")
	case database.CheckedAt == nil && len(database.Copies) > 0:
		return terminal.Muted.Render(fmt.Sprintf("%s, newest %s", human.Counted(len(database.Copies), "copy"), human.Ago(database.Copies[0].At, now)))
	case database.CheckedAt == nil:
		return terminal.Muted.Render("copied " + human.Ago(*database.CopiedAt, now))
	case len(database.Copies) == 0:
		return terminal.Success.Render(terminal.SymbolDone + " checked " + human.Ago(*database.CheckedAt, now))
	}
	return terminal.Success.Render(terminal.SymbolDone+" checked "+human.Ago(*database.CheckedAt, now)) + terminal.Muted.Render(" · "+human.Counted(len(database.Copies), "copy"))
}

// checkStateLines says how the last daily restore check went, as the
// CLI says it, wrapped to width.
func (m *model) checkStateLines(database protocol.DatabaseBackup, now time.Time, width int) []string {
	lines := terminal.Wrap(m.cli.Check(database, now), width)
	for i := 1; i < len(lines); i++ {
		lines[i] = "  " + lines[i]
	}
	return lines
}

// serverNeeds are what on a server needs you, each with the command
// that settles it: what the server says, and port 22 open to the
// internet.
func serverNeeds(server server) []daemon.Need {
	needs := slices.Clone(server.status.Needs)
	if server.status.PublicSSH {
		needs = append(needs, daemon.Need{Text: server.name + ": port 22 is open to the internet.", Command: build.Name + " secure --server " + server.name})
	}
	return needs
}

// needs are the actionable problems on a server that raise the header
// count: server needs (excluding soft hints) plus crashed apps.
func (m *model) needs(server server) []daemon.Need {
	var out []daemon.Need
	for _, need := range serverNeeds(server) {
		if !need.Soft {
			out = append(out, need)
		}
	}
	for _, app := range server.status.Apps {
		if !app.Running && !app.Stopped {
			out = append(out, daemon.Need{Text: app.Name + " crashed.", Command: build.Name + " logs --app " + app.Name + " --server " + server.name})
		}
	}
	return out
}

// needSection draws the "Needs you" block at the bottom of a detail pane,
// cleanly wrapped with hanging indents so nothing is ever cut off.
func needSection(needs []daemon.Need, width int) []string {
	if len(needs) == 0 {
		return nil
	}
	lines := []string{"", rule(width), terminal.Warning.Bold(true).Render("Needs you")}
	for _, need := range needs {
		lines = append(lines, "")
		if need.Soft {
			lines = append(lines, wrapStyled(need.Text, width, terminal.Muted)...)
		} else {
			lines = append(lines, wrapPrefixed(terminal.Warn(""), "  ", need.Text, width, lipgloss.NewStyle())...)
		}
		if need.Command != "" {
			lines = append(lines, wrapPrefixed("  "+terminal.Dim.Render(terminal.SymbolStep+" "), "    ", need.Command, width, terminal.Accent)...)
		}
	}
	return lines
}

// logsView is the borderless full-width live log view of the open app.
func (m *model) logsView(cw, rows int) []string {
	app := m.app
	state := terminal.Success.Render(terminal.SymbolLive) + " " + terminal.Muted.Render("following")
	if app.logsEnded != "" {
		state = terminal.Muted.Render(app.logsEnded)
	}
	left := terminal.Bold.Render(app.key.app) + terminal.Muted.Render(" on "+app.key.server+" · logs")
	gap := cw - lipgloss.Width(left) - lipgloss.Width(state)
	titleLine := left
	if gap >= 2 {
		titleLine += strings.Repeat(" ", gap) + state
	}
	lines := []string{titleLine, rule(cw)}
	logRoom := max(rows-2, 1)
	logs := app.logs[max(len(app.logs)-logRoom, 0):]
	if len(logs) == 0 && app.logsEnded == "" {
		lines = append(lines, terminal.Warning.Render(m.spinner())+" "+terminal.Muted.Render("waiting for the first line"))
	}
	for _, line := range logs {
		lines = append(lines, terminal.Fit(terminal.AppLog(line), cw))
	}
	return lines
}

// overlay is the open question or the help, floating in a crisp rounded
// window over the body, or "" when none is open.
func (m *model) overlay() string {
	width := min(m.width-4, 72)
	if width < 20 {
		return ""
	}
	switch {
	case m.asking != nil:
		var lines []string
		for line := range strings.Lines(m.asking.part.View().Content) {
			lines = append(lines, terminal.Wrap(strings.TrimSuffix(line, "\n"), width-4)...)
		}
		return modal(m.asking.title, lines, width)
	case m.help:
		return modal("Keys", helpLines(), width)
	}
	return ""
}

// modal renders lines inside a clean rounded floating card.
func modal(title string, lines []string, width int) string {
	inner := max(width-4, 1)
	content := make([]string, 0, len(lines)+2)
	content = append(content, terminal.Bold.Render(terminal.Fit(title, inner)), rule(inner))
	for _, line := range lines {
		content = append(content, terminal.Fit(line, inner))
	}
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(terminal.Border).
		Padding(0, 1).
		Width(width).
		Render(strings.Join(content, "\n"))
}

// statusLine is what runs now, or the last result.
func (m *model) statusLine() string {
	if m.action == nil {
		return m.message
	}
	text := terminal.Warning.Render(m.spinner()) + " " + m.action.what
	if m.action.step != "" {
		text += terminal.Muted.Render(" · " + m.action.step)
	}
	return text + terminal.Took(time.Since(m.action.since))
}

// keys are the keys that work now, dropping the pairs at the end that
// would not fit.
func (m *model) keys(width int) string {
	var pairs []string
	switch {
	case m.asking != nil:
		pairs = []string{"esc", "stop"}
	case m.help:
		pairs = []string{"any key", "closes the help"}
	case m.app != nil:
		pairs = []string{"esc", "back", "r", "restart", "b", "rollback", "o", "open", "q", "quit"}
	case m.tab == serversTab:
		pairs = []string{"↑↓", "select", "enter", "its apps", "tab", "next", "?", "help", "q", "quit"}
	case m.tab == backupsTab:
		pairs = []string{"↑↓", "select", "enter", "restore", "c", "copy now", "tab", "next", "?", "help", "q", "quit"}
	default:
		pairs = []string{"↑↓", "select", "enter", "logs", "r", "restart", "b", "rollback", "o", "open", "tab", "next", "?", "help", "q", "quit"}
		if _, ok := m.current(); !ok {
			pairs = []string{"tab", "next", "?", "help", "q", "quit"}
		}
	}
	return terminal.Keys(width, pairs...)
}

// helpLines say what each key does.
func helpLines() []string {
	keys := [][2]string{
		{"↑ ↓  j k", "select"},
		{"tab  ← →  1 2 3", "switch the tab"},
		{"enter", "open the row"},
		{"esc  ←", "back from the logs"},
		{"r", "restart the app"},
		{"b", "go back to an older deploy"},
		{"c", "copy the app's databases now"},
		{"R", "put a database back to a copy"},
		{"C", "the compose file moin runs, in your pager"},
		{"o", "open the app's domain in your browser"},
		{"q", "quit"},
	}
	rows := make([][]string, 0, len(keys))
	for _, key := range keys {
		rows = append(rows, []string{terminal.Bold.Render(key[0]), terminal.Muted.Render(key[1])})
	}
	lines := strings.Split(terminal.Table(nil, rows, 0), "\n")
	return append(lines, "",
		terminal.Muted.Render("Each step that changes a server asks first."),
		terminal.Muted.Render("Every server is asked again every "+human.Duration(refreshEvery)+"."),
		terminal.Muted.Render("Deploy from the app's folder: ")+terminal.Accent.Render(build.Name+" deploy --app <app> --server <server>"),
		terminal.Muted.Render("Everything else: ")+terminal.Accent.Render(build.Name+" help"))
}

// fact is one fact of the side: a muted label in a column, the value.
func fact(label, value string) string {
	return terminal.Muted.Render(terminal.Pad(label, 10)) + value
}

// wrapStyled wraps plain text to width and styles each line.
func wrapStyled(text string, width int, s lipgloss.Style) []string {
	lines := terminal.Wrap(text, width)
	for i, line := range lines {
		lines[i] = s.Render(line)
	}
	return lines
}

// wrapPrefixed wraps text with prefix on line 1 and indent on every
// continuation line, applying s to the text of each line.
func wrapPrefixed(prefix, indent, text string, width int, s lipgloss.Style) []string {
	leadW := max(lipgloss.Width(prefix), lipgloss.Width(indent))
	wrapped := terminal.Wrap(text, max(width-leadW, 12))
	out := make([]string, len(wrapped))
	for i, line := range wrapped {
		lead := indent
		if i == 0 {
			lead = prefix
		}
		out[i] = lead + s.Render(line)
	}
	return out
}

// spinner is the running symbol, turning.
func (m *model) spinner() string {
	return terminal.Spinner(m.frame)
}

// appState is how an app runs, as in the CLI's table.
func appState(app daemon.AppStatus) string {
	return terminal.State(app.State())
}

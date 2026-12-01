package tui

import (
	"fmt"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/style"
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

// theme is the surface palette of the terminal: subtle hairline rules and
// a clean selection band, adapting to dark and light terminals. Color
// still carries status only.
type theme struct {
	line        color.Color
	selBg       color.Color
	modalBorder color.Color
	muted       color.Color
	faint       color.Color
}

func (m *model) theme() theme {
	pick := lipgloss.LightDark(m.isDark)
	return theme{
		line:        pick(lipgloss.Color("#e4e4e7"), lipgloss.Color("#27272a")),
		selBg:       pick(lipgloss.Color("#e4e4e7"), lipgloss.Color("#27272a")),
		modalBorder: pick(lipgloss.Color("#d4d4d8"), lipgloss.Color("#3f3f46")),
		muted:       pick(lipgloss.Color("#52525b"), lipgloss.Color("#a1a1aa")),
		faint:       pick(lipgloss.Color("#a1a1aa"), lipgloss.Color("#52525b")),
	}
}

func (t theme) rule(width int) string {
	return lipgloss.NewStyle().Foreground(t.line).Render(strings.Repeat("─", max(width, 0)))
}

func (t theme) vbar() string {
	return lipgloss.NewStyle().Foreground(t.line).Render("│")
}

func (t theme) mutedText(s string) string {
	return lipgloss.NewStyle().Foreground(t.muted).Render(s)
}

func (t theme) faintText(s string) string {
	return lipgloss.NewStyle().Foreground(t.faint).Render(s)
}

// View draws the screen, exact width by height.
func (m *model) View() tea.View {
	t := m.theme()
	margin := 2
	if m.width < 60 {
		margin = 1
	}
	cw := max(m.width-2*margin, 1)
	padSide := strings.Repeat(" ", margin)

	// Top: header + hairline (2 rows). Bottom: hairline + status + keys (3 rows).
	head := []string{
		padSide + m.header(t, cw),
		padSide + t.rule(cw),
	}
	bodyRows := max(m.height-5, 3)

	var body []string
	if m.app != nil {
		body = m.logsView(t, cw, bodyRows)
	} else {
		body = m.splitBody(t, cw, bodyRows)
	}
	for len(body) < bodyRows {
		body = append(body, "")
	}
	body = body[:bodyRows]
	for i := range body {
		body[i] = padSide + body[i]
	}

	screen := strings.Join(append(head, body...), "\n")
	if overlay := m.overlay(t); overlay != "" {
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
		padSide+t.rule(cw),
		padSide+m.statusLine(),
		padSide+m.keys(t, cw),
	)
	for len(lines) < m.height {
		lines = append(lines, "")
	}
	lines = lines[:m.height]
	for i, line := range lines {
		lines[i] = fit(line, m.width)
	}
	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true
	return view
}

// header is one line: the mark of moin, the tabs with their counts, and
// at the right how everything is.
func (m *model) header(t theme, width int) string {
	left := style.Mark.Render(build.Name) + "   " + m.tabs(t)
	right := m.summary()
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 2 {
		return fit(left, width)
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
		return style.Danger.Render(style.SymbolFailed + " " + count(down, "server") + " unreachable")
	case needs == 1:
		return style.Warning.Render("! 1 thing needs you")
	case needs > 1:
		return style.Warning.Render("! " + strconv.Itoa(needs) + " things need you")
	case asking > 0:
		return style.Warning.Render(m.spinner() + " asking " + count(asking, "server"))
	}
	return style.Success.Render(style.SymbolDone + " all good")
}

// tabs are the names of the three views with their counts, the open one
// bold and underlined.
func (m *model) tabs(t theme) string {
	counts := []int{len(m.apps()), len(m.servers), len(m.apps())}
	parts := make([]string, 0, len(tabNames))
	for index, name := range tabNames {
		number := t.faintText(" " + strconv.Itoa(counts[index]))
		if tab(index) == m.tab && m.app == nil {
			parts = append(parts, lipgloss.NewStyle().Bold(true).Underline(true).Render(name)+t.mutedText(" "+strconv.Itoa(counts[index])))
			continue
		}
		parts = append(parts, t.mutedText(name)+number)
	}
	return strings.Join(parts, "   ")
}

// kpiLine is a quiet summary strip at the top of the body when there is
// vertical room: how many apps run and how many servers answered.
func (m *model) kpiLine(t theme) string {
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
			return style.Warning.Bold(true).Render(strconv.Itoa(a)) + t.faintText("/"+strconv.Itoa(b))
		}
		return style.Bold.Render(strconv.Itoa(a)) + t.faintText("/"+strconv.Itoa(b))
	}
	parts := []string{
		frac(runningApps, totalApps) + " " + t.mutedText("apps running"),
		frac(online, len(m.servers)) + " " + t.mutedText("servers online"),
	}
	return strings.Join(parts, t.faintText("  ·  "))
}

// splitBody is the borderless master-detail split, with an optional KPI
// strip when the terminal is tall enough.
func (m *model) splitBody(t theme, cw, rows int) []string {
	var out []string
	if rows >= 12 {
		if kpi := m.kpiLine(t); kpi != "" {
			out = append(out, kpi, "")
			rows -= 2
		}
	}
	if cw < 68 {
		list := scrolled(m.listLines(t, cw), rows)
		for i := range rows {
			line := ""
			if i < len(list) {
				line = fit(list[i], cw)
			}
			out = append(out, line)
		}
		return out
	}
	leftW := min(max(cw*40/100, 26), 44)
	sep := " " + t.vbar() + "  "
	rightW := max(cw-leftW-3, 16)

	list := scrolled(m.listLines(t, leftW), rows)
	side := m.sidePane(t, rightW)

	for i := range rows {
		l, r := "", ""
		if i < len(list) {
			l = list[i]
		}
		if i < len(side) {
			r = side[i]
		}
		out = append(out, pad(fit(l, leftW), leftW)+sep+fit(r, rightW))
	}
	return out
}

// listRow is one row of a list: what it shows and whether it is selected.
type listRow struct {
	text     string
	selected bool
}

// listLines are the rows of the open tab's list.
func (m *model) listLines(t theme, width int) []listRow {
	if m.tab == serversTab {
		return m.serverRows(t, width)
	}
	nameWidth := 0
	for _, key := range m.apps() {
		nameWidth = max(nameWidth, lipgloss.Width(key.app))
	}
	nameWidth = min(nameWidth, max(width-18, 8))
	var rows []listRow
	for _, server := range m.servers {
		head := lipgloss.NewStyle().Foreground(t.muted).Bold(true).Render(server.name)
		switch {
		case !server.answered:
			head += "  " + style.Warning.Render(m.spinner())
		case server.err != nil:
			head += "  " + style.Danger.Render(style.SymbolFailed+" unreachable")
		}
		if len(rows) > 0 {
			rows = append(rows, listRow{})
		}
		rows = append(rows, listRow{text: head})
		if server.answered && server.err == nil && len(server.status.Apps) == 0 {
			rows = append(rows, listRow{text: "  " + t.faintText("no apps yet")})
		}
		for _, app := range server.status.Apps {
			if server.err != nil {
				break
			}
			key := appKey{server.name, app.Name}
			name := pad(fit(app.Name, nameWidth), nameWidth)
			state := appState(app) + "  " + t.faintText(releaseName(app.Release))
			switch {
			case m.action != nil && m.action.key == key:
				state = style.Warning.Render(m.spinner() + " " + m.action.verb)
			case m.tab == backupsTab:
				state = m.backupChip(t, key)
			}
			rows = append(rows, m.row(t, key == m.selected, name+"  "+state, width))
		}
	}
	return rows
}

// serverRows are the rows of the servers tab.
func (m *model) serverRows(t theme, width int) []listRow {
	nameWidth := 0
	for _, server := range m.servers {
		nameWidth = max(nameWidth, lipgloss.Width(server.name))
	}
	nameWidth = min(nameWidth, max(width-20, 8))
	var rows []listRow
	for _, server := range m.servers {
		state := style.Badge(style.StatusLive, "online") + "  " + t.mutedText(count(len(server.status.Apps), "app"))
		switch {
		case !server.answered:
			state = style.Warning.Render(m.spinner() + " asking")
		case server.err != nil:
			state = style.Badge(style.StatusFailed, "unreachable")
		case len(m.needs(server)) > 0:
			state = style.Warning.Render("! needs you") + "  " + t.mutedText(count(len(server.status.Apps), "app"))
		}
		rows = append(rows, m.row(t, server.name == m.selectedServer, pad(fit(server.name, nameWidth), nameWidth)+"  "+state, width))
	}
	return rows
}

// row is one list item. The selected row gets a full-width subtle band
// and a crisp left bar.
func (m *model) row(t theme, selected bool, text string, width int) listRow {
	if !selected {
		return listRow{text: "  " + text}
	}
	line := fit(style.SymbolSelected+" "+text, width)
	band := lipgloss.NewStyle().Background(t.selBg).Bold(true).Width(width).Render(line)
	return listRow{text: band, selected: true}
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
func (m *model) sidePane(t theme, width int) []string {
	if m.tab == serversTab {
		return m.serverFacts(t, width)
	}
	app, ok := m.appStatus(m.selected)
	if !ok {
		return m.emptyLines(t, width)
	}
	if m.tab == backupsTab {
		return m.backupFacts(t, m.selected, width)
	}
	known := m.facts[m.selected]
	lines := []string{
		style.Bold.Render(app.Name) + "   " + appState(app) + "  " + t.mutedText(releaseName(app.Release)+m.deployedAgo(known)),
		t.rule(width),
	}
	switch {
	case app.Stopped:
		lines = append(lines, "")
		lines = append(lines, wrapStyled(app.Name+" is stopped. Start it with "+build.Name+" start "+app.Name, width, lipgloss.NewStyle().Foreground(t.muted))...)
	case !app.Running:
		lines = append(lines, "")
		lines = append(lines, wrapPrefixed(style.Danger.Render(style.SymbolFailed+" "), "  ", app.Name+" crashed. Its logs say why: press enter", width, lipgloss.NewStyle())...)
	}
	lines = append(lines, "", fact(t, "Server", m.selected.server))
	addresses := app.Addresses
	if len(addresses) == 0 {
		lines = append(lines, fact(t, "Domain", t.mutedText("none yet")))
		lines = append(lines, fact(t, "", style.Accent.Render(build.Name+" domains add "+app.Name+" <domain>")))
	} else {
		for index, address := range addresses {
			label := "Domain"
			if index > 0 {
				label = ""
			}
			lines = append(lines, fact(t, label, address))
		}
	}
	if app.Password {
		lines = append(lines, fact(t, "Password", "on"))
	}
	lines = append(lines, fact(t, "Deploys", m.releasesLine(t, known)))
	switch {
	case known == nil || !known.loaded:
		lines = append(lines, fact(t, "Backups", style.Warning.Render(m.spinner())+" "+t.mutedText("asking")))
	case known.err != "":
		lines = append(lines, fact(t, "Backups", failed(known.err)))
	case len(known.backups) == 0:
		lines = append(lines, fact(t, "Backups", t.mutedText("no database to copy")))
	default:
		for index, database := range known.backups {
			label := "Backups"
			if index > 0 {
				label = ""
			}
			state := backupState(t, database, time.Now())
			one := database.Database + "  " + state
			if lipgloss.Width(one) <= max(width-10, 12) {
				lines = append(lines, fact(t, label, one))
			} else {
				lines = append(lines, fact(t, label, database.Database), fact(t, "", state))
			}
		}
	}
	server, _ := m.serverNamed(m.selected.server)
	return append(lines, needSection(t, serverNeeds(server), width)...)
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
func (m *model) releasesLine(t theme, known *facts) string {
	switch {
	case known == nil || !known.loaded:
		return style.Warning.Render(m.spinner()) + " " + t.mutedText("asking")
	case known.err != "":
		return failed(known.err)
	}
	older := 0
	for _, release := range known.releases {
		if !release.Live {
			older++
		}
	}
	if older == 0 {
		return t.mutedText("only this one")
	}
	return fmt.Sprintf("%d older", older) + t.mutedText(" · b rollback")
}

// emptyLines are the side before there is any app: how to deploy one.
func (m *model) emptyLines(t theme, width int) []string {
	for _, server := range m.servers {
		if !server.answered {
			return []string{style.Warning.Render(m.spinner()) + " Asking your servers what runs there."}
		}
	}
	server := "<server>"
	if len(m.servers) > 0 {
		server = m.servers[0].name
	}
	return []string{
		style.Bold.Render("No apps yet."),
		t.rule(width),
		"",
		t.mutedText("Deploy one from its folder:"),
		"",
		"  " + style.Accent.Render(build.Name+" deploy "+server),
	}
}

// serverFacts are the facts of the selected server.
func (m *model) serverFacts(t theme, width int) []string {
	server, ok := m.serverNamed(m.selectedServer)
	switch {
	case !ok:
		return nil
	case !server.answered:
		return []string{style.Bold.Render(server.name), t.rule(width), "", style.Warning.Render(m.spinner()) + " Asking " + server.name + "."}
	case server.err != nil:
		lines := []string{
			style.Bold.Render(server.name) + "   " + style.Badge(style.StatusFailed, "unreachable"),
			t.rule(width),
			"",
		}
		lines = append(lines, wrapStyled(m.cli.Explain(server.err), width, lipgloss.NewStyle())...)
		lines = append(lines, "", t.mutedText("Check that this works: ")+style.Accent.Render("ssh "+server.name))
		return lines
	}
	status := server.status
	running := 0
	for _, app := range status.Apps {
		if app.Running {
			running++
		}
	}
	apps := count(len(status.Apps), "app")
	if len(status.Apps) > 0 {
		apps += t.mutedText(fmt.Sprintf(", %d running", running))
	}
	version := t.mutedText(build.Name + " " + status.Version)
	outdated := build.NewerVersion(m.cli.Latest, status.Version)
	if outdated {
		version = style.Warning.Render(build.Name + " " + status.Version + " · outdated")
	}
	lines := []string{
		style.Bold.Render(server.name) + "   " + style.Badge(style.StatusLive, "online") + "  " + version,
		t.rule(width),
		"",
		fact(t, "Apps", apps),
	}
	if outdated {
		lines = append(lines, fact(t, "Newest", m.cli.Latest))
		// `moin update <server>` puts this CLI's version there, so an
		// older CLI goes first.
		if build.NewerVersion(m.cli.Latest, build.Version) {
			lines = append(lines, fact(t, "", style.Accent.Render(build.Name+" update")))
		}
		lines = append(lines, fact(t, "", style.Accent.Render(build.Name+" update "+server.name)))
	}
	if len(status.Watchers) == 0 {
		lines = append(lines,
			fact(t, "Watchers", style.Warning.Render("none · nobody notices when it is gone")),
			fact(t, "", style.Accent.Render(build.Name+" watcher connect "+server.name)))
	}
	for index, watcher := range status.Watchers {
		label := "Watchers"
		if index > 0 {
			label = ""
		}
		lines = append(lines, fact(t, label, watcher))
	}
	if status.PublicSSH {
		lines = append(lines,
			fact(t, "SSH", style.Danger.Render("port 22 is open to the internet")),
			fact(t, "", style.Accent.Render(build.Name+" secure "+server.name)))
	} else {
		lines = append(lines, fact(t, "SSH", style.Success.Render(style.SymbolDone)+" only over Tailscale"))
	}
	knocks := t.mutedText("none today")
	if status.KnocksToday > 0 {
		knocks = human.Knocks(status.KnocksToday)
	}
	lines = append(lines, fact(t, "Knocks", knocks))
	return append(lines, needSection(t, status.Needs, width)...)
}

// backupFacts are the backups of an app: each database with its check
// and its copies (bucket and moin cloud).
func (m *model) backupFacts(t theme, key appKey, width int) []string {
	known := m.facts[key]
	head := []string{
		style.Bold.Render(key.app) + "   " + t.mutedText("backups on "+key.server),
		t.rule(width),
		"",
	}
	switch {
	case known == nil || !known.loaded:
		return append(head, style.Warning.Render(m.spinner())+" Asking "+key.server+" for the copies of "+key.app+".")
	case known.err != "":
		return append(head, wrapPrefixed(style.Danger.Render(style.SymbolFailed+" "), "  ", known.err, width, lipgloss.NewStyle())...)
	case len(known.backups) == 0:
		msg := key.app + " has no database " + build.Name + " can copy: no SQLite file on a volume, no Postgres, MySQL, MariaDB, MongoDB, ClickHouse or Redis service."
		return append(head, wrapStyled(msg, width, lipgloss.NewStyle().Foreground(t.muted))...)
	}
	now := time.Now()
	lines := head
	for i, database := range known.backups {
		if i > 0 {
			lines = append(lines, "")
		}
		title := style.Bold.Render(database.Database)
		if database.Kind != "" {
			title += "  " + t.faintText(database.Kind)
		}
		lines = append(lines, title)
		lines = append(lines, checkStateLines(t, database, now, width)...)
		if database.Error != "" {
			lines = append(lines, wrapPrefixed(style.Danger.Render(style.SymbolFailed+" "), "  ", database.Error, width, lipgloss.NewStyle())...)
		}
		if database.CloudError != "" {
			lines = append(lines, wrapPrefixed(style.Warning.Render("! "), "  ", "moin cloud: "+database.CloudError, width, lipgloss.NewStyle())...)
		}
		switch {
		case len(database.Copies) == 0 && database.CopiedAt != nil:
			lines = append(lines, wrapStyled("Last copy "+human.Ago(*database.CopiedAt, now)+" (at a watcher). Sign in with "+build.Name+" watcher connect "+key.server+" to list them here.", width, lipgloss.NewStyle().Foreground(t.muted))...)
			continue
		case len(database.Copies) == 0:
			lines = append(lines, style.Warning.Render("! no copy yet")+t.mutedText(" · c takes one now"))
			continue
		}
		lines = append(lines, "")
		idW := 24
		if width < 64 {
			idW = 18
		}
		for index, copy := range database.Copies {
			if index == 6 {
				lines = append(lines, t.mutedText(fmt.Sprintf("  and %d older · enter to restore", len(database.Copies)-6)))
				break
			}
			var meta []string
			if copy.Size > 0 {
				meta = append(meta, t.mutedText(human.Size(float64(copy.Size))))
			}
			if copy.Where != "" {
				meta = append(meta, t.faintText(copy.Where))
			}
			if copy.ID == database.CheckedCopy && database.CheckError == "" {
				meta = append(meta, style.Success.Render(style.SymbolDone+" checked"))
			}
			row := "  " + pad(fit(copy.ID, idW), idW) + "  " + pad(human.Ago(copy.At, now), 8) + "  " + strings.Join(meta, "  ")
			lines = append(lines, fit(row, width))
		}
		for _, undo := range database.Undos {
			row := "  " + pad(fit("undo-"+undo.ID, idW), idW) + "  " + pad(human.Ago(undo.At, now), 8) + "  " + t.mutedText("before a restore")
			lines = append(lines, fit(row, width))
		}
	}
	return lines
}

// backupChip is how the backups of an app are, in a few words for the
// list.
func (m *model) backupChip(t theme, key appKey) string {
	known := m.facts[key]
	switch {
	case known == nil || !known.loaded:
		return style.Warning.Render(m.spinner())
	case known.err != "":
		return style.Badge(style.StatusFailed, "unknown")
	case len(known.backups) == 0:
		return t.faintText("no database")
	}
	worst := ""
	for _, database := range known.backups {
		state := backupState(t, database, time.Now())
		if worst == "" || strings.Contains(state, style.SymbolFailed) || (strings.Contains(state, "!") && !strings.Contains(worst, style.SymbolFailed)) {
			worst = state
		}
	}
	return worst
}

// backupState is how one database is backed up, in a few words.
func backupState(t theme, database protocol.DatabaseBackup, now time.Time) string {
	switch {
	case database.Error != "":
		return style.Badge(style.StatusFailed, "backup failed")
	case database.CheckError != "":
		return style.Badge(style.StatusFailed, "check failed")
	case len(database.Copies) == 0 && database.CopiedAt == nil:
		return style.Warning.Render("! no copy yet")
	case database.CheckedAt == nil && len(database.Copies) > 0:
		return t.mutedText(fmt.Sprintf("%s, newest %s", count(len(database.Copies), "copy"), human.Ago(database.Copies[0].At, now)))
	case database.CheckedAt == nil:
		return t.mutedText("copied " + human.Ago(*database.CopiedAt, now))
	case len(database.Copies) == 0:
		return style.Success.Render(style.SymbolDone + " checked " + human.Ago(*database.CheckedAt, now))
	}
	return style.Success.Render(style.SymbolDone+" checked "+human.Ago(*database.CheckedAt, now)) + t.mutedText(" · "+count(len(database.Copies), "copy"))
}

// checkStateLines says how the last daily restore check went, wrapped to width.
func checkStateLines(t theme, database protocol.DatabaseBackup, now time.Time, width int) []string {
	switch {
	case database.CheckedAt == nil:
		return wrapStyled("No check yet. Once a day the newest copy is restored and read.", width, lipgloss.NewStyle().Foreground(t.muted))
	case database.CheckError != "":
		return wrapPrefixed(style.Danger.Render(style.SymbolFailed+" "), "  ", "Checked "+human.Ago(*database.CheckedAt, now)+": "+database.CheckError, width, lipgloss.NewStyle())
	}
	return wrapPrefixed(style.Success.Render(style.SymbolDone+" "), "  ", "Checked "+human.Ago(*database.CheckedAt, now)+": restored and read fine", width, lipgloss.NewStyle())
}

// serverNeeds are what on a server needs you, each with the command
// that settles it: what the server says, and port 22 open to the
// internet.
func serverNeeds(server server) []daemon.Need {
	needs := slices.Clone(server.status.Needs)
	if server.status.PublicSSH {
		needs = append(needs, daemon.Need{Text: server.name + ": port 22 is open to the internet.", Command: build.Name + " secure " + server.name})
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
			out = append(out, daemon.Need{Text: app.Name + " crashed.", Command: build.Name + " logs " + app.Name})
		}
	}
	return out
}

// needSection draws the "Needs you" block at the bottom of a detail pane,
// cleanly wrapped with hanging indents so nothing is ever cut off.
func needSection(t theme, needs []daemon.Need, width int) []string {
	if len(needs) == 0 {
		return nil
	}
	lines := []string{"", t.rule(width), style.Warning.Bold(true).Render("Needs you")}
	for _, need := range needs {
		lines = append(lines, "")
		if need.Soft {
			lines = append(lines, wrapStyled(need.Text, width, lipgloss.NewStyle().Foreground(t.muted))...)
		} else {
			lines = append(lines, wrapPrefixed(style.Warning.Render("! "), "  ", need.Text, width, lipgloss.NewStyle())...)
		}
		if need.Command != "" {
			lines = append(lines, wrapPrefixed("  "+t.faintText(style.SymbolStep+" "), "    ", need.Command, width, style.Accent)...)
		}
	}
	return lines
}

// logsView is the borderless full-width live log view of the open app.
func (m *model) logsView(t theme, cw, rows int) []string {
	app := m.app
	state := style.Success.Render(style.SymbolLive) + " " + t.mutedText("following")
	if app.logsEnded != "" {
		state = t.mutedText(app.logsEnded)
	}
	left := style.Bold.Render(app.key.app) + t.mutedText(" on "+app.key.server+" · logs")
	gap := cw - lipgloss.Width(left) - lipgloss.Width(state)
	titleLine := left
	if gap >= 2 {
		titleLine += strings.Repeat(" ", gap) + state
	}
	lines := []string{titleLine, t.rule(cw)}
	logRoom := max(rows-2, 1)
	logs := app.logs[max(len(app.logs)-logRoom, 0):]
	if len(logs) == 0 && app.logsEnded == "" {
		lines = append(lines, style.Warning.Render(m.spinner())+" "+t.mutedText("waiting for the first line"))
	}
	for _, line := range logs {
		lines = append(lines, fit(style.AppLog(line), cw))
	}
	return lines
}

// overlay is the question, the picker or the help, floating in a crisp
// rounded modal over the body, or "" when none is open.
func (m *model) overlay(t theme) string {
	width := min(m.width-4, 72)
	if width < 20 {
		return ""
	}
	inner := width - 4
	switch {
	case m.question != nil:
		lines := wrap(m.question.text, inner)
		lines = append(lines, "", style.Bold.Render("y")+" "+t.mutedText("yes")+"    "+style.Bold.Render("n")+" "+t.mutedText("or")+" "+style.Bold.Render("esc")+" "+t.mutedText("no"))
		return modal(t, m.question.title, lines, width)
	case m.picker != nil:
		return m.pickerModal(t, width)
	case m.help:
		return modal(t, "Keys", helpLines(t), width)
	}
	return ""
}

// pickerModal is a picker in a floating modal, the picked row highlighted.
func (m *model) pickerModal(t theme, width int) string {
	p := m.picker
	inner := width - 4
	nameWidth := 0
	for _, row := range p.rows {
		nameWidth = max(nameWidth, lipgloss.Width(row.name))
	}
	nameWidth = min(nameWidth, max(inner-20, 10))
	room := min(len(p.rows), max(m.height-12, 3))
	first := max(p.cursor-room+1, 0)
	lines := make([]string, 0, room)
	for index, row := range p.rows[first : first+room] {
		text := pad(fit(row.name, nameWidth), nameWidth) + "  " + pad(row.when, 10) + "  " + row.note
		lines = append(lines, m.row(t, first+index == p.cursor, text, inner).text)
	}
	return modal(t, p.title, lines, width)
}

// modal renders lines inside a clean rounded floating card.
func modal(t theme, title string, lines []string, width int) string {
	inner := max(width-4, 1)
	content := make([]string, 0, len(lines)+2)
	content = append(content, style.Bold.Render(fit(title, inner)), t.rule(inner))
	for _, line := range lines {
		content = append(content, fit(line, inner))
	}
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(t.modalBorder).
		Padding(0, 1).
		Width(width).
		Render(strings.Join(content, "\n"))
}

// statusLine is what runs now, or the last result.
func (m *model) statusLine() string {
	if m.action == nil {
		return m.message
	}
	t := m.theme()
	text := style.Warning.Render(m.spinner()) + " " + m.action.what
	if m.action.step != "" {
		text += t.mutedText(" · " + m.action.step)
	}
	if took := time.Since(m.action.since); took >= time.Second {
		text += t.mutedText(" · " + human.Duration(took))
	}
	return text
}

// keys are the keys that work now: the key bold, what it does muted,
// dropping trailing pairs that would clip on a narrow terminal.
func (m *model) keys(t theme, width int) string {
	var pairs []string
	switch {
	case m.question != nil:
		pairs = []string{"y", "yes", "n", "no"}
	case m.picker != nil:
		pairs = []string{"↑↓", "select", "enter", "pick", "esc", "cancel"}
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
	sep := t.faintText(" · ")
	sepW := lipgloss.Width(sep)
	out := ""
	for index := 0; index < len(pairs); index += 2 {
		part := style.Bold.Render(pairs[index]) + " " + t.mutedText(pairs[index+1])
		if out == "" {
			out = part
			continue
		}
		if lipgloss.Width(out)+sepW+lipgloss.Width(part) > width {
			break
		}
		out += sep + part
	}
	return out
}

// helpLines say what each key does.
func helpLines(t theme) []string {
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
	lines := make([]string, 0, len(keys)+5)
	for _, key := range keys {
		lines = append(lines, style.Bold.Render(pad(key[0], 17))+t.mutedText(key[1]))
	}
	return append(lines, "",
		t.mutedText("Each step that changes a server asks first."),
		t.mutedText("Every server is asked again every "+human.Duration(refreshEvery)+"."),
		t.mutedText("Deploy from the app's folder: ")+style.Accent.Render(build.Name+" deploy"),
		t.mutedText("Everything else: ")+style.Accent.Render(build.Name+" help"))
}

// fact is one fact of the side: a muted label in a column, the value.
func fact(t theme, label, value string) string {
	return t.mutedText(pad(label, 10)) + value
}

// wrap breaks plain text into lines of at most width cells, at spaces.
func wrap(text string, width int) []string {
	if width <= 0 {
		return []string{text}
	}
	raw := strings.Split(lipgloss.NewStyle().Width(width).Render(text), "\n")
	for i := range raw {
		raw[i] = strings.TrimRight(raw[i], " ")
	}
	return raw
}

// wrapStyled wraps plain text to width and styles each line separately.
func wrapStyled(text string, width int, s lipgloss.Style) []string {
	lines := wrap(text, width)
	for i, line := range lines {
		lines[i] = s.Render(line)
	}
	return lines
}

// wrapPrefixed wraps text with prefix on line 1 and indent on every
// continuation line, applying s to the text portion of each line.
func wrapPrefixed(prefix, indent, text string, width int, s lipgloss.Style) []string {
	leadW := max(lipgloss.Width(prefix), lipgloss.Width(indent))
	inner := max(width-leadW, 12)
	wrapped := wrap(text, inner)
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
	return style.Spinner[m.frame%len(style.Spinner)]
}

// count is a number and its noun, like "1 server" or "3 apps".
func count(n int, noun string) string {
	if n != 1 {
		noun += "s"
		if strings.HasSuffix(noun, "ys") {
			noun = strings.TrimSuffix(noun, "ys") + "ies"
		}
	}
	return strconv.Itoa(n) + " " + noun
}

// appState is how an app runs, as in the CLI's table.
func appState(app daemon.AppStatus) string {
	switch {
	case app.Running:
		return style.Badge(style.StatusLive, "running")
	case app.Stopped:
		return style.Badge(style.StatusIdle, "stopped")
	}
	return style.Badge(style.StatusFailed, "crashed")
}

// pad fills text with spaces to width cells.
func pad(text string, width int) string {
	return text + strings.Repeat(" ", max(width-lipgloss.Width(text), 0))
}

// fit cuts a line to width cells, so it never wraps.
func fit(line string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(line) <= width {
		return line
	}
	return lipgloss.NewStyle().MaxWidth(width).Render(line)
}

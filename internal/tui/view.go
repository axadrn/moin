package tui

import (
	"fmt"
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
	"github.com/charmbracelet/x/ansi"
)

func rule(width int) string {
	return lipgloss.NewStyle().Foreground(terminal.Line).Render(strings.Repeat("─", max(width, 0)))
}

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

	head := []string{
		padSide + m.header(cw),
		padSide + rule(cw),
	}
	foot := append([]string{rule(cw), m.statusLine()}, m.keys(cw)...)
	bodyRows := max(m.height-2-len(foot), 3)

	var body []string
	if m.shown() {
		body = m.outputView(padSide, cw, bodyRows)
	} else {
		for _, line := range m.splitBody(cw, bodyRows) {
			body = append(body, padSide+line)
		}
	}
	for len(body) < bodyRows {
		body = append(body, "")
	}
	body = body[:bodyRows]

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
	lines = lines[:2+bodyRows]
	for _, line := range foot {
		lines = append(lines, padSide+line)
	}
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

func (m *model) header(width int) string {
	return terminal.Spread(terminal.Mark.Render(build.Name)+"   "+m.tabs(), m.summary(), width)
}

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
		return terminal.Badge(terminal.StatusFailed, human.Counted(down, "server", "servers")+" unreachable")
	case needs == 1:
		return terminal.Badge(terminal.StatusWarn, "1 thing needs you")
	case needs > 1:
		return terminal.Badge(terminal.StatusWarn, strconv.Itoa(needs)+" things need you")
	case asking > 0:
		return terminal.Busy(m.frame, "asking "+human.Counted(asking, "server", "servers"))
	}
	return terminal.Badge(terminal.StatusOK, "all good")
}

func (m *model) tabs() string {
	counts := []int{len(m.apps()), len(m.servers), len(m.apps())}
	parts := make([]string, 0, len(tabNames))
	for index, name := range tabNames {
		number := terminal.Dim.Render(" " + strconv.Itoa(counts[index]))
		if tab(index) == m.tab {
			parts = append(parts, lipgloss.NewStyle().Bold(true).Underline(true).Render(name)+terminal.Muted.Render(" "+strconv.Itoa(counts[index])))
			continue
		}
		parts = append(parts, terminal.Muted.Render(name)+number)
	}
	return strings.Join(parts, "   ")
}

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

type listRow struct {
	text     string
	selected bool
}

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
	change := m.changeRun()
	for _, server := range m.servers {
		head := terminal.Muted.Bold(true).Render(server.name)
		switch {
		case !server.answered:
			head += "  " + terminal.Spinner(m.frame)
		case server.err != nil:
			head += "  " + terminal.Badge(terminal.StatusFailed, m.cli.Unreachable(server.err))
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
			case change != nil && change.job.flags["app"] == key.app && change.job.flags["server"] == key.server && len(change.pending) > 0:
				state = terminal.Badge(terminal.StatusWarn, "waits for you")
			case change != nil && change.job.flags["app"] == key.app && change.job.flags["server"] == key.server:
				state = terminal.Busy(m.frame, change.job.command.Words[len(change.job.command.Words)-1])
			case m.tab == backupsTab:
				state = m.backupChip(key)
			}
			rows = append(rows, m.row(key == m.selected, name+"  "+state, width))
		}
	}
	return rows
}

func (m *model) serverRows(width int) []listRow {
	nameWidth := 0
	for _, server := range m.servers {
		nameWidth = max(nameWidth, lipgloss.Width(server.name))
	}
	nameWidth = min(nameWidth, max(width-20, 8))
	var rows []listRow
	for _, server := range m.servers {
		state := terminal.Badge(terminal.StatusLive, "online") + "  " + terminal.Muted.Render(human.Counted(len(server.status.Apps), "app", "apps"))
		switch {
		case !server.answered:
			state = terminal.Busy(m.frame, "asking")
		case server.err != nil:
			state = terminal.Badge(terminal.StatusFailed, m.cli.Unreachable(server.err))
		case len(m.needs(server)) > 0:
			state = terminal.Badge(terminal.StatusWarn, "needs you") + "  " + terminal.Muted.Render(human.Counted(len(server.status.Apps), "app", "apps"))
		}
		rows = append(rows, m.row(server.name == m.selectedServer, terminal.Pad(terminal.Fit(server.name, nameWidth), nameWidth)+"  "+state, width))
	}
	return rows
}

func (m *model) row(selected bool, text string, width int) listRow {
	return listRow{text: terminal.Fit(terminal.Row(text, selected), width), selected: selected}
}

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

func (m *model) sideTitle() string {
	if m.tab == serversTab {
		return m.selectedServer
	}
	if _, ok := m.appStatus(m.selected); ok {
		return m.selected.app
	}
	return build.Name
}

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
		lines = append(lines, terminal.Wrap(terminal.Muted.Render(app.Name+" is stopped. Start it with ctrl+k, app start"), width)...)
	case !app.Running:
		lines = append(lines, "")
		lines = append(lines, terminal.Hang(terminal.Failed(""), app.Name+" crashed. Its logs say why: press enter", width)...)
	}
	lines = append(lines, "", fact("Server", m.selected.server))
	addresses := app.Addresses
	if len(addresses) == 0 {
		lines = append(lines, fact("Domain", terminal.Muted.Render("none yet")))
		lines = append(lines, fact("", terminal.Accent.Render(build.Name+" domain add <domain> --app "+app.Name+" --server "+m.selected.server)))
	} else {
		for index, address := range addresses {
			label := "Domain"
			if index > 0 {
				label = ""
			}
			lines = append(lines, fact(label, lipgloss.NewStyle().Hyperlink(address).Render(address)))
		}
	}
	if app.Password {
		lines = append(lines, fact("Password", "on"))
	}
	lines = append(lines, fact("Deploys", m.releasesLine(known)))
	switch {
	case known == nil || !known.loaded:
		lines = append(lines, fact("Backups", terminal.Busy(m.frame, "asking")))
	case known.err != "":
		lines = append(lines, fact("Backups", terminal.Failed(known.err)))
	case len(known.backups) == 0:
		lines = append(lines, fact("Backups", terminal.Muted.Render("no database to back up")))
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
	return append(lines, needSection(server.status.AllNeeds(server.name), width)...)
}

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

func (m *model) releasesLine(known *facts) string {
	switch {
	case known == nil || !known.loaded:
		return terminal.Busy(m.frame, "asking")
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

func (m *model) emptyLines(width int) []string {
	for _, server := range m.servers {
		if !server.answered {
			return []string{terminal.Spinner(m.frame) + " Asking your servers what runs there."}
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
		"  " + terminal.Accent.Render(build.Name+" app deploy --app my-app --server "+server),
	}
}

func (m *model) serverFacts(width int) []string {
	server, ok := m.serverNamed(m.selectedServer)
	switch {
	case !ok:
		return nil
	case !server.answered:
		return []string{terminal.Bold.Render(server.name), rule(width), "", terminal.Spinner(m.frame) + " Asking " + server.name + "."}
	case server.err != nil:
		lines := []string{
			terminal.Bold.Render(server.name) + "   " + terminal.Badge(terminal.StatusFailed, m.cli.Unreachable(server.err)),
			rule(width),
			"",
		}
		return append(lines, terminal.Wrap(m.cli.Explain(server.err), width)...)
	}
	status := server.status
	running := 0
	for _, app := range status.Apps {
		if app.Running {
			running++
		}
	}
	apps := human.Counted(len(status.Apps), "app", "apps")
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
		lines = append(lines,
			fact("Outdated", terminal.Muted.Render("newest "+m.cli.Latest)),
			fact("", terminal.Accent.Render(build.Name+" update")))
	}
	if status.Cloud {
		lines = append(lines, fact("Cloud", build.Name+" cloud"))
	} else {
		lines = append(lines,
			fact("Cloud", terminal.Warning.Render(daemon.NoWatcher)),
			fact("", terminal.Accent.Render(build.Name+" cloud connect --server "+server.name)))
	}
	if status.PublicSSH {
		lines = append(lines,
			fact("SSH", terminal.Badge(terminal.StatusFailed, "port 22 is open to the internet")),
			fact("", terminal.Accent.Render(build.Name+" server secure --server "+server.name)))
	} else {
		lines = append(lines, fact("SSH", terminal.Done("only over Tailscale")))
	}
	return append(lines, needSection(status.Needs, width)...)
}

func (m *model) backupFacts(key appKey, width int) []string {
	known := m.facts[key]
	head := []string{
		terminal.Bold.Render(key.app) + "   " + terminal.Muted.Render("backups on "+key.server),
		rule(width),
		"",
	}
	switch {
	case known == nil || !known.loaded:
		return append(head, terminal.Spinner(m.frame)+" Asking "+key.server+" for the backups of "+key.app+".")
	case known.err != "":
		return append(head, terminal.Hang(terminal.Failed(""), known.err, width)...)
	case len(known.backups) == 0:
		msg := key.app + " has no database " + build.Name + " can back up: no SQLite file on a volume, no Postgres, MySQL, MariaDB, MongoDB or ClickHouse service."
		return append(head, terminal.Wrap(terminal.Muted.Render(msg), width)...)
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
			lines = append(lines, terminal.Hang(terminal.Failed(""), database.Error, width)...)
		}
		if database.CloudError != "" {
			lines = append(lines, terminal.Hang(terminal.Warn(""), build.Name+" cloud: "+database.CloudError, width)...)
		}
		switch {
		case len(database.Backups) == 0 && database.BackedUpAt != nil:
			lines = append(lines, terminal.Wrap(terminal.Muted.Render("Last backup "+human.Ago(*database.BackedUpAt, now)+" (at "+build.Name+" cloud). Sign in with "+build.Name+" cloud connect --server "+key.server+" to list them here."), width)...)
		case len(database.Backups) == 0:
			lines = append(lines, terminal.Badge(terminal.StatusWarn, "no backup yet")+terminal.Muted.Render(" · c takes one now"))
		default:
			lines = append(lines, "")
			var rows [][]string
			for _, backup := range database.Backups[:min(len(database.Backups), 6)] {
				var meta []string
				if backup.Size > 0 {
					meta = append(meta, terminal.Muted.Render(human.Size(float64(backup.Size))))
				}
				if backup.Where != "" {
					meta = append(meta, terminal.Dim.Render(backup.Where))
				}
				if backup.ID == database.CheckedBackup && database.CheckError == "" {
					meta = append(meta, terminal.Badge(terminal.StatusOK, "checked"))
				}
				rows = append(rows, []string{"  " + backup.ID, human.Ago(backup.At, now), strings.Join(meta, "  ")})
			}
			for _, undo := range database.Undos {
				rows = append(rows, []string{"  undo-" + undo.ID, human.Ago(undo.At, now), terminal.Muted.Render("before a restore")})
			}
			lines = append(lines, strings.Split(terminal.Table(nil, rows, width), "\n")...)
			if older := len(database.Backups) - 6; older > 0 {
				lines = append(lines, terminal.Note(fmt.Sprintf("and %d older · enter to restore", older)))
			}
		}
		if len(database.Checks) > 0 {
			lines = append(lines, "")
			checks := make([][]string, 0, len(database.Checks))
			for _, c := range database.Checks {
				result := terminal.Badge(terminal.StatusOK, "restored")
				if c.Error != "" {
					result = terminal.Badge(terminal.StatusFailed, c.Error)
				}
				checks = append(checks, []string{"  " + human.Ago(c.At, now), c.Backup, result})
			}
			lines = append(lines, strings.Split(terminal.Table([]string{"  CHECKED", "BACKUP", "RESULT"}, checks, width), "\n")...)
		}
	}
	return lines
}

func (m *model) backupChip(key appKey) string {
	known := m.facts[key]
	switch {
	case known == nil || !known.loaded:
		return terminal.Spinner(m.frame)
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

func backupState(database protocol.DatabaseBackup, now time.Time) string {
	switch {
	case database.Error != "":
		return terminal.Badge(terminal.StatusFailed, "backup failed")
	case database.CheckError != "":
		return terminal.Badge(terminal.StatusFailed, "check failed")
	case len(database.Backups) == 0 && database.BackedUpAt == nil:
		return terminal.Badge(terminal.StatusWarn, "no backup yet")
	case database.CheckedAt == nil && len(database.Backups) > 0:
		return terminal.Muted.Render(fmt.Sprintf("%s, newest %s", human.Counted(len(database.Backups), "backup", "backups"), human.Ago(database.Backups[0].At, now)))
	case database.CheckedAt == nil:
		return terminal.Muted.Render("backed up " + human.Ago(*database.BackedUpAt, now))
	case len(database.Backups) == 0:
		return terminal.Badge(terminal.StatusOK, "checked "+human.Ago(*database.CheckedAt, now))
	}
	return terminal.Badge(terminal.StatusOK, "checked "+human.Ago(*database.CheckedAt, now)) + terminal.Muted.Render(" · "+human.Counted(len(database.Backups), "backup", "backups"))
}

func (m *model) checkStateLines(database protocol.DatabaseBackup, now time.Time, width int) []string {
	lines := terminal.Wrap(m.cli.Check(database, now), width)
	for i := 1; i < len(lines); i++ {
		lines[i] = "  " + lines[i]
	}
	return lines
}

func (m *model) needs(server server) []daemon.Need {
	var out []daemon.Need
	for _, need := range server.status.AllNeeds(server.name) {
		if !need.Soft {
			out = append(out, need)
		}
	}
	return out
}

func needSection(needs []daemon.Need, width int) []string {
	if len(needs) == 0 {
		return nil
	}
	lines := []string{"", rule(width), terminal.Warning.Bold(true).Render("Needs you")}
	for _, need := range needs {
		lines = append(lines, "")
		if need.Soft {
			lines = append(lines, terminal.Wrap(terminal.Muted.Render(need.Text), width)...)
		} else {
			lines = append(lines, terminal.Hang(terminal.Warn(""), need.Text, width)...)
		}
		if need.Command != "" {
			lines = append(lines, terminal.Hang("  "+terminal.Dim.Render(terminal.SymbolStep+" "), terminal.Accent.Render(need.Command), width)...)
		}
	}
	return lines
}

func (m *model) outputView(pad string, cw, rows int) []string {
	r := m.run
	state := terminal.Busy(m.frame, "running") + terminal.Took(time.Since(r.since))
	switch {
	case r.ended && r.stopped:
		state = terminal.Badge(terminal.StatusWarn, "stopped watching")
	case r.ended && r.err != nil:
		state = terminal.Badge(terminal.StatusFailed, "failed")
	case r.ended:
		state = terminal.Badge(terminal.StatusOK, "done")
	}
	if r.find != "" && r.found < 0 {
		state = terminal.Warn("No line has " + r.find)
	}
	lines := []string{pad + terminal.Spread(terminal.Accent.Render(r.line), state, cw), pad + rule(cw)}
	room := max(rows-2, 1)
	if r.ended {
		room = max(room-2, 1)
	}
	var body []string
	for index := len(r.lines) - 1 - r.scroll; index >= 0 && len(body) < room; index-- {
		body = append(m.drawn(r.lines[index], index == r.found, pad, cw), body...)
	}
	if len(r.lines) == 0 && !r.ended {
		body = []string{pad + terminal.Spinner(m.frame) + " " + terminal.Muted.Render("waiting for the first line")}
	}
	lines = append(lines, body[max(len(body)-room, 0):]...)
	if r.ended {
		for len(lines) < rows-2 {
			lines = append(lines, "")
		}
		lines = append(lines, "", pad+r.result())
	}
	return lines
}

func (m *model) drawn(line string, found bool, pad string, cw int) []string {
	word := strings.TrimSpace(line)
	if !strings.Contains(word, " ") && len(line) > cw && len(word) <= m.width {
		return []string{word}
	}
	styled := outputLine(line)
	if found {
		styled = terminal.Accent.Reverse(true).Render(ansi.Strip(styled))
	}
	var drawn []string
	for _, wrapped := range terminal.Wrap(styled, cw) {
		drawn = append(drawn, pad+wrapped)
	}
	return drawn
}

func outputLine(line string) string {
	if _, stamp, _ := terminal.SplitAppLog(line); stamp != "" {
		return terminal.AppLog(line)
	}
	symbol, text, _ := strings.Cut(line, " ")
	switch symbol {
	case terminal.SymbolDone:
		return terminal.Done(text)
	case terminal.SymbolFailed:
		return terminal.Failed(text)
	case terminal.SymbolWarn:
		return terminal.Warn(text)
	case terminal.SymbolStep:
		return terminal.Step(text)
	}
	return line
}

func (m *model) overlay() string {
	width := min(m.width-4, 96)
	if width < 20 {
		return ""
	}
	switch {
	case m.asking != nil:
		question, rows, _ := strings.Cut(m.asking.part.View().Content, "\n")
		lines := terminal.Wrap(question, width-4)
		if rows != "" {
			lines = append(lines, strings.Split(rows, "\n")...)
		}
		return modal(m.asking.title, lines, width)
	case m.help:
		return modal("Keys", m.helpLines(), width)
	}
	return ""
}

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

func (m *model) statusLine() string {
	r := m.background
	if r == nil {
		return m.message
	}
	if r.ended {
		return r.result() + terminal.Muted.Render(" · w shows it")
	}
	if len(r.pending) > 0 {
		return terminal.Warn(r.line + " waits for you. Press w")
	}
	line := terminal.Spinner(m.frame) + " " + r.line
	if said := r.lines; len(said) > 0 {
		line += terminal.Muted.Render(" · " + said[len(said)-1])
	}
	return line + terminal.Took(time.Since(r.since))
}

func (m *model) keys(width int) []string {
	switch {
	case m.asking != nil:
		return terminal.KeyLines(width, m.asking.part.Keys()...)
	case m.help:
		return terminal.KeyLines(width, "any key", "closes the help")
	}
	return footer(width, m.keyTables()...)
}

func (m *model) helpLines() []string {
	var rows [][]string
	for _, each := range m.keyTables() {
		rows = append(rows, []string{terminal.Bold.Render(each.name), ""})
		for _, key := range each.keys {
			rows = append(rows, []string{"  " + key.label, terminal.Muted.Render(key.does)})
		}
	}
	lines := strings.Split(terminal.Table(nil, rows, 0), "\n")
	return append(lines, "",
		terminal.Muted.Render("ctrl+k lists every command of "+build.Name+"."),
		terminal.Muted.Render("Each one shows its command line first. Enter runs it."),
		terminal.Muted.Render("Every server is asked again every "+human.Duration(refreshEvery)+"."))
}

func fact(label, value string) string {
	return terminal.Muted.Render(terminal.Pad(label, 10)) + value
}

func appState(app daemon.AppStatus) string {
	return terminal.State(app.State())
}

func releaseName(number int) string {
	return "v" + strconv.Itoa(number)
}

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
	"github.com/axadrn/moin/internal/state"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/charmbracelet/x/ansi"
)

func rule(width int) string {
	return lipgloss.NewStyle().Foreground(terminal.Line).Render(strings.Repeat("─", max(width, 0)))
}

func vbar(focused bool) string {
	color := terminal.Line
	if focused {
		color = terminal.Border
	}
	return lipgloss.NewStyle().Foreground(color).Render("│")
}

func (m *model) View() tea.View {
	m.hits = hitMap{}
	margin := 2
	if m.width < 60 {
		margin = 1
	}
	cw := max(m.width-2*margin, 1)
	padSide := strings.Repeat(" ", margin)

	head := []string{
		"",
		padSide + m.header(cw, margin),
		padSide + rule(cw),
	}
	topRows := len(head)
	foot := append([]string{rule(cw), m.statusLine()}, m.keys(cw)...)
	bodyRows := max(m.height-topRows-len(foot), 3)

	var body []string
	for _, line := range m.splitBody(cw, bodyRows, margin, topRows) {
		body = append(body, padSide+line)
	}
	for len(body) < bodyRows {
		body = append(body, "")
	}
	body = body[:bodyRows]

	screen := strings.Join(append(head, body...), "\n")
	if overlay, meta := m.overlay(bodyRows); overlay != "" {
		ow := lipgloss.Width(overlay)
		oh := lipgloss.Height(overlay)
		x := max((m.width-ow)/2, 0)
		y := topRows + max((bodyRows-oh)/2, 0)
		maxY := topRows + bodyRows
		m.hits.overlayRect = rect{x: x, y: y, w: ow, h: max(min(oh, maxY-y), 0)}
		if meta.pickerCount > 0 {
			for r := range meta.pickerCount {
				py := y + 3 + meta.pickerStartLine + r
				if py >= maxY {
					break
				}
				m.hits.pickerRects = append(m.hits.pickerRects, pickerHit{
					box: rect{x: x + 2, y: py, w: max(ow-4, 1), h: 1},
					row: r,
				})
			}
		}
		if meta.helpDocsLine >= 0 {
			hy := y + 3 + meta.helpDocsLine
			if hy < maxY {
				m.hits.helpDocsRect = rect{x: x + 2, y: hy, w: max(ow-4, 1), h: 1}
			}
		}
		screen = lipgloss.NewCompositor(
			lipgloss.NewLayer(screen),
			lipgloss.NewLayer(overlay).X(x).Y(y).Z(1),
		).Render()
	}

	lines := strings.Split(screen, "\n")
	for len(lines) < topRows+bodyRows {
		lines = append(lines, "")
	}
	lines = lines[:topRows+bodyRows]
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
	view.MouseMode = tea.MouseModeAllMotion
	return view
}

func (m *model) hasOverlay() bool {
	return m.asking != nil || m.help || m.shown()
}

func (m *model) hovering(box rect) bool {
	return !m.hasOverlay() && m.mouseX >= 0 && box.contains(m.mouseX, m.mouseY)
}

func (m *model) header(width, margin int) string {
	prefix := terminal.Mark.Render(build.Name) + "   "
	hovered := -1
	m.recordTabHits(tabNames, margin+lipgloss.Width(prefix), 1, margin+width, func(i int, box rect) {
		m.hits.tabRects = append(m.hits.tabRects, tabHit{box: box, tab: tab(i)})
		if m.hovering(box) {
			hovered = i
		}
	})
	return terminal.Spread(prefix+tabRowHover(tabNames, int(m.tab), hovered), m.summary(), width)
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

func activeTabStyle() lipgloss.Style {
	return lipgloss.NewStyle().Background(terminal.Border).Bold(true).Padding(0, 1)
}

func hoverTabStyle() lipgloss.Style {
	return lipgloss.NewStyle().Background(terminal.Line).Padding(0, 1)
}

func inactiveTabStyle() lipgloss.Style {
	return terminal.Muted.Padding(0, 1)
}

func tabRow(names []string, active int) string {
	return tabRowHover(names, active, -1)
}

func tabRowHover(names []string, active, hovered int) string {
	activeStyle := activeTabStyle()
	hoverStyle := hoverTabStyle()
	inactiveStyle := inactiveTabStyle()
	parts := make([]string, 0, len(names))
	for index, name := range names {
		if index == active {
			parts = append(parts, activeStyle.Render(name))
			continue
		}
		if index == hovered {
			parts = append(parts, hoverStyle.Render(name))
			continue
		}
		parts = append(parts, inactiveStyle.Render(name))
	}
	return strings.Join(parts, " ")
}

func (m *model) recordTabHits(names []string, startX, y, maxX int, emit func(index int, box rect)) {
	x := startX
	for i, name := range names {
		w := lipgloss.Width(name) + 2
		if x >= maxX {
			break
		}
		clipped := min(w, maxX-x)
		if clipped > 0 {
			emit(i, rect{x: x, y: y, w: clipped, h: 1})
		}
		x += w + 1
	}
}

func (m *model) tabs() string {
	return tabRow(tabNames, int(m.tab))
}

func (m *model) recordDetailRowHit(row listRow, x, y, width int) string {
	switch row.target.kind {
	case rowSubTab:
		var names []string
		active := 0
		switch m.tab {
		case appsTab:
			names = appSubTabNames
			active = int(m.appTab)
		case serversTab:
			names = serverSubTabNames
			active = int(m.serverTab)
		}
		hovered := -1
		m.recordTabHits(names, x, y, x+width, func(i int, box rect) {
			m.hits.subTabRects = append(m.hits.subTabRects, subTabHit{box: box, index: i})
			if m.hovering(box) {
				hovered = i
			}
		})
		if hovered >= 0 {
			return terminal.Fit(tabRowHover(names, active, hovered), width)
		}
	case rowBackupFilter:
		tabsW := lipgloss.Width(tabRow(backupFilterNames, m.backupFilter))
		startX := max(x+width-tabsW, x)
		hovered := -1
		m.recordTabHits(backupFilterNames, startX, y, x+width, func(i int, box rect) {
			m.hits.backupFilterRects = append(m.hits.backupFilterRects, backupFilterHit{box: box, index: i})
			if m.hovering(box) {
				hovered = i
			}
		})
		if hovered >= 0 {
			left := terminal.Bold.Render(m.selected.app) + "   " + terminal.Muted.Render("backups on "+m.selected.server)
			return terminal.Spread(left, tabRowHover(backupFilterNames, m.backupFilter, hovered), width)
		}
	case rowAction:
		box := rect{x: x, y: y, w: width, h: 1}
		m.hits.actionRects = append(m.hits.actionRects, actionHit{
			box:       box,
			actionIdx: row.target.actionIdx,
		})
		if !row.selected && m.hovering(box) {
			return terminal.FillRow(row.raw, width, terminal.RowHover)
		}
	}
	return row.text
}

func (m *model) splitBody(cw, rows, margin, topRows int) []string {
	var out []string
	if cw < 68 {
		var visible []listRow
		rendered := make([]string, 0, rows)
		if m.focusDetail {
			m.hits.detailPane = rect{x: margin, y: topRows, w: cw, h: rows}
			visible = scrolledRows(m.sidePane(cw), rows)
			for i, row := range visible {
				rendered = append(rendered, m.recordDetailRowHit(row, margin, topRows+i, cw))
			}
		} else {
			m.hits.masterPane = rect{x: margin, y: topRows, w: cw, h: rows}
			visible = scrolledRows(m.listLines(cw), rows)
			for i, row := range visible {
				text := row.text
				if row.target.kind != rowNone {
					box := rect{x: margin, y: topRows + i, w: cw, h: 1}
					m.hits.masterRects = append(m.hits.masterRects, masterHit{
						box:    box,
						target: row.target,
					})
					if !row.selected && m.hovering(box) {
						text = terminal.FillRow(row.raw, cw, terminal.RowHover)
					}
				}
				rendered = append(rendered, text)
			}
		}
		for i := range rows {
			line := ""
			if i < len(rendered) {
				line = terminal.Fit(rendered[i], cw)
			}
			out = append(out, line)
		}
		return out
	}
	leftW := min(max(cw*36/100, 24), 40)
	sep := " " + vbar(m.focusDetail) + "  "
	rightW := max(cw-leftW-4, 16)
	rightX := margin + leftW + lipgloss.Width(sep)

	m.hits.masterPane = rect{x: margin, y: topRows, w: leftW, h: rows}
	m.hits.detailPane = rect{x: rightX, y: topRows, w: rightW, h: rows}

	list := scrolledRows(m.listLines(leftW), rows)
	side := scrolledRows(m.sidePane(rightW), rows)

	leftLines := make([]string, len(list))
	for i, row := range list {
		text := row.text
		if row.target.kind != rowNone {
			box := rect{x: margin, y: topRows + i, w: leftW, h: 1}
			m.hits.masterRects = append(m.hits.masterRects, masterHit{
				box:    box,
				target: row.target,
			})
			if !row.selected && m.hovering(box) {
				text = terminal.FillRow(row.raw, leftW, terminal.RowHover)
			}
		}
		leftLines[i] = text
	}
	rightLines := make([]string, len(side))
	for i, row := range side {
		rightLines[i] = m.recordDetailRowHit(row, rightX, topRows+i, rightW)
	}

	for i := range rows {
		l, r := "", ""
		if i < len(leftLines) {
			l = leftLines[i]
		}
		if i < len(rightLines) {
			r = rightLines[i]
		}
		out = append(out, terminal.Pad(terminal.Fit(l, leftW), leftW)+sep+terminal.Fit(r, rightW))
	}
	return out
}

type listRow struct {
	text     string
	raw      string
	selected bool
	target   rowTarget
}

func (m *model) filterBarRows(width int) []listRow {
	if !m.filtering && m.filter == "" {
		return nil
	}
	var text string
	if m.filtering {
		cursor := terminal.Mark.UnsetPadding().Render(" ")
		text = terminal.Accent.Render("/") + " " + m.filter + cursor
	} else {
		text = terminal.Muted.Render("/ "+m.filter) + "  " + terminal.Dim.Render("esc clears")
	}
	return []listRow{{text: terminal.Fit(text, width)}, {text: rule(width)}}
}

func (m *model) listLines(width int) []listRow {
	prefix := m.filterBarRows(width)
	switch m.tab {
	case serversTab:
		return append(prefix, m.serverRows(width)...)
	case catalogTab:
		return append(prefix, m.catalogRows(width)...)
	case cloudTab:
		return append(prefix, m.cloudRows(width)...)
	}
	nameWidth := 0
	for _, key := range m.apps() {
		nameWidth = max(nameWidth, lipgloss.Width(key.app))
	}
	nameWidth = min(nameWidth, max(width-18, 8))
	var rows []listRow
	change := m.changeRun()
	filtering := strings.TrimSpace(m.filter) != ""
	for _, server := range m.servers {
		var matchedApps []daemon.AppStatus
		if server.err == nil {
			for _, app := range server.status.Apps {
				if m.matchesFilter(app.Name, server.name, app.Catalog) {
					matchedApps = append(matchedApps, app)
				}
			}
		}
		if filtering && len(matchedApps) == 0 && !m.matchesFilter(server.name) {
			continue
		}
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
		for _, app := range matchedApps {
			key := appKey{server.name, app.Name}
			name := terminal.Pad(terminal.Fit(app.Name, nameWidth), nameWidth)
			stateText := appState(app)
			if app.Deploy > 0 {
				stateText += "  " + terminal.Dim.Render(deployName(app.Deploy))
			}
			switch {
			case change != nil && change.job.flags["app"] == key.app && change.job.flags["server"] == key.server && len(change.pending) > 0:
				stateText = terminal.Badge(terminal.StatusWarn, "waits for you")
			case change != nil && change.job.flags["app"] == key.app && change.job.flags["server"] == key.server:
				stateText = terminal.Busy(m.frame, change.job.command.Words[len(change.job.command.Words)-1])
			case m.tab == backupsTab:
				stateText = m.backupChip(key)
			default:
				if _, count, pending := m.pendingOf(key, app); pending {
					label := "pending"
					if count > 0 {
						label = strconv.Itoa(count) + " pending"
					}
					stateText = appState(app) + "  " + terminal.Warning.Render(label)
				}
			}
			rows = append(rows, m.rowTarget(key == m.selected, name+"  "+stateText, width, rowTarget{kind: rowApp, app: key}))
		}
	}
	if filtering && len(rows) == 0 {
		rows = append(rows, listRow{text: terminal.Muted.Render("No matching apps.")})
	}
	return append(prefix, rows...)
}

func (m *model) serverRows(width int) []listRow {
	srvs := m.filteredServers()
	nameWidth := 0
	for _, server := range m.servers {
		nameWidth = max(nameWidth, lipgloss.Width(server.name))
	}
	nameWidth = min(nameWidth, max(width-18, 8))
	var rows []listRow
	for _, s := range srvs {
		sv := m.serverView(s)
		var tags []string
		switch {
		case !s.answered:
			tags = append(tags, terminal.Busy(m.frame, "asking"))
		case !sv.Online:
			tags = append(tags, terminal.Badge(terminal.StatusFailed, sv.Error))
		default:
			if sv.Cloud {
				tags = append(tags, terminal.Muted.Render("cloud"))
			}
			if sv.Tailscale {
				tags = append(tags, terminal.Muted.Render("tailnet"))
			} else {
				tags = append(tags, terminal.Warning.Render("ssh:22"))
			}
		}
		rows = append(rows, m.rowTarget(s.name == m.selectedServer, terminal.Pad(terminal.Fit(s.name, nameWidth), nameWidth)+"  "+strings.Join(tags, " "), width, rowTarget{kind: rowServer, server: s.name}))
	}
	if len(rows) == 0 && strings.TrimSpace(m.filter) != "" {
		rows = append(rows, listRow{text: terminal.Muted.Render("No matching servers.")})
	}
	return rows
}

func (m *model) catalogRows(width int) []listRow {
	var rows []listRow
	for _, cat := range m.filteredCatalogCategories() {
		label := cat
		if label == "" {
			label = "All"
		}
		count := strconv.Itoa(len(m.filteredCatalogInCategory(cat)))
		rows = append(rows, m.rowTarget(cat == m.selectedCat, terminal.Spread(label, terminal.Muted.Render(count), max(width-2, 10)), width, rowTarget{kind: rowCatalogCat, cat: cat}))
	}
	return rows
}

func (m *model) cloudRows(width int) []listRow {
	rows := []listRow{
		m.rowTarget(m.selectedCloud == "", terminal.Spread("Account & Plan", cloudBadge(m.cloud, m.cloudLoaded), max(width-2, 10)), width, rowTarget{kind: rowCloud, cloud: ""}),
	}
	if len(m.cloud.Servers) > 0 || len(m.servers) > 0 {
		var srvRows []listRow
		if len(m.cloud.Servers) > 0 {
			for _, s := range m.cloud.Servers {
				if !m.matchesFilter(s.Name) {
					continue
				}
				tag := terminal.Muted.Render("off")
				switch {
				case s.Silent:
					tag = terminal.Failed("silent")
				case s.Error != "":
					tag = terminal.Failed("err")
				case s.Cloud:
					tag = terminal.Done("live")
				}
				srvRows = append(srvRows, m.rowTarget(m.selectedCloud == s.Name, terminal.Spread(s.Name, tag, max(width-2, 10)), width, rowTarget{kind: rowCloud, cloud: s.Name}))
			}
		} else {
			for _, s := range m.servers {
				if !m.matchesFilter(s.name) {
					continue
				}
				tag := terminal.Muted.Render("off")
				if s.answered && s.status.Cloud {
					tag = terminal.Done("live")
				}
				srvRows = append(srvRows, m.rowTarget(m.selectedCloud == s.name, terminal.Spread(s.name, tag, max(width-2, 10)), width, rowTarget{kind: rowCloud, cloud: s.name}))
			}
		}
		if len(srvRows) > 0 {
			rows = append(rows, listRow{}, listRow{text: terminal.Muted.Bold(true).Render("Servers")})
			rows = append(rows, srvRows...)
		}
	}
	return rows
}

func cloudBadge(c state.CloudView, loaded bool) string {
	switch {
	case !loaded:
		return terminal.Muted.Render("…")
	case c.SignedIn:
		if c.TrialDaysLeft > 0 {
			return terminal.Done(strconv.Itoa(c.TrialDaysLeft) + "d trial")
		}
		if c.Plan != "" {
			return terminal.Done(c.Plan)
		}
		return terminal.Done("active")
	default:
		return terminal.Muted.Render("signed out")
	}
}

func (m *model) rowTarget(selected bool, text string, width int, target rowTarget) listRow {
	state := terminal.RowIdle
	if selected {
		if m.focusDetail {
			state = terminal.RowActive
		} else {
			state = terminal.RowFocused
		}
	}
	return listRow{
		text:     terminal.FillRow(text, width, state),
		raw:      text,
		selected: selected,
		target:   target,
	}
}

func plainRows(lines []string) []listRow {
	rows := make([]listRow, len(lines))
	for i, line := range lines {
		rows[i] = listRow{text: line}
	}
	return rows
}

func (m *model) actionRows(actions []detailAction, width int) []listRow {
	if len(actions) == 0 {
		return nil
	}
	head := terminal.Muted.Bold(true).Render("Actions")
	if m.focusDetail {
		head = terminal.Bold.Render("Actions")
	} else {
		head += "  " + terminal.Dim.Render("enter to select")
	}
	rows := []listRow{{}, {text: rule(width)}, {text: head}}
	widest := 0
	for _, a := range actions {
		widest = max(widest, lipgloss.Width(a.label))
	}
	for i, a := range actions {
		selected := m.focusDetail && i == m.actionIdx
		label := a.label
		switch {
		case a.danger && !selected:
			label = terminal.Danger.Render(a.label)
		case a.primary:
			label = terminal.Warning.Bold(true).Render(a.label)
		}
		text := label
		if a.hint != "" && width >= widest+12 {
			text = terminal.Pad(label, widest) + "  " + terminal.Muted.Render(a.hint)
		}
		state := terminal.RowIdle
		if selected {
			state = terminal.RowFocused
		}
		rows = append(rows, listRow{
			text:     terminal.FillRow(text, width, state),
			raw:      text,
			selected: selected,
			target:   rowTarget{kind: rowAction, actionIdx: i},
		})
	}
	return rows
}

func scrolledRows(rows []listRow, room int) []listRow {
	if room <= 0 {
		return nil
	}
	first := 0
	for index, row := range rows {
		if row.selected && index >= room {
			first = index - room + 1
		}
	}
	end := min(len(rows), first+room)
	return rows[first:end]
}

func (m *model) sidePane(width int) []listRow {
	switch m.tab {
	case serversTab:
		return append(m.serverFactsRows(width), m.actionRows(m.serverActions(), width)...)
	case catalogTab:
		return m.catalogPane(width)
	case cloudTab:
		return append(plainRows(m.cloudFacts(width)), m.actionRows(m.cloudActions(), width)...)
	}
	app, ok := m.appStatus(m.selected)
	if !ok {
		return plainRows(m.emptyLines(width))
	}
	if m.tab == backupsTab {
		return append(m.backupFactsRows(m.selected, width), m.actionRows(m.backupActions(), width)...)
	}
	return append(m.appFactsRows(app, width), m.actionRows(m.appActions(), width)...)
}

func subTabBar(names []string, active, width int) string {
	return terminal.Fit(tabRow(names, active), width)
}

func (m *model) appFactsRows(app daemon.AppStatus, width int) []listRow {
	lines := m.appFacts(app, width)
	rows := plainRows(lines)
	subIdx := 2
	if _, _, pending := m.pendingOf(m.selected, app); pending {
		subIdx = 3
	}
	if subIdx < len(rows) {
		rows[subIdx].target = rowTarget{kind: rowSubTab}
	}
	return rows
}

func (m *model) serverFactsRows(width int) []listRow {
	lines := m.serverFacts(width)
	rows := plainRows(lines)
	if s, ok := m.serverNamed(m.selectedServer); ok && s.answered && len(rows) > 2 {
		rows[2].target = rowTarget{kind: rowSubTab}
	}
	return rows
}

func (m *model) backupFactsRows(key appKey, width int) []listRow {
	rows := plainRows(m.backupFacts(key, width))
	left := terminal.Bold.Render(key.app) + "   " + terminal.Muted.Render("backups on "+key.server)
	right := tabRow(backupFilterNames, m.backupFilter)
	if len(rows) > 0 && width-lipgloss.Width(left)-lipgloss.Width(right) >= 2 {
		rows[0].target = rowTarget{kind: rowBackupFilter}
	}
	return rows
}

func (m *model) appFacts(app daemon.AppStatus, width int) []string {
	head := terminal.Bold.Render(app.Name) + "   " + appState(app)
	if app.Deploy > 0 {
		head += "  " + terminal.Muted.Render(deployName(app.Deploy))
	}
	lines := []string{head}
	if kinds, _, pending := m.pendingOf(m.selected, app); pending {
		label := "Pending changes"
		if len(kinds) > 0 {
			label += ": " + strings.Join(kinds, ", ")
		}
		lines = append(lines, terminal.Muted.Render(label))
	}
	lines = append(lines,
		"",
		subTabBar(appSubTabNames, int(m.appTab), width),
		rule(width),
		"",
	)

	switch m.appTab {
	case appEnvSubTab:
		entry, ok := m.appEnv[m.selected]
		switch {
		case !ok || (!entry.loaded && entry.asking):
			return append(lines, terminal.Busy(m.frame, "loading env"))
		case entry.err != "":
			return append(lines, terminal.Failed(entry.err))
		case len(entry.value) == 0:
			return append(lines, terminal.Muted.Render("No env vars set."))
		default:
			lines = append(lines, entry.value...)
			return lines
		}
	case appDomainsSubTab:
		entry, ok := m.appDomains[m.selected]
		switch {
		case ok && entry.loaded && entry.err != "":
			return append(lines, terminal.Failed(entry.err))
		case ok && entry.loaded && len(entry.value) > 0:
			for _, d := range entry.value {
				row := d.Domain
				if d.Service != "" && d.Service != "main" {
					row += "  " + terminal.Dim.Render(d.Service)
				}
				lines = append(lines, row)
			}
			return lines
		case !ok || (!entry.loaded && entry.asking):
			if len(app.Addresses) > 0 {
				for _, addr := range app.Addresses {
					lines = append(lines, addr+"  "+terminal.Dim.Render("instant"))
				}
				return lines
			}
			return append(lines, terminal.Busy(m.frame, "loading domains"))
		case len(app.Addresses) > 0:
			for _, addr := range app.Addresses {
				lines = append(lines, addr+"  "+terminal.Dim.Render("instant"))
			}
			return lines
		default:
			return append(lines, terminal.Muted.Render("No domains yet."))
		}
	case appBackupsSubTab:
		if ab, ok := m.appBackups[m.selected]; ok && ab.loaded {
			var parts []string
			if ab.value.Every != "" {
				parts = append(parts, "every "+ab.value.Every)
			}
			if ab.value.Keep != "" {
				parts = append(parts, "kept "+ab.value.Keep)
			}
			if len(parts) > 0 {
				lines = append(lines, fact("Schedule", strings.Join(parts, ", ")), "")
			}
		}
		views, loaded, errText := m.appBackupViews(m.selected)
		switch {
		case !loaded:
			return append(lines, terminal.Busy(m.frame, "loading backups"))
		case errText != "":
			return append(lines, terminal.Failed(errText))
		case len(views) == 0:
			return append(lines, terminal.Muted.Render("No databases backed up yet."))
		default:
			for _, bv := range views {
				stateText := backupViewState(bv)
				one := bv.Database + "  " + stateText
				if lipgloss.Width(one) <= max(width, 12) {
					lines = append(lines, one)
				} else {
					lines = append(lines, bv.Database, "  "+stateText)
				}
			}
			return lines
		}
	case appDeploysSubTab:
		if entry, ok := m.appDeploys[m.selected]; ok && entry.loaded {
			if entry.err != "" {
				return append(lines, terminal.Failed(entry.err))
			}
			if len(entry.value) == 0 {
				return append(lines, terminal.Muted.Render("No deploy history yet."))
			}
			rows := make([][]string, 0, len(entry.value))
			for _, dep := range entry.value {
				status := terminal.Muted.Render(dep.Status)
				if dep.Live {
					status = terminal.Badge(terminal.StatusLive, "live")
				} else if dep.Status == "failed" {
					status = terminal.Failed("failed")
				}
				rows = append(rows, []string{deployName(dep.Number), status, terminal.Muted.Render(dep.When), terminal.Muted.Render(dep.What)})
			}
			return append(lines, strings.Split(terminal.Table([]string{"DEPLOY", "STATE", "WHEN", "WHAT"}, rows, width), "\n")...)
		}
		if known := m.facts[m.selected]; known != nil && known.loaded {
			if known.err != "" {
				return append(lines, terminal.Failed(known.err))
			}
			if len(known.deploys) == 0 {
				return append(lines, terminal.Muted.Render("No deploy history yet."))
			}
			for _, dep := range known.deploys {
				tag := deployName(dep.Number)
				if dep.Live {
					tag += "  " + terminal.Badge(terminal.StatusLive, "live")
				}
				lines = append(lines, tag+"  "+terminal.Muted.Render(human.Ago(dep.At, time.Now())))
			}
			return lines
		}
		return append(lines, terminal.Busy(m.frame, "loading deploys"))
	case appSettingsSubTab:
		entry, ok := m.appSettings[m.selected]
		switch {
		case !ok || (!entry.loaded && entry.asking):
			pw := terminal.Muted.Render("off")
			if app.Password {
				pw = "on"
			}
			lines = append(lines, fact("Password", pw), fact("Follow", terminal.Busy(m.frame, "loading")))
			return lines
		case entry.err != "":
			return append(lines, terminal.Failed(entry.err))
		}
		pw := terminal.Muted.Render("off")
		if entry.value.Password.Enabled {
			pw = "user " + entry.value.Password.User
		}
		follow := terminal.Muted.Render("off")
		switch {
		case entry.value.Follow.Image != "":
			follow = entry.value.Follow.Image
		case entry.value.Follow.Branch != "":
			follow = entry.value.Follow.Branch + " · " + entry.value.Follow.Repo
		}
		nets := terminal.Muted.Render("isolated")
		if len(entry.value.Networks) > 0 {
			names := make([]string, 0, len(entry.value.Networks))
			for _, n := range entry.value.Networks {
				names = append(names, n.Name)
			}
			nets = strings.Join(names, ", ")
		}
		lines = append(lines,
			fact("Password", pw),
			fact("Follow", follow),
			fact("Networks", nets),
		)
		for _, e := range entry.value.Errors {
			lines = append(lines, fact("", terminal.Warning.Render(e)))
		}
		return lines
	default:
		switch {
		case app.Stopped:
			lines = append(lines, terminal.Wrap(terminal.Muted.Render(app.Name+" is stopped."), width)...)
			lines = append(lines, "")
		case !app.Running:
			lines = append(lines, terminal.Hang(terminal.Failed(""), app.Name+" crashed. Pick Logs to inspect.", width)...)
			lines = append(lines, "")
		}
		urlText := terminal.Muted.Render("none")
		if len(app.Addresses) > 0 {
			urlText = lipgloss.NewStyle().Hyperlink(app.Addresses[0]).Render(app.Addresses[0])
		}
		source := terminal.Muted.Render("custom")
		if app.Catalog != "" {
			source = strings.TrimSpace(app.Catalog + " " + app.Version)
		}
		lines = append(lines,
			fact("Server", m.selected.server),
			fact("URL", urlText),
			fact("Source", source),
		)
		s, _ := m.serverNamed(m.selected.server)
		return append(lines, needSection(s.status.AllNeeds(s.name), width)...)
	}
}

func (m *model) emptyLines(width int) []string {
	for _, s := range m.servers {
		if !s.answered {
			return []string{terminal.Spinner(m.frame) + " Asking your servers what runs there."}
		}
	}
	srv := "<server>"
	if len(m.servers) > 0 {
		srv = m.servers[0].name
	}
	return []string{
		terminal.Bold.Render("No apps yet."),
		rule(width),
		"",
		terminal.Muted.Render("Deploy one from its folder:"),
		"",
		"  " + terminal.Accent.Render(build.Name+" app deploy --app my-app --server "+srv),
	}
}

func (m *model) serverFacts(width int) []string {
	s, ok := m.serverNamed(m.selectedServer)
	switch {
	case !ok:
		return nil
	case !s.answered:
		return []string{terminal.Bold.Render(s.name), "", rule(width), "", terminal.Busy(m.frame, "asking "+s.name)}
	case s.err != nil:
		lines := []string{
			terminal.Bold.Render(s.name) + "   " + terminal.Badge(terminal.StatusFailed, m.cli.Unreachable(s.err)),
			"",
			subTabBar(serverSubTabNames, int(m.serverTab), width),
			rule(width),
			"",
		}
		return append(lines, terminal.Wrap(s.err.Error(), width)...)
	}
	sv := m.serverView(s)
	lines := []string{
		terminal.Bold.Render(sv.Name) + "   " + terminal.Badge(terminal.StatusLive, "online") + "  " + terminal.Muted.Render(build.Name+" "+sv.Version),
		"",
		subTabBar(serverSubTabNames, int(m.serverTab), width),
		rule(width),
		"",
	}

	switch m.serverTab {
	case serverAccessSubTab:
		entry, ok := m.srvAccess[m.selectedServer]
		switch {
		case !ok || (!entry.loaded && entry.asking):
			return append(lines, terminal.Busy(m.frame, "loading access"))
		case entry.err != "":
			return append(lines, terminal.Failed(entry.err))
		}
		keysText := terminal.Muted.Render("none")
		if len(entry.value.Keys) > 0 {
			names := make([]string, 0, len(entry.value.Keys))
			for _, k := range entry.value.Keys {
				if k.Name != "" {
					names = append(names, k.Name)
				} else if k.Fingerprint != "" {
					names = append(names, k.Fingerprint)
				}
			}
			keysText = strings.Join(names, ", ")
		}
		alertsText := terminal.Muted.Render("none")
		if len(entry.value.Alerts) > 0 {
			alertsText = strings.Join(entry.value.Alerts, ", ")
		}
		regsText := terminal.Muted.Render("public only")
		if len(entry.value.Registries) > 0 {
			regs := make([]string, 0, len(entry.value.Registries))
			for _, r := range entry.value.Registries {
				regs = append(regs, r.Registry)
			}
			regsText = strings.Join(regs, ", ")
		}
		netsText := terminal.Muted.Render("isolated")
		if len(entry.value.Networks) > 0 {
			nets := make([]string, 0, len(entry.value.Networks))
			for _, n := range entry.value.Networks {
				nets = append(nets, n.Name)
			}
			netsText = strings.Join(nets, ", ")
		}
		lines = append(lines,
			fact("Keys", keysText),
			fact("Alerts", alertsText),
			fact("Registries", regsText),
			fact("Networks", netsText),
		)
		for _, e := range entry.value.Errors {
			lines = append(lines, fact("", terminal.Warning.Render(e)))
		}
		return lines
	case serverSettingsSubTab:
		version := sv.Version
		if sv.Outdated {
			version += terminal.Muted.Render(" → " + sv.Latest)
		} else {
			version += terminal.Muted.Render(" (up to date)")
		}
		lines = append(lines, fact("Version", version))
		entry, ok := m.srvBucket[m.selectedServer]
		switch {
		case !ok || (!entry.loaded && entry.asking):
			return append(lines, fact("Bucket", terminal.Busy(m.frame, "loading")))
		case entry.err != "":
			return append(lines, fact("Bucket", terminal.Failed(entry.err)))
		}
		dest := state.BackupDestination(entry.value, sv.Cloud)
		bucketText := terminal.Muted.Render("none")
		if entry.value.Name != "" {
			bucketText = entry.value.Name
			if entry.value.Locked {
				bucketText += terminal.Muted.Render(" (locked)")
			} else {
				bucketText += terminal.Muted.Render(" (lock off)")
			}
		}
		keyText := terminal.Muted.Render("none")
		if entry.value.KeyConfirmed {
			keyText = terminal.Done("confirmed")
		} else if entry.value.KeyPublic != "" {
			keyText = terminal.Warning.Render("unconfirmed")
		}
		lines = append(lines,
			fact("Destination", dest),
			fact("Bucket", bucketText),
			fact("Key", keyText),
		)
		if entry.value.Error != "" {
			lines = append(lines, fact("", terminal.Failed(entry.value.Error)))
		}
		return lines
	default:
		running := 0
		for _, app := range sv.Apps {
			if app.Running {
				running++
			}
		}
		apps := human.Counted(len(sv.Apps), "app", "apps")
		if len(sv.Apps) > 0 {
			apps += terminal.Muted.Render(fmt.Sprintf(", %d running", running))
		}
		tailscaleText := terminal.Done("on") + terminal.Muted.Render(" (private tailnet)")
		if !sv.Tailscale {
			tailscaleText = terminal.Badge(terminal.StatusFailed, "off") + terminal.Muted.Render(" (public port 22)")
		}
		tunnelLabel := state.TunnelLabel(sv.Tunnel)
		tunnelText := terminal.Muted.Render(tunnelLabel)
		if tunnelLabel == "on" {
			tunnelText = terminal.Done("on")
		}
		cloudText := terminal.Muted.Render("off")
		if sv.Cloud {
			cloudText = terminal.Done("on") + terminal.Muted.Render(" ("+build.Name+" cloud)")
		}
		lines = append(lines,
			fact("Tailscale", tailscaleText),
			fact("Tunnel", tunnelText),
			fact("Cloud", cloudText),
			fact("Apps", apps),
		)
		if sv.Outdated {
			lines = append(lines, fact("Update", terminal.Warning.Render(sv.Version+" → "+sv.Latest)))
		}
		return append(lines, needSection(s.status.Needs, width)...)
	}
}

func (m *model) backupFacts(key appKey, width int) []string {
	head := []string{
		terminal.Spread(terminal.Bold.Render(key.app)+"   "+terminal.Muted.Render("backups on "+key.server), tabRow(backupFilterNames, m.backupFilter), width),
		rule(width),
		"",
	}
	allViews, backupsLoaded, backupsErr := m.appBackupViews(key)
	switch {
	case !backupsLoaded:
		return append(head, terminal.Spinner(m.frame)+" Asking "+key.server+" for the backups of "+key.app+".")
	case backupsErr != "":
		return append(head, terminal.Hang(terminal.Failed(""), backupsErr, width)...)
	case len(allViews) == 0:
		msg := key.app + " has no database " + build.Name + " can back up: no SQLite file on a volume, no Postgres, MySQL, MariaDB, MongoDB or ClickHouse service."
		return append(head, terminal.Wrap(terminal.Muted.Render(msg), width)...)
	}
	views := m.filterBackupViews(allViews)
	if len(views) == 0 {
		return append(head, terminal.Muted.Render("No backups match filter "+m.backupFilterName()+"."))
	}
	lines := head
	for i, bv := range views {
		if i > 0 {
			lines = append(lines, "")
		}
		title := terminal.Bold.Render(bv.Database)
		if bv.Kind != "" {
			title += "  " + terminal.Dim.Render(bv.Kind)
		}
		if bv.Where != "" {
			title += "  " + terminal.Muted.Render("["+bv.Where+"]")
		}
		lines = append(lines, title)
		if bv.CheckLine != "" {
			lines = append(lines, terminal.Wrap(bv.CheckLine, width)...)
		}
		if bv.Error != "" {
			lines = append(lines, terminal.Hang(terminal.Failed(""), bv.Error, width)...)
		}
		if bv.CloudError != "" {
			lines = append(lines, terminal.Hang(terminal.Warn(""), build.Name+" cloud: "+bv.CloudError, width)...)
		}
		if len(bv.Snapshots) == 0 {
			lines = append(lines, terminal.Badge(terminal.StatusWarn, "no backup yet")+terminal.Muted.Render(" · c takes one now"))
		} else {
			lines = append(lines, "")
			rows := make([][]string, 0, len(bv.Snapshots)+len(bv.Undos))
			for _, snap := range bv.Snapshots {
				size := "–"
				if snap.Size > 0 {
					size = human.Size(float64(snap.Size))
				}
				checked := ""
				if snap.Checked {
					checked = terminal.Done("checked")
				}
				rows = append(rows, []string{snap.ID, terminal.Muted.Render(snap.Ago), terminal.Muted.Render(size), snap.Where, checked})
			}
			for _, u := range bv.Undos {
				rows = append(rows, []string{"undo-" + u.ID, terminal.Muted.Render(u.Ago), "", "undo", ""})
			}
			lines = append(lines, strings.Split(terminal.Table([]string{"ID", "TAKEN", "SIZE", "WHERE", "CHECK"}, rows, width), "\n")...)
		}
		if len(bv.Checks) > 0 {
			lines = append(lines, "")
			checks := make([][]string, 0, len(bv.Checks))
			for _, c := range bv.Checks {
				result := terminal.Badge(terminal.StatusOK, "restored")
				if c.Error != "" {
					result = terminal.Badge(terminal.StatusFailed, c.Error)
				}
				checks = append(checks, []string{terminal.Muted.Render(c.Ago), c.Backup, result})
			}
			lines = append(lines, strings.Split(terminal.Table([]string{"CHECKED", "BACKUP", "RESULT"}, checks, width), "\n")...)
		}
	}
	return lines
}

func (m *model) catalogPane(width int) []listRow {
	title := m.selectedCat
	if title == "" {
		title = "All"
	}
	head := []string{
		terminal.Bold.Render("Catalog · " + title),
		rule(width),
		"",
	}
	switch {
	case !m.catalogLoaded:
		return plainRows(append(head, terminal.Spinner(m.frame)+" Loading catalog…"))
	case m.catalogErr != "":
		return plainRows(append(head, terminal.Failed(m.catalogErr)))
	}
	actions := m.catalogActions()
	if len(actions) == 0 {
		return plainRows(append(head, terminal.Muted.Render("No apps in this category.")))
	}
	head[0] = terminal.Spread(terminal.Bold.Render("Catalog · "+title), terminal.Muted.Render(human.Counted(len(actions), "app", "apps")), width)
	rows := plainRows(head)
	widest := 0
	for _, a := range actions {
		widest = max(widest, lipgloss.Width(a.label))
	}
	for i, a := range actions {
		selected := m.focusDetail && i == m.actionIdx
		text := a.label
		if a.hint != "" && width >= widest+12 {
			text = terminal.Pad(text, widest) + "  " + terminal.Muted.Render(a.hint)
		}
		state := terminal.RowIdle
		if selected {
			state = terminal.RowFocused
		}
		rows = append(rows, listRow{
			text:     terminal.FillRow(text, width, state),
			raw:      text,
			selected: selected,
			target:   rowTarget{kind: rowAction, actionIdx: i},
		})
	}
	return rows
}

func (m *model) cloudFacts(width int) []string {
	if !m.cloudLoaded {
		return []string{
			terminal.Bold.Render(build.Name + " cloud"),
			rule(width),
			"",
			terminal.Spinner(m.frame) + " Checking " + build.Name + " cloud…",
		}
	}
	if srv, ok := m.selectedCloudServer(); ok {
		return m.cloudServerFacts(srv, width)
	}
	lines := []string{
		terminal.Bold.Render(build.Name + " cloud · Account & Plan"),
		rule(width),
		"",
	}
	if m.cloud.Error != "" {
		lines = append(lines, terminal.Failed(m.cloud.Error), "")
	}
	lines = append(lines, terminal.Bold.Render("Account & Plan"))
	if m.cloud.SignedIn {
		plan := m.cloud.Plan
		if m.cloud.TrialDaysLeft > 0 {
			plan = fmt.Sprintf("Trial, %d days left", m.cloud.TrialDaysLeft)
		} else if plan == "" {
			plan = "active"
		}
		lines = append(lines,
			fact("Signed in as", m.cloud.Mail),
			fact("Plan", plan),
		)
		used := m.cloud.StorageBytes
		if used == 0 {
			used = m.cloud.Storage
		}
		limit := m.cloud.StorageLimitBytes
		if limit == 0 {
			limit = m.cloud.StorageLimit
		}
		if limit > 0 {
			storage := human.Size(float64(used)) + " / " + human.Size(float64(limit))
			if m.cloud.KeepBackups > 0 {
				storage += terminal.Muted.Render(fmt.Sprintf(" · %dd lock", m.cloud.KeepBackups))
			}
			lines = append(lines, fact("Locked storage", storage))
		}
	} else {
		msg := m.cloud.Message
		if msg == "" {
			msg = "Not signed in to " + build.Name + " cloud."
		}
		lines = append(lines, terminal.Wrap(terminal.Muted.Render(msg), width)...)
	}
	lines = append(lines, "", terminal.Bold.Render("Connected servers"))
	if len(m.cloud.Servers) == 0 {
		lines = append(lines, terminal.Muted.Render("No servers added yet."))
	} else {
		rows := make([][]string, 0, len(m.cloud.Servers))
		for _, s := range m.cloud.Servers {
			rows = append(rows, []string{
				s.Name,
				cloudServerStatusText(s),
				terminal.Muted.Render(state.CloudDomainSummary(s.Domains)),
			})
		}
		lines = append(lines, strings.Split(terminal.Table([]string{"SERVER", "HEARTBEAT", "UPTIME"}, rows, width), "\n")...)
	}
	lines = append(lines, cloudOutagesLines(m.cloud.Outages, "All clear. Every server and site is up.", width)...)
	if m.cloud.SignedIn {
		lines = append(lines, cloudBackupsSummaryLines(m.cloud.Backups, m.cloud.KeepBackups, width)...)
	}
	return lines
}

func (m *model) cloudServerFacts(srv state.CloudServerView, width int) []string {
	grouped := state.GroupCloudDomains(srv.Domains)
	lines := []string{
		terminal.Bold.Render(srv.Name + " · Silence alerts"),
		rule(width),
		"",
	}
	if m.cloud.Error != "" {
		lines = append(lines, terminal.Failed(m.cloud.Error), "")
	}
	lines = append(lines, terminal.Wrap(terminal.Muted.Render("Reports to "+build.Name+" cloud every minute. If this server dies or loses network, you get alerted within minutes."), width)...)
	lines = append(lines, "", fact("Heartbeat", cloudServerStatusText(srv)))
	if srv.Version != "" {
		lines = append(lines, fact("Version", srv.Version))
	}
	lines = append(lines, fact("Sites checked", strconv.Itoa(len(grouped))))
	lines = append(lines, "", terminal.Bold.Render("Uptime alerts"))
	lines = append(lines, terminal.Wrap(terminal.Muted.Render("Checked every minute from outside your server. Alerts you if a site stops answering."), width)...)
	if len(grouped) == 0 {
		lines = append(lines, terminal.Muted.Render("No public sites on this server yet."))
	} else {
		rows := make([][]string, 0, len(grouped))
		for _, dom := range grouped {
			name := dom.Name
			if dom.HasWWW {
				name += " " + terminal.Muted.Render("+ www")
			}
			status := terminal.Failed(dom.Note)
			if dom.OK {
				status = terminal.Done(dom.Note)
			}
			rows = append(rows, []string{name, status})
		}
		lines = append(lines, strings.Split(terminal.Table([]string{"SITE", "LAST CHECK"}, rows, width), "\n")...)
	}
	lines = append(lines, cloudOutagesLines(state.FilterCloudOutages(m.cloud.Outages, srv.Name), "All clear. No outages on "+srv.Name+".", width)...)
	lines = append(lines, cloudBackupsSummaryLines(state.FilterCloudBackups(m.cloud.Backups, srv.Name), m.cloud.KeepBackups, width)...)
	return lines
}

func cloudServerStatusText(s state.CloudServerView) string {
	switch {
	case s.Error != "":
		return terminal.Failed(s.Error)
	case s.Silent:
		return terminal.Failed(state.CloudServerState(s))
	case s.Cloud:
		return terminal.Done(state.CloudServerState(s))
	default:
		return terminal.Muted.Render("not connected")
	}
}

func cloudOutagesLines(outages []state.CloudOutageView, emptyText string, width int) []string {
	lines := []string{"", terminal.Bold.Render("Outages")}
	if len(outages) == 0 {
		return append(lines, terminal.Muted.Render(emptyText))
	}
	now := time.Now()
	ordered := make([]state.CloudOutageView, 0, len(outages))
	for _, o := range outages {
		if o.Active {
			ordered = append(ordered, o)
		}
	}
	for _, o := range outages {
		if !o.Active {
			ordered = append(ordered, o)
		}
	}
	for _, o := range ordered {
		target := o.Server
		if o.Domain != "" {
			target = o.Domain + " (" + o.Server + ")"
		}
		detail := target
		if o.Reason != "" {
			detail += " · " + o.Reason
		}
		if !o.StartedAt.IsZero() {
			if !o.Active && o.EndedAt != nil && !o.EndedAt.IsZero() {
				detail += " (" + human.Duration(o.EndedAt.Sub(o.StartedAt)) + ")"
			} else {
				detail += " (" + human.Ago(o.StartedAt, now) + ")"
			}
		}
		if o.Active {
			lines = append(lines, terminal.Hang(terminal.Failed(""), detail, width)...)
		} else {
			lines = append(lines, terminal.Hang(terminal.Done("resolved"), detail, width)...)
		}
	}
	return lines
}

func cloudBackupsSummaryLines(backups []state.CloudBackupView, keepDays, width int) []string {
	lockDays := keepDays
	if lockDays <= 0 {
		lockDays = 14
	}
	lines := []string{"", terminal.Bold.Render("Locked off-site backups")}
	lines = append(lines, terminal.Wrap(terminal.Muted.Render("Encrypted database copies stored in "+build.Name+" cloud that even root on your server cannot delete. View and restore every backup in the Backups tab."), width)...)
	lines = append(lines,
		fact("Stored copies", strconv.Itoa(len(backups))),
		fact("Databases", strconv.Itoa(state.CountCloudBackupApps(backups))),
		fact("Lock period", strconv.Itoa(lockDays)+" days"),
	)
	return lines
}

func (m *model) backupChip(key appKey) string {
	views, backupsLoaded, backupsErr := m.appBackupViews(key)
	switch {
	case !backupsLoaded:
		if key == m.selected {
			return terminal.Spinner(m.frame)
		}
		return terminal.Dim.Render("–")
	case backupsErr != "":
		return terminal.Badge(terminal.StatusFailed, "unknown")
	case len(views) == 0:
		return terminal.Dim.Render("no database")
	}
	tag := views[0].Target
	if tag == "" {
		return backupViewState(views[0])
	}
	return terminal.Muted.Render(tag)
}

func backupViewState(bv state.BackupView) string {
	switch {
	case bv.Error != "":
		return terminal.Badge(terminal.StatusFailed, "backup failed")
	case bv.CheckError != "":
		return terminal.Badge(terminal.StatusFailed, "check failed")
	case len(bv.Snapshots) == 0 && bv.LatestAgo == "":
		return terminal.Badge(terminal.StatusWarn, "no backup yet")
	case bv.CheckedAgo == "" && len(bv.Snapshots) > 0:
		return terminal.Muted.Render(fmt.Sprintf("%s, newest %s", human.Counted(len(bv.Snapshots), "backup", "backups"), bv.LatestAgo))
	case bv.CheckedAgo == "":
		return terminal.Muted.Render("backed up " + bv.LatestAgo)
	case len(bv.Snapshots) == 0:
		return terminal.Badge(terminal.StatusOK, "checked "+bv.CheckedAgo)
	default:
		return terminal.Badge(terminal.StatusOK, "checked "+bv.CheckedAgo) + terminal.Muted.Render(", "+human.Counted(len(bv.Snapshots), "backup", "backups"))
	}
}

func (m *model) needs(s server) []daemon.Need {
	var out []daemon.Need
	for _, need := range s.status.AllNeeds(s.name) {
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

func (m *model) outputModal(width, maxRows int) string {
	r := m.run
	stateText := terminal.Busy(m.frame, "running") + terminal.Took(time.Since(r.since))
	switch {
	case r.ended && r.cancelled():
		stateText = terminal.Muted.Render("cancelled")
	case r.ended && r.err != nil:
		stateText = terminal.Badge(terminal.StatusFailed, "failed")
	case r.ended:
		stateText = terminal.Badge(terminal.StatusOK, "done")
	}
	if r.find != "" && r.found < 0 {
		stateText = terminal.Warn("No line has " + r.find)
	}
	inner := max(width-4, 1)
	room := max(maxRows-4, 3)
	var body []string
	for index := len(r.lines) - 1 - r.scroll; index >= 0 && len(body) < room; index-- {
		body = append(m.drawn(r.lines[index], index == r.found, "", inner), body...)
	}
	if len(r.lines) == 0 && !r.ended {
		body = []string{terminal.Spinner(m.frame) + " " + terminal.Muted.Render("waiting for the first line")}
	}
	lines := body[max(len(body)-room, 0):]
	if r.ended {
		lines = append(lines, "", r.result())
	}
	title := terminal.Spread(terminal.Accent.Render(r.line), stateText, inner)
	return modal(title, lines, width)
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

type overlayMeta struct {
	pickerStartLine int
	pickerCount     int
	helpDocsLine    int
}

func (m *model) overlay(bodyRows int) (string, overlayMeta) {
	meta := overlayMeta{helpDocsLine: -1}
	width := min(m.width-4, 96)
	if width < 20 {
		return "", meta
	}
	switch {
	case m.asking != nil:
		var lines []string
		if m.asking.preview != "" {
			lines = append(lines, terminal.Accent.Render("$ "+m.asking.preview), rule(max(width-4, 1)))
		}
		question, rows, _ := strings.Cut(m.asking.part.View().Content, "\n")
		lines = append(lines, terminal.Wrap(question, width-4)...)
		if rows != "" {
			rowLines := strings.Split(rows, "\n")
			if p, ok := m.asking.part.(*terminal.Picker); ok && len(p.Choices) > 0 && !strings.HasPrefix(strings.TrimSpace(ansi.Strip(rowLines[0])), "nothing has ") {
				meta.pickerStartLine = len(lines)
				meta.pickerCount = len(rowLines)
			}
			lines = append(lines, rowLines...)
		}
		if m.asking.copied {
			lines = append(lines, "", terminal.Done("copied"))
		}
		return modal(m.asking.title, lines, width), meta
	case m.help:
		lines := m.helpLines()
		for i, line := range lines {
			if strings.HasPrefix(ansi.Strip(line), "Docs:") {
				meta.helpDocsLine = i
				break
			}
		}
		return modal("Keys", lines, width), meta
	case m.shown():
		return m.outputModal(width, max(bodyRows-2, 6)), meta
	}
	return "", meta
}

func modal(title string, lines []string, width int) string {
	inner := max(width-4, 1)
	content := make([]string, 0, len(lines)+2)
	content = append(content, terminal.Bold.Render(terminal.Fit(title, inner)), rule(inner))
	for _, line := range lines {
		content = append(content, terminal.Fit(line, inner))
	}
	return lipgloss.NewStyle().
		Border(lipgloss.NormalBorder()).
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
		keys := m.asking.part.Keys()
		if m.asking.copy != "" {
			if m.asking.copied {
				keys = append(keys, "ctrl+y", "copied")
			} else {
				keys = append(keys, "ctrl+y", "copy "+m.asking.copy)
			}
		}
		return terminal.KeyLines(width, keys...)
	case m.help:
		return terminal.KeyLines(width, "any key", "closes the help")
	case m.shown() && m.run.changes():
		return terminal.KeyLines(width, "↑/↓", "scroll", "/", "find", "ctrl+c", "cancel", "esc", "back")
	case m.shown():
		return terminal.KeyLines(width, "↑/↓", "scroll", "/", "find", "esc/q", "close")
	case m.filtering:
		return terminal.KeyLines(width, "type", "filter", "enter", "done", "esc", "clear")
	case m.focusDetail:
		return detailFooter(width)
	}
	return universalFooter(width)
}

func (m *model) helpLines() []string {
	var rows [][]string
	for _, each := range m.keyTables() {
		rows = append(rows, []string{terminal.Bold.Render(each.name), ""})
		for _, k := range each.keys {
			rows = append(rows, []string{"  " + k.label, terminal.Muted.Render(k.does)})
		}
	}
	lines := strings.Split(terminal.Table(nil, rows, 0), "\n")
	docsURL := m.contextDocsURL()
	docsLink := lipgloss.NewStyle().Hyperlink(docsURL).Render(docsURL)
	return append(lines, "",
		terminal.Muted.Render("Docs: ")+docsLink,
		terminal.Muted.Render("ctrl+k lists every command of "+build.Name+"."),
		terminal.Muted.Render("/ filters the list (or finds text in output)."),
		terminal.Muted.Render("Every server is asked again every "+human.Duration(refreshEvery)+"."))
}

func fact(label, value string) string {
	return terminal.Muted.Render(terminal.Pad(label, 13)) + value
}

func appState(app daemon.AppStatus) string {
	return terminal.State(app.State())
}

func deployName(number int) string {
	return "v" + strconv.Itoa(number)
}

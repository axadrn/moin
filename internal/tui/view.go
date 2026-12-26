package tui

import (
	"cmp"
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

func divider(focused bool) string {
	color := terminal.Line
	if focused {
		color = terminal.Border
	}
	return lipgloss.NewStyle().Foreground(color).Render("│")
}

func fitHeight(lines []string, height int) []string {
	for len(lines) < height {
		lines = append(lines, "")
	}
	return lines[:height]
}

var lineCleaner = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")

func singleLine(text string) string {
	return strings.TrimSpace(lineCleaner.Replace(text))
}

const minOverlayWidth = 24

func (m *model) layoutMargin() (margin, contentWidth int) {
	margin = 2
	if m.width < 60 {
		margin = 1
	}
	return margin, max(m.width-2*margin, 1)
}

func (m *model) askingKeys(width int) []string {
	keys := m.asking.part.Keys()
	if m.asking.copy != "" {
		if m.asking.copied {
			keys = append(keys, "ctrl+y", "copied")
		} else {
			keys = append(keys, "ctrl+y", "copy "+m.asking.copy)
		}
	}
	return terminal.KeyLines(width, keys...)
}

func (m *model) overlayVisible() bool {
	if m.width < minOverlayWidth {
		return false
	}
	if m.asking == nil {
		return true
	}
	_, contentWidth := m.layoutMargin()
	bodyRows := m.height - 3 - (2 + len(m.askingKeys(contentWidth)))
	if bodyRows <= 0 {
		return false
	}
	rendered, _ := m.askingOverlay(min(m.width-4, 96), bodyRows)
	return lipgloss.Height(rendered) <= bodyRows
}

func (m *model) overlayResizeHint() string {
	if m.width < minOverlayWidth {
		return "Widen the terminal to answer this prompt."
	}
	return "Make the terminal taller to answer this prompt."
}

func (m *model) View() tea.View {
	m.hits = hitMap{}
	margin, contentWidth := m.layoutMargin()
	padSide := strings.Repeat(" ", margin)

	head := []string{
		"",
		padSide + m.header(contentWidth, margin),
		padSide + rule(contentWidth),
	}
	topRows := len(head)
	foot := append([]string{rule(contentWidth), m.statusLine()}, m.keys(contentWidth)...)
	bodyRows := max(m.height-topRows-len(foot), 3)

	var body []string
	for _, line := range m.splitBody(contentWidth, bodyRows, margin, topRows) {
		body = append(body, padSide+line)
	}
	body = fitHeight(body, bodyRows)

	screen := m.placeOverlay(strings.Join(append(head, body...), "\n"), topRows, bodyRows)

	lines := fitHeight(strings.Split(screen, "\n"), topRows+bodyRows)
	for _, line := range foot {
		lines = append(lines, padSide+line)
	}
	lines = fitHeight(lines, m.height)
	for i, line := range lines {
		lines[i] = terminal.Fit(line, m.width)
	}
	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true
	view.MouseMode = tea.MouseModeAllMotion
	return view
}

func (m *model) placeOverlay(screen string, topRows, bodyRows int) string {
	overlay, meta := m.overlay(bodyRows)
	if overlay == "" {
		return screen
	}
	overlayW := lipgloss.Width(overlay)
	overlayH := lipgloss.Height(overlay)
	x := max((m.width-overlayW)/2, 0)
	y := topRows + max((bodyRows-overlayH)/2, 0)
	m.recordOverlayHits(x, y, overlayW, overlayH, topRows+bodyRows, meta)
	return lipgloss.NewCompositor(
		lipgloss.NewLayer(screen),
		lipgloss.NewLayer(overlay).X(x).Y(y).Z(1),
	).Render()
}

func (m *model) recordOverlayHits(x, y, overlayW, overlayH, maxY int, meta overlayMeta) {
	m.hits.overlayRect = rect{x: x, y: y, w: overlayW, h: max(min(overlayH, maxY-y), 0)}
	innerW := max(overlayW-4, 1)
	for r := range meta.pickerCount {
		py := y + 3 + meta.pickerStartLine + r
		if py >= maxY {
			break
		}
		m.hits.pickerRects = append(m.hits.pickerRects, pickerHit{
			box: rect{x: x + 2, y: py, w: innerW, h: 1},
			row: r,
		})
	}
	if meta.helpDocsLine < 0 {
		return
	}
	hy := y + 3 + meta.helpDocsLine
	if hy < maxY {
		m.hits.helpDocsRect = rect{x: x + 2, y: hy, w: innerW, h: 1}
	}
}

func (m *model) hovering(box rect) bool {
	return m.asking == nil && !m.help && !m.shown() && m.mouseX >= 0 && box.contains(m.mouseX, m.mouseY)
}

func (m *model) header(width, margin int) string {
	prefix := terminal.Mark.Render(build.Name) + "   "
	hovered := -1
	recordTabHits(tabNames, margin+lipgloss.Width(prefix), 1, margin+width, func(i int, box rect) {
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

func tabRow(names []string, active int) string {
	return tabRowHover(names, active, -1)
}

func tabRowHover(names []string, active, hovered int) string {
	activeStyle := lipgloss.NewStyle().Background(terminal.Border).Bold(true).Padding(0, 1)
	hoverStyle := lipgloss.NewStyle().Background(terminal.Line).Padding(0, 1)
	inactiveStyle := terminal.Muted.Padding(0, 1)
	parts := make([]string, 0, len(names))
	for index, name := range names {
		switch index {
		case active:
			parts = append(parts, activeStyle.Render(name))
		case hovered:
			parts = append(parts, hoverStyle.Render(name))
		default:
			parts = append(parts, inactiveStyle.Render(name))
		}
	}
	return strings.Join(parts, " ")
}

func recordTabHits(names []string, startX, y, maxX int, emit func(index int, box rect)) {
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

func (m *model) activeSubTabs() ([]string, int) {
	switch m.tab {
	case appsTab:
		return appSubTabNames, int(m.appTab)
	case serversTab:
		return serverSubTabNames, int(m.serverTab)
	default:
		return nil, 0
	}
}

func (m *model) recordDetailRowHit(row listRow, x, y, width int) string {
	switch row.target.kind {
	case rowSubTab:
		names, active := m.activeSubTabs()
		hovered := -1
		recordTabHits(names, x, y, x+width, func(i int, box rect) {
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
		recordTabHits(backupFilterNames, startX, y, x+width, func(i int, box rect) {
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
			actionKey: row.target.actionKey,
		})
		if !row.selected && m.hovering(box) {
			return terminal.FillRow(row.raw, width, terminal.RowHover)
		}
	}
	return row.text
}

func (m *model) renderMasterRows(rows []listRow, x, topY, width int) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		text := row.text
		if row.target.kind != rowNone {
			box := rect{x: x, y: topY + i, w: width, h: 1}
			m.hits.masterRects = append(m.hits.masterRects, masterHit{box: box, target: row.target})
			if !row.selected && m.hovering(box) {
				text = terminal.FillRow(row.raw, width, terminal.RowHover)
			}
		}
		out[i] = text
	}
	return out
}

func (m *model) renderDetailRows(rows []listRow, x, topY, width int) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = m.recordDetailRowHit(row, x, topY+i, width)
	}
	return out
}

func (m *model) splitBody(cw, rows, margin, topRows int) []string {
	out := make([]string, 0, rows)
	if cw < 68 {
		var rendered []string
		if m.focusDetail {
			m.hits.detailPane = rect{x: margin, y: topRows, w: cw, h: rows}
			rendered = m.renderDetailRows(m.scrolledDetailRows(m.sidePane(cw), rows), margin, topRows, cw)
		} else {
			m.hits.masterPane = rect{x: margin, y: topRows, w: cw, h: rows}
			rendered = m.renderMasterRows(scrolledRows(m.listLines(cw), rows), margin, topRows, cw)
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
	sep := " " + divider(m.focusDetail) + "  "
	rightW := max(cw-leftW-4, 16)
	rightX := margin + leftW + lipgloss.Width(sep)

	m.hits.masterPane = rect{x: margin, y: topRows, w: leftW, h: rows}
	m.hits.detailPane = rect{x: rightX, y: topRows, w: rightW, h: rows}

	leftLines := m.renderMasterRows(scrolledRows(m.listLines(leftW), rows), margin, topRows, leftW)
	rightLines := m.renderDetailRows(m.scrolledDetailRows(m.sidePane(rightW), rows), rightX, topRows, rightW)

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

func (m *model) matchedServerApps(s server) []daemon.AppStatus {
	if s.err != nil {
		return nil
	}
	var matched []daemon.AppStatus
	for _, app := range s.status.Apps {
		if m.matchesFilter(app.Name, s.name, app.Catalog, app.Origin) {
			matched = append(matched, app)
		}
	}
	return matched
}

func (m *model) appRowState(key appKey, app daemon.AppStatus, change *run) string {
	if change != nil && change.job.flags["app"] == key.app && change.job.flags["server"] == key.server {
		if len(change.pending) > 0 {
			return terminal.Badge(terminal.StatusWarn, "needs answer")
		}
		return terminal.Busy(m.frame, change.job.command.Words[len(change.job.command.Words)-1])
	}
	if m.tab == backupsTab {
		return m.backupChip(key)
	}
	stateText := terminal.State(app.State())
	if app.PreviewOf != "" {
		stateText += "  " + terminal.Dim.Render("preview")
	}
	if _, count, pending := m.pendingOf(key, app); pending {
		label := "pending"
		if count > 0 {
			label = strconv.Itoa(count) + " pending"
		}
		return stateText + "  " + terminal.Warning.Render(label)
	}
	if app.Deploy > 0 {
		stateText += "  " + terminal.Dim.Render(deployName(app.Deploy))
	}
	return stateText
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
	for _, srv := range m.servers {
		matchedApps := m.matchedServerApps(srv)
		if filtering && len(matchedApps) == 0 && !m.matchesFilter(srv.name) {
			continue
		}
		head := terminal.Muted.Bold(true).Render(srv.name)
		switch {
		case !srv.answered:
			head += "  " + terminal.Spinner(m.frame)
		case srv.err != nil:
			head += "  " + terminal.Badge(terminal.StatusFailed, singleLine(m.cli.Unreachable(srv.err)))
		}
		if len(rows) > 0 {
			rows = append(rows, listRow{})
		}
		rows = append(rows, listRow{text: head})
		if srv.answered && srv.err == nil && len(srv.status.Apps) == 0 {
			rows = append(rows, listRow{text: "  " + terminal.Dim.Render("no apps yet")})
		}
		for _, app := range matchedApps {
			key := appKey{srv.name, app.Name}
			name := terminal.Pad(terminal.Fit(app.Name, nameWidth), nameWidth)
			stateText := m.appRowState(key, app, change)
			rows = append(rows, m.rowTarget(key == m.selected, name+"  "+stateText, width, rowTarget{kind: rowApp, app: key}))
		}
	}
	if filtering && len(rows) == 0 {
		rows = append(rows, listRow{text: terminal.Muted.Render("No matching apps.")})
	} else if len(m.servers) == 0 {
		rows = append(rows, listRow{text: terminal.Muted.Render("Add a server first.")})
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
			tags = append(tags, terminal.Badge(terminal.StatusFailed, singleLine(sv.Error)))
		default:
			if sv.Cloud {
				tags = append(tags, terminal.Muted.Render("cloud"))
			}
			if sv.Tailscale {
				tags = append(tags, terminal.Muted.Render("private network"))
			} else {
				tags = append(tags, terminal.Warning.Render("open to the internet"))
			}
		}
		rows = append(rows, m.rowTarget(s.name == m.selectedServer, terminal.Pad(terminal.Fit(s.name, nameWidth), nameWidth)+"  "+strings.Join(tags, " "), width, rowTarget{kind: rowServer, server: s.name}))
	}
	if len(rows) == 0 && strings.TrimSpace(m.filter) != "" {
		rows = append(rows, listRow{text: terminal.Muted.Render("No matching servers.")})
	} else if len(rows) == 0 {
		rows = append(rows, listRow{text: terminal.Muted.Render("Add a server first.")})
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
	rowW := max(width-2, 10)
	rows := []listRow{
		m.rowTarget(m.selectedCloud == "", terminal.Spread("Account & Plan", cloudBadge(m.cloud, m.cloudLoaded), rowW), width, rowTarget{kind: rowCloud, cloud: ""}),
		m.rowTarget(m.selectedCloud == "@status", terminal.Spread("Status pages", cloudStatusPagesBadge(m.cloud, m.cloudLoaded), rowW), width, rowTarget{kind: rowCloud, cloud: "@status"}),
		m.rowTarget(m.selectedCloud == "@heartbeats", terminal.Spread("Heartbeats", cloudHeartbeatsBadge(m.cloud, m.cloudLoaded), rowW), width, rowTarget{kind: rowCloud, cloud: "@heartbeats"}),
	}
	serverRows := m.cloudServerRows(width)
	if len(serverRows) == 0 {
		return rows
	}
	rows = append(rows, listRow{}, listRow{text: terminal.Muted.Bold(true).Render("Servers")})
	return append(rows, serverRows...)
}

func (m *model) cloudServerRows(width int) []listRow {
	rowW := max(width-2, 10)
	var rows []listRow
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
				tag = terminal.Failed("problem")
			case s.Cloud:
				tag = terminal.Done("live")
			}
			rows = append(rows, m.rowTarget(m.selectedCloud == s.Name, terminal.Spread(s.Name, tag, rowW), width, rowTarget{kind: rowCloud, cloud: s.Name}))
		}
		return rows
	}
	for _, s := range m.servers {
		if !m.matchesFilter(s.name) {
			continue
		}
		tag := terminal.Muted.Render("off")
		if s.answered && s.status.Cloud {
			tag = terminal.Done("live")
		}
		rows = append(rows, m.rowTarget(m.selectedCloud == s.name, terminal.Spread(s.name, tag, rowW), width, rowTarget{kind: rowCloud, cloud: s.name}))
	}
	return rows
}

func cloudBadge(c state.CloudView, loaded bool) string {
	switch {
	case !loaded:
		return terminal.Muted.Render("…")
	case c.SignedIn:
		return terminal.Done(state.CloudPlanShort(c))
	default:
		return terminal.Muted.Render("signed out")
	}
}

func cloudStatusPagesBadge(c state.CloudView, loaded bool) string {
	if !loaded {
		return terminal.Muted.Render("…")
	}
	return terminal.Muted.Render(strconv.Itoa(len(c.StatusPages)))
}

func cloudHeartbeatsBadge(c state.CloudView, loaded bool) string {
	if !loaded {
		return terminal.Muted.Render("…")
	}
	overdue := 0
	for _, hb := range c.Heartbeats {
		if hb.State == "overdue" {
			overdue++
		}
	}
	if overdue > 0 {
		return terminal.Failed(strconv.Itoa(overdue) + " overdue")
	}
	return terminal.Muted.Render(strconv.Itoa(len(c.Heartbeats)))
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

func (m *model) renderActions(actions []detailAction, width int) []listRow {
	widest := 0
	for _, a := range actions {
		widest = max(widest, lipgloss.Width(a.label))
	}
	rows := make([]listRow, 0, len(actions))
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
			target:   rowTarget{kind: rowAction, actionIdx: i, actionKey: a.identity()},
		})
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
	return append(rows, m.renderActions(actions, width)...)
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

func (m *model) scrolledDetailRows(rows []listRow, room int) []listRow {
	if room <= 0 {
		m.detail.top, m.detail.max = 0, 0
		return nil
	}
	m.detail.max = max(len(rows)-room, 0)
	if m.detail.pinned {
		first := min(max(m.detail.offset, 0), m.detail.max)
		m.detail.offset, m.detail.top = first, first
		return rows[first:min(len(rows), first+room)]
	}
	first := 0
	for index, row := range rows {
		if row.selected && index >= room {
			first = index - room + 1
		}
	}
	m.detail.top = first
	return rows[first:min(len(rows), first+room)]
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
	head := terminal.Bold.Render(app.Name) + "   " + terminal.State(app.State())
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
		terminal.Fit(tabRow(appSubTabNames, int(m.appTab)), width),
		rule(width),
		"",
	)

	switch m.appTab {
	case appEnvSubTab:
		return append(lines, m.appEnvFacts()...)
	case appDomainsSubTab:
		return append(lines, m.appDomainsFacts(app)...)
	case appBackupsSubTab:
		return append(lines, m.appBackupsFacts(width)...)
	case appDeploysSubTab:
		return append(lines, m.appDeploysFacts(width)...)
	case appSettingsSubTab:
		return append(lines, m.appSettingsFacts(app)...)
	default:
		return append(lines, m.appOverviewFacts(app, width)...)
	}
}

func (m *model) appEnvFacts() []string {
	entry, ok := m.appEnv[m.selected]
	switch {
	case !ok || (!entry.loaded && entry.asking):
		return []string{terminal.Busy(m.frame, "loading env vars")}
	case entry.err != "":
		return []string{terminal.Failed(singleLine(entry.err))}
	case len(entry.value) == 0:
		return []string{terminal.Muted.Render("No env vars yet.")}
	default:
		return entry.value
	}
}

func (m *model) appDomainsFacts(app daemon.AppStatus) []string {
	entry, ok := m.appDomains[m.selected]
	switch {
	case ok && entry.loaded && entry.err != "":
		return []string{terminal.Failed(singleLine(entry.err))}
	case ok && entry.loaded && len(entry.value) > 0:
		lines := make([]string, 0, len(entry.value))
		for _, d := range entry.value {
			row := d.Domain
			if d.Service != "" && d.Service != "main" {
				row += "  " + terminal.Dim.Render(d.Service)
			}
			lines = append(lines, row)
		}
		return lines
	case len(app.Addresses) > 0:
		lines := make([]string, 0, len(app.Addresses))
		for _, addr := range app.Addresses {
			lines = append(lines, addr+"  "+terminal.Dim.Render("instant"))
		}
		return lines
	case !ok || (!entry.loaded && entry.asking):
		return []string{terminal.Busy(m.frame, "loading domains")}
	default:
		return []string{terminal.Muted.Render("No domains yet.")}
	}
}

func (m *model) appBackupsFacts(width int) []string {
	var lines []string
	if ab, ok := m.appBackups[m.selected]; ok && ab.loaded && ab.err == "" && ab.value.Error == "" {
		var parts []string
		if ab.value.Every != "" {
			parts = append(parts, "every "+ab.value.Every)
		}
		if ab.value.Keep != "" {
			parts = append(parts, "kept "+ab.value.Keep)
		}
		if len(parts) > 0 {
			lines = append(lines, fact("Schedule", strings.Join(parts, ", ")))
		}
		filesText := terminal.Muted.Render("off")
		if ab.value.Files {
			filesText = terminal.Done("on")
		}
		lines = append(lines, fact("Files", filesText), "")
	}
	views, loaded, errText := m.appBackupViews(m.selected)
	switch {
	case !loaded:
		return append(lines, terminal.Busy(m.frame, "loading backups"))
	case errText != "":
		return append(lines, terminal.Failed(singleLine(errText)))
	case len(views) == 0:
		return append(lines, terminal.Muted.Render("No database backups yet."))
	}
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

func (m *model) appDeploysFacts(width int) []string {
	entry, ok := m.appDeploys[m.selected]
	if !ok || !entry.loaded {
		return []string{terminal.Busy(m.frame, "loading deploys")}
	}
	if entry.err != "" {
		return []string{terminal.Failed(singleLine(entry.err))}
	}
	if len(entry.value) == 0 {
		return []string{terminal.Muted.Render("No deploys yet.")}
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
	return strings.Split(terminal.Table([]string{"DEPLOY", "STATE", "WHEN", "WHAT"}, rows, width), "\n")
}

func previewLines(p *state.PreviewView) []string {
	if p == nil || p.Domain == "" {
		return []string{fact("Preview", terminal.Muted.Render("off"))}
	}
	domainText := "*." + p.Domain
	if p.Base != "" {
		domainText += terminal.Muted.Render(" (base " + p.Base + ")")
	}
	lines := []string{fact("Preview", domainText)}
	if p.Problem != "" {
		lines = append(lines, fact("", terminal.Warning.Render(singleLine(p.Problem))))
	}
	for _, item := range p.Items {
		urlStr := item.Domain
		if urlStr != "" && !strings.HasPrefix(urlStr, "http://") && !strings.HasPrefix(urlStr, "https://") {
			urlStr = "https://" + urlStr
		}
		detail := item.Branch
		if urlStr != "" {
			detail += "  " + lipgloss.NewStyle().Hyperlink(urlStr).Render(urlStr)
		}
		if item.Running {
			detail += "  " + terminal.Done("running")
		} else {
			detail += "  " + terminal.Muted.Render("stopped")
		}
		lines = append(lines, fact("", detail))
	}
	return lines
}

func (m *model) appSettingsFacts(app daemon.AppStatus) []string {
	entry, ok := m.appSettings[m.selected]
	switch {
	case !ok || (!entry.loaded && entry.asking):
		pw := terminal.Muted.Render("off")
		if app.Password {
			pw = "on"
		}
		return []string{fact("Password", pw), fact("Follow", terminal.Busy(m.frame, "loading"))}
	case entry.err != "":
		return []string{terminal.Failed(singleLine(entry.err))}
	}
	pw := terminal.Muted.Render("off")
	if entry.value.Password.Enabled {
		pw = "user " + entry.value.Password.User
	}
	follow := state.FollowLabel(entry.value.Follow)
	if follow == "off" {
		follow = terminal.Muted.Render(follow)
	}
	lines := []string{
		fact("Password", pw),
		fact("Follow", follow),
	}
	if entry.value.Follow.Problem != "" {
		lines = append(lines, fact("", terminal.Warning.Render(singleLine(entry.value.Follow.Problem))))
	}
	if app.PreviewOf == "" {
		lines = append(lines, previewLines(entry.value.Preview)...)
	}
	netNames := make([]string, 0, len(entry.value.Networks))
	for _, n := range entry.value.Networks {
		netNames = append(netNames, n.Name)
	}
	lines = append(lines, fact("Networks", joinOrMuted(netNames, "not shared")))
	for _, e := range entry.value.Errors {
		lines = append(lines, fact("", terminal.Warning.Render(singleLine(e))))
	}
	return lines
}

func (m *model) appOverviewFacts(app daemon.AppStatus, width int) []string {
	var lines []string
	switch {
	case app.Stopped:
		lines = append(lines, terminal.Wrap(terminal.Muted.Render(app.Name+" is stopped."), width)...)
		lines = append(lines, "")
	case !app.Running:
		lines = append(lines, terminal.Hang(terminal.Failed(""), app.Name+" crashed. Open Logs to see why.", width)...)
		lines = append(lines, "")
	}
	urlText := terminal.Muted.Render("none")
	if len(app.Addresses) > 0 {
		urlText = lipgloss.NewStyle().Hyperlink(app.Addresses[0]).Render(app.Addresses[0])
	}
	source := state.AppSourceLabel(app.Origin, app.Catalog, app.Version)
	if source == "laptop" {
		source = terminal.Muted.Render(source)
	}
	lines = append(lines,
		fact("Server", m.selected.server),
		fact("URL", urlText),
		fact("Source", source),
	)
	if app.PreviewOf != "" {
		lines = append(lines, fact("Preview of", app.PreviewOf))
	}
	s, _ := m.serverNamed(m.selected.server)
	return append(lines, needSection(s.status.AllNeeds(s.name), width)...)
}

func (m *model) unreachableEmptyLines(down []server, width int) []string {
	title := "Cannot reach " + down[0].name + "."
	if len(down) > 1 {
		title = "Cannot reach your servers."
	}
	lines := []string{
		terminal.Bold.Render(title),
		rule(width),
		"",
	}
	for i, s := range down {
		if i > 0 {
			lines = append(lines, "")
		}
		if len(down) > 1 {
			lines = append(lines, terminal.Bold.Render(s.name)+"  "+terminal.Badge(terminal.StatusFailed, singleLine(m.cli.Unreachable(s.err))))
		}
		lines = append(lines, terminal.Wrap(s.err.Error(), width)...)
	}
	return lines
}

func (m *model) emptyLines(width int) []string {
	if m.selected.server != "" {
		if s, ok := m.serverNamed(m.selected.server); ok && s.err != nil {
			return m.unreachableEmptyLines([]server{s}, width)
		}
	}
	var down []server
	for _, s := range m.servers {
		if !s.answered {
			return []string{terminal.Spinner(m.frame) + " Asking your servers what runs there."}
		}
		if s.err != nil {
			down = append(down, s)
		}
	}
	if len(down) > 0 {
		return m.unreachableEmptyLines(down, width)
	}
	if len(m.servers) == 0 {
		return []string{
			terminal.Bold.Render("Add a server first."),
			rule(width),
			"",
			terminal.Muted.Render("Create one or connect one you already have:"),
			"",
			"  " + terminal.Accent.Render(build.Name+" server create"),
			"  " + terminal.Accent.Render(build.Name+" server add root@<ip>"),
		}
	}
	return []string{
		terminal.Bold.Render("No apps yet."),
		rule(width),
		"",
		terminal.Muted.Render("Deploy one from its folder:"),
		"",
		"  " + terminal.Accent.Render(build.Name+" app deploy --app my-app --server "+m.servers[0].name),
	}
}

func (m *model) serverFacts(width int) []string {
	s, ok := m.serverNamed(m.selectedServer)
	switch {
	case !ok:
		return []string{
			terminal.Bold.Render("Add a server first."),
			rule(width),
			"",
			terminal.Muted.Render("Create a new server or connect one you already have."),
		}
	case !s.answered:
		return []string{terminal.Bold.Render(s.name), "", rule(width), "", terminal.Busy(m.frame, "asking "+s.name)}
	case s.err != nil:
		lines := []string{
			terminal.Bold.Render(s.name) + "   " + terminal.Badge(terminal.StatusFailed, singleLine(m.cli.Unreachable(s.err))),
			"",
			terminal.Fit(tabRow(serverSubTabNames, int(m.serverTab)), width),
			rule(width),
			"",
		}
		return append(lines, terminal.Wrap(s.err.Error(), width)...)
	}
	sv := m.serverView(s)
	lines := []string{
		terminal.Bold.Render(sv.Name) + "   " + terminal.Badge(terminal.StatusLive, "online") + "  " + terminal.Muted.Render(build.Name+" "+sv.Version),
		"",
		terminal.Fit(tabRow(serverSubTabNames, int(m.serverTab)), width),
		rule(width),
		"",
	}

	switch m.serverTab {
	case serverTopSubTab:
		return append(lines, m.serverTopFacts(width)...)
	case serverHistorySubTab:
		return append(lines, m.serverHistoryFacts(width)...)
	case serverAccessSubTab:
		return append(lines, m.serverAccessFacts()...)
	case serverSettingsSubTab:
		return append(lines, m.serverSettingsFacts(sv)...)
	default:
		return append(lines, m.serverOverviewFacts(s, sv, width)...)
	}
}

func (m *model) serverTopFacts(width int) []string {
	entry, ok := m.serverTop[m.selectedServer]
	switch {
	case !ok || (!entry.loaded && entry.asking):
		return []string{terminal.Busy(m.frame, "loading live stats")}
	case entry.err != "":
		return []string{terminal.Failed(singleLine(entry.err))}
	}
	top := entry.value
	lines := []string{
		fact("CPU", styleTopPercent(top.CPU)),
		fact("Load", human.Load(top.Load1, top.CPUs)),
		fact("Memory", highlightTopPercent(human.Usage(top.MemUsed, top.MemTotal, top.MemPercent), top.MemPercent)),
		fact("Disk", highlightTopPercent(human.Usage(top.DiskUsed, top.DiskTotal, top.DiskPercent), top.DiskPercent)),
	}
	if len(top.Apps) == 0 {
		return append(lines, "", terminal.Muted.Render("No apps running."))
	}
	rows := make([][]string, 0, len(top.Apps))
	for _, app := range top.Apps {
		containers := strconv.Itoa(app.Containers)
		if app.Containers == 0 {
			containers = terminal.Muted.Render(containers)
		}
		rows = append(rows, []string{
			app.Name,
			containers,
			styleTopPercent(app.CPU),
			highlightTopPercent(human.AppMem(app.MemUsed, app.MemLimit, app.MemPercent), app.MemPercent),
			human.DiskSize(app.DiskUsed),
		})
	}
	lines = append(lines, "")
	return append(lines, strings.Split(terminal.Table([]string{"APP", "RUNNING", "CPU", "MEMORY", "DISK"}, rows, width), "\n")...)
}

func formatHistoryRow(h state.HistoryEntryView, now time.Time) []string {
	when := h.Ago
	if when == "" && !h.At.IsZero() {
		when = human.Ago(h.At, now)
	}
	appCell := cmp.Or(h.App, terminal.Muted.Render("–"))
	actionCell := h.Action
	detail := h.Detail
	if h.OK {
		if detail != "" {
			detail = terminal.Muted.Render(detail)
		}
		return []string{terminal.Muted.Render(when), h.Who, appCell, actionCell, detail}
	}
	actionCell = terminal.Danger.Render(h.Action)
	if h.Error != "" {
		if detail != "" {
			detail += " · " + h.Error
		} else {
			detail = h.Error
		}
	}
	if detail != "" {
		detail = terminal.Danger.Render(detail)
	}
	return []string{terminal.Muted.Render(when), h.Who, appCell, actionCell, detail}
}

func (m *model) serverHistoryFacts(width int) []string {
	entry, ok := m.serverHistory[m.selectedServer]
	switch {
	case !ok || (!entry.loaded && entry.asking):
		return []string{terminal.Busy(m.frame, "loading history")}
	case entry.err != "":
		return []string{terminal.Failed(singleLine(entry.err))}
	case len(entry.value) == 0:
		return []string{terminal.Muted.Render("No changes yet.")}
	}
	now := time.Now()
	rows := make([][]string, 0, len(entry.value))
	for _, h := range entry.value {
		rows = append(rows, formatHistoryRow(h, now))
	}
	return strings.Split(terminal.Table([]string{"WHEN", "WHO", "APP", "ACTION", "DETAIL"}, rows, width), "\n")
}

func (m *model) serverAccessFacts() []string {
	entry, ok := m.serverAccess[m.selectedServer]
	switch {
	case !ok || (!entry.loaded && entry.asking):
		return []string{terminal.Busy(m.frame, "loading access")}
	case entry.err != "":
		return []string{terminal.Failed(singleLine(entry.err))}
	}
	keyNames := make([]string, 0, len(entry.value.Keys))
	for _, k := range entry.value.Keys {
		if name := cmp.Or(k.Name, k.Fingerprint); name != "" {
			keyNames = append(keyNames, name)
		}
	}
	regNames := make([]string, 0, len(entry.value.Registries))
	for _, r := range entry.value.Registries {
		regNames = append(regNames, r.Registry)
	}
	netNames := make([]string, 0, len(entry.value.Networks))
	for _, n := range entry.value.Networks {
		netNames = append(netNames, n.Name)
	}
	lines := []string{
		fact("Keys", joinOrMuted(keyNames, "none")),
		fact("Alerts", joinOrMuted(entry.value.Alerts, "none")),
		fact("Registries", joinOrMuted(regNames, "public only")),
		fact("Networks", joinOrMuted(netNames, "not shared")),
	}
	for _, e := range entry.value.Errors {
		lines = append(lines, fact("", terminal.Warning.Render(singleLine(e))))
	}
	return lines
}

func (m *model) serverSettingsFacts(sv state.ServerView) []string {
	version := sv.Version
	if sv.Outdated {
		version += terminal.Muted.Render(" → " + sv.Latest)
	} else {
		version += terminal.Muted.Render(" (up to date)")
	}
	lines := []string{fact("Version", version)}
	entry, ok := m.serverBucket[m.selectedServer]
	switch {
	case !ok || (!entry.loaded && entry.asking):
		return append(lines, fact("Bucket", terminal.Busy(m.frame, "loading")))
	case entry.err != "":
		return append(lines, fact("Bucket", terminal.Failed(singleLine(entry.err))))
	}
	bucketText := terminal.Muted.Render("none")
	if entry.value.Name != "" {
		lockNote := " (lock off)"
		if entry.value.Locked {
			lockNote = " (locked)"
		}
		bucketText = entry.value.Name + terminal.Muted.Render(lockNote)
	}
	keyText := terminal.Muted.Render("none")
	if entry.value.KeyConfirmed {
		keyText = terminal.Done("confirmed")
	} else if entry.value.KeyPublic != "" {
		keyText = terminal.Warning.Render("key not saved yet")
	}
	lines = append(lines,
		fact("Destination", state.BackupDestination(entry.value, sv.Cloud)),
		fact("Bucket", bucketText),
		fact("Key", keyText),
	)
	if entry.value.Error != "" {
		lines = append(lines, fact("", terminal.Failed(singleLine(entry.value.Error))))
	}
	return lines
}

func (m *model) serverOverviewFacts(s server, sv state.ServerView, width int) []string {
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
	tailscaleText := terminal.Done("on") + terminal.Muted.Render(" (private network)")
	if !sv.Tailscale {
		tailscaleText = terminal.Badge(terminal.StatusFailed, "off") + terminal.Muted.Render(" (open to the internet)")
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
	lines := []string{
		fact("Tailscale", tailscaleText),
		fact("Tunnel", tunnelText),
		fact("Cloud", cloudText),
		fact("Apps", apps),
	}
	if sv.Outdated {
		lines = append(lines, fact("Update", terminal.Warning.Render(sv.Version+" → "+sv.Latest)))
	}
	return append(lines, needSection(s.status.AllNeeds(s.name), width)...)
}

func styleTopPercent(value float64) string {
	text := human.Percent(value)
	switch human.UsageLevel(value) {
	case 2:
		return terminal.Danger.Render(text)
	case 1:
		return terminal.Warning.Render(text)
	}
	return text
}

func highlightTopPercent(text string, pct float64) string {
	if text == "-" {
		return terminal.Muted.Render(text)
	}
	if human.UsageLevel(pct) > 0 {
		return strings.Replace(text, "("+human.Percent(pct)+")", "("+styleTopPercent(pct)+")", 1)
	}
	return text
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
		return append(head, terminal.Spinner(m.frame)+" Checking backups for "+key.app+" on "+key.server+"…")
	case backupsErr != "":
		return append(head, terminal.Hang(terminal.Failed(""), backupsErr, width)...)
	case len(allViews) == 0:
		msg := key.app + " has no database " + build.Name + " can back up: no SQLite file saved yet, no Postgres, MySQL, MariaDB, MongoDB or ClickHouse service."
		return append(head, terminal.Wrap(terminal.Muted.Render(msg), width)...)
	}
	views := m.filterBackupViews(allViews)
	if len(views) == 0 {
		return append(head, terminal.Muted.Render("No backups in "+m.backupFilterName()+"."))
	}
	lines := head
	for i, bv := range views {
		if i > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, backupDatabaseLines(bv, width)...)
	}
	return lines
}

func backupDatabaseLines(bv state.BackupView, width int) []string {
	title := terminal.Bold.Render(bv.Database)
	if bv.Kind != "" {
		title += "  " + terminal.Dim.Render(bv.Kind)
	}
	if bv.Where != "" {
		title += "  " + terminal.Muted.Render("["+bv.Where+"]")
	}
	lines := []string{title}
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
		lines = append(lines, snapshotTableLines(bv, width)...)
	}
	if len(bv.Checks) > 0 {
		lines = append(lines, "")
		lines = append(lines, checkTableLines(bv.Checks, width)...)
	}
	return lines
}

func snapshotTableLines(bv state.BackupView, width int) []string {
	rows := make([][]string, 0, len(bv.Snapshots)+len(bv.Undos))
	for _, snap := range bv.Snapshots {
		checked := ""
		if snap.Checked {
			checked = terminal.Done("checked")
		}
		rows = append(rows, []string{snap.ID, terminal.Muted.Render(snap.Ago), terminal.Muted.Render(human.DiskSize(snap.Size)), snap.Where, checked})
	}
	for _, u := range bv.Undos {
		rows = append(rows, []string{"undo-" + u.ID, terminal.Muted.Render(u.Ago), "", "undo", ""})
	}
	return strings.Split(terminal.Table([]string{"ID", "TAKEN", "SIZE", "WHERE", "CHECK"}, rows, width), "\n")
}

func checkTableLines(checks []state.CheckView, width int) []string {
	rows := make([][]string, 0, len(checks))
	for _, c := range checks {
		result := terminal.Badge(terminal.StatusOK, "restored")
		if c.Error != "" {
			result = terminal.Badge(terminal.StatusFailed, singleLine(c.Error))
		}
		rows = append(rows, []string{terminal.Muted.Render(c.Ago), c.Backup, result})
	}
	return strings.Split(terminal.Table([]string{"CHECKED", "BACKUP", "RESULT"}, rows, width), "\n")
}

func (m *model) catalogPane(width int) []listRow {
	title := cmp.Or(m.selectedCat, "All")
	head := []string{
		terminal.Bold.Render("Catalog · " + title),
		rule(width),
		"",
	}
	switch {
	case m.catalogErr != "":
		return plainRows(append(head, terminal.Failed(singleLine(m.catalogErr))))
	case !m.catalogLoaded:
		return plainRows(append(head, terminal.Spinner(m.frame)+" Loading catalog…"))
	}
	actions := m.catalogActions()
	if len(actions) == 0 {
		return plainRows(append(head, terminal.Muted.Render("No apps in this category.")))
	}
	head[0] = terminal.Spread(terminal.Bold.Render("Catalog · "+title), terminal.Muted.Render(human.Counted(len(actions), "app", "apps")), width)
	return append(plainRows(head), m.renderActions(actions, width)...)
}

func (m *model) cloudSectionHead(title string, width int) ([]string, bool) {
	lines := []string{
		terminal.Bold.Render(title),
		rule(width),
		"",
	}
	if m.cloud.Error != "" {
		lines = append(lines, terminal.Failed(singleLine(m.cloud.Error)), "")
	}
	if !m.cloud.SignedIn {
		msg := cmp.Or(m.cloud.Message, "Not signed in to "+build.Name+" cloud.")
		return append(lines, terminal.Wrap(terminal.Muted.Render(msg), width)...), false
	}
	return lines, true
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
	switch m.selectedCloud {
	case "@status":
		return m.cloudStatusPagesFacts(width)
	case "@heartbeats":
		return m.cloudHeartbeatsFacts(width)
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
		lines = append(lines, terminal.Failed(singleLine(m.cloud.Error)), "")
	}
	lines = append(lines, terminal.Bold.Render("Account & Plan"))
	lines = append(lines, m.cloudAccountLines(width)...)
	lines = append(lines, "", terminal.Bold.Render("Connected servers"))
	if len(m.cloud.Servers) == 0 {
		lines = append(lines, terminal.Muted.Render("No servers yet."))
	} else {
		rows := make([][]string, 0, len(m.cloud.Servers))
		for _, s := range m.cloud.Servers {
			rows = append(rows, []string{
				s.Name,
				cloudServerStatusText(s),
				terminal.Muted.Render(state.CloudDomainSummary(s.Domains)),
			})
		}
		lines = append(lines, strings.Split(terminal.Table([]string{"SERVER", "LAST REPORT", "UPTIME"}, rows, width), "\n")...)
	}
	lines = append(lines, cloudOutagesLines(m.cloud.SignedIn, m.cloud.Error, m.cloud.Outages, "All clear. Every server and site is up.", width)...)
	if m.cloud.SignedIn {
		lines = append(lines, cloudBackupsSummaryLines(m.cloud.Backups, m.cloud.KeepBackups, width)...)
	}
	return lines
}

func (m *model) cloudAccountLines(width int) []string {
	if !m.cloud.SignedIn {
		msg := cmp.Or(m.cloud.Message, "Not signed in to "+build.Name+" cloud.")
		return terminal.Wrap(terminal.Muted.Render(msg), width)
	}
	lines := []string{
		fact("Signed in as", m.cloud.Mail),
		fact("Plan", state.CloudPlanLabel(m.cloud)),
	}
	used := cmp.Or(m.cloud.StorageBytes, m.cloud.Storage)
	limit := cmp.Or(m.cloud.StorageLimitBytes, m.cloud.StorageLimit)
	if limit <= 0 {
		return lines
	}
	storage := human.Size(float64(used)) + " / " + human.Size(float64(limit))
	if m.cloud.KeepBackups > 0 {
		storage += terminal.Muted.Render(fmt.Sprintf(" · %dd lock", m.cloud.KeepBackups))
	}
	return append(lines, fact("Locked storage", storage))
}

func cloudDomainRow(dom state.GroupedCloudDomain, width int) []string {
	name := dom.Name
	if dom.HasWWW {
		name += " " + terminal.Muted.Render("+ www")
	}
	status := terminal.Failed(dom.Note)
	if dom.OK {
		status = terminal.Done(dom.Note)
	}
	uptime := "–"
	switch {
	case dom.Uptime != nil && width >= 100:
		uptime = state.FormatUptimeWindows(dom.Uptime)
	case dom.Uptime != nil:
		uptime = state.FormatUptime(dom.Uptime)
	}
	return []string{name, status, terminal.Muted.Render(uptime)}
}

func (m *model) cloudServerFacts(srv state.CloudServerView, width int) []string {
	grouped := state.GroupCloudDomains(srv.Domains)
	lines := []string{
		terminal.Bold.Render(srv.Name + " · Server offline alerts"),
		rule(width),
		"",
	}
	if m.cloud.Error != "" {
		lines = append(lines, terminal.Failed(singleLine(m.cloud.Error)), "")
	}
	lines = append(lines, terminal.Wrap(terminal.Muted.Render("Checks in with "+build.Name+" cloud every minute. If this server goes down or loses network, you'll hear within minutes."), width)...)
	lines = append(lines, "", fact("Last report", cloudServerStatusText(srv)))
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
			rows = append(rows, cloudDomainRow(dom, width))
		}
		lines = append(lines, strings.Split(terminal.Table([]string{"SITE", "LAST CHECK", "UPTIME"}, rows, width), "\n")...)
	}
	lines = append(lines, cloudOutagesLines(m.cloud.SignedIn, m.cloud.Error, state.FilterCloudOutages(m.cloud.Outages, srv.Name), "All clear. No outages on "+srv.Name+".", width)...)
	lines = append(lines, cloudBackupsSummaryLines(state.FilterCloudBackups(m.cloud.Backups, srv.Name), m.cloud.KeepBackups, width)...)
	return lines
}

func (m *model) cloudStatusPagesFacts(width int) []string {
	lines, ok := m.cloudSectionHead(build.Name+" cloud · Status pages", width)
	if !ok {
		return lines
	}
	lines = append(lines, terminal.Wrap(terminal.Muted.Render("Share one link to show live uptime for your sites."), width)...)
	if len(m.cloud.StatusPages) == 0 {
		return append(lines, "", terminal.Muted.Render("No status pages yet."))
	}
	rows := make([][]string, 0, len(m.cloud.StatusPages))
	for _, p := range m.cloud.StatusPages {
		title := cmp.Or(p.Title, terminal.Muted.Render("–"))
		domains := joinOrMuted(p.Domains, "none")
		st := terminal.Muted.Render("off")
		if p.Enabled {
			st = terminal.Done("public")
		}
		pageURL := terminal.Muted.Render("–")
		if p.URL != "" {
			pageURL = lipgloss.NewStyle().Hyperlink(p.URL).Render(p.URL)
		}
		rows = append(rows, []string{p.Slug, title, domains, st, pageURL})
	}
	lines = append(lines, "")
	return append(lines, strings.Split(terminal.Table([]string{"NAME", "TITLE", "DOMAINS", "STATE", "URL"}, rows, width), "\n")...)
}

func (m *model) cloudHeartbeatsFacts(width int) []string {
	lines, ok := m.cloudSectionHead(build.Name+" cloud · Heartbeats", width)
	if !ok {
		return lines
	}
	lines = append(lines, terminal.Wrap(terminal.Muted.Render("Your scheduled jobs check in on time. If one is late, you get an alert."), width)...)
	if len(m.cloud.Heartbeats) == 0 {
		return append(lines, "", terminal.Muted.Render("No heartbeats yet."))
	}
	now := time.Now()
	rows := make([][]string, 0, len(m.cloud.Heartbeats))
	for _, hb := range m.cloud.Heartbeats {
		every := human.HeartbeatSchedule(hb.EverySeconds, hb.GraceSeconds)
		st := terminal.Done("ok")
		switch hb.State {
		case "overdue":
			st = terminal.Failed("overdue")
		case "waiting":
			st = terminal.Muted.Render("waiting")
		}
		lastPing := terminal.Muted.Render("never")
		if hb.LastPing != nil && !hb.LastPing.IsZero() {
			lastPing = terminal.Muted.Render(human.Ago(*hb.LastPing, now))
		}
		rows = append(rows, []string{hb.Name, every, st, lastPing})
	}
	lines = append(lines, "")
	return append(lines, strings.Split(terminal.Table([]string{"NAME", "EVERY", "STATE", "LAST PING"}, rows, width), "\n")...)
}

func cloudServerStatusText(s state.CloudServerView) string {
	switch {
	case s.Error != "":
		return terminal.Failed(singleLine(s.Error))
	case s.Silent:
		return terminal.Failed(state.CloudServerState(s))
	case s.Cloud:
		return terminal.Done(state.CloudServerState(s))
	default:
		return terminal.Muted.Render("not connected")
	}
}

func outageDetail(o state.CloudOutageView, now time.Time) string {
	detail := state.CloudOutageTarget(o.Server, o.Domain)
	if o.Reason != "" {
		detail += " · " + o.Reason
	}
	var ended time.Time
	if !o.Active && o.EndedAt != nil {
		ended = *o.EndedAt
	}
	if when := state.OutageTime(o.StartedAt, ended, now); when != "" {
		return detail + " (" + when + ")"
	}
	return detail
}

func cloudOutagesLines(signedIn bool, errText string, outages []state.CloudOutageView, emptyText string, width int) []string {
	lines := []string{"", terminal.Bold.Render("Outages")}
	if !signedIn || errText != "" {
		return append(lines, terminal.Muted.Render("Could not check."))
	}
	if len(outages) == 0 {
		return append(lines, terminal.Muted.Render(emptyText))
	}
	now := time.Now()
	for _, wantActive := range []bool{true, false} {
		for _, o := range outages {
			if o.Active != wantActive {
				continue
			}
			prefix := terminal.Done("resolved")
			if o.Active {
				prefix = terminal.Failed("")
			}
			lines = append(lines, terminal.Hang(prefix, outageDetail(o, now), width)...)
		}
	}
	return lines
}

func cloudBackupsSummaryLines(backups []state.CloudBackupView, keepDays, width int) []string {
	lines := []string{"", terminal.Bold.Render("Locked off-site backups")}
	lines = append(lines, terminal.Wrap(terminal.Muted.Render("Encrypted database copies stored safely in "+build.Name+" cloud. Even someone with full server access cannot delete them. View and restore them in the Backups tab."), width)...)
	lines = append(lines,
		fact("Stored copies", strconv.Itoa(len(backups))),
		fact("Databases", strconv.Itoa(state.CountCloudBackupApps(backups))),
	)
	if keepDays > 0 {
		lines = append(lines, fact("Lock period", strconv.Itoa(keepDays)+" days"))
	}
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
		stateText = terminal.Muted.Render(r.stopText())
	case r.ended && r.err != nil:
		stateText = terminal.Badge(terminal.StatusFailed, "failed")
	case r.ended:
		stateText = terminal.Badge(terminal.StatusOK, "done")
	}
	if r.find != "" && r.found < 0 {
		stateText = terminal.Warn("No match for " + r.find)
	}
	inner := max(width-4, 1)
	room := max(maxRows-4, 3)
	var body []string
	for index := len(r.lines) - 1 - r.scroll; index >= 0 && len(body) < room; index-- {
		body = append(drawn(r.lines[index], index == r.found, inner), body...)
	}
	if len(r.lines) == 0 && !r.ended {
		body = []string{terminal.Spinner(m.frame) + " " + terminal.Muted.Render("waiting for output…")}
	}
	lines := body[max(len(body)-room, 0):]
	if r.ended {
		lines = append(lines, "", r.result())
	}
	title := terminal.Spread(terminal.Accent.Render(r.line), stateText, inner)
	return modal(title, lines, width)
}

func drawn(line string, found bool, width int) []string {
	styled := outputLine(line)
	if found {
		styled = terminal.Accent.Reverse(true).Render(ansi.Strip(styled))
	}
	return terminal.Wrap(styled, width)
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

func recentRunLines(lines []string, inner, room int) []string {
	var recent []string
	for index := len(lines) - 1; index >= 0 && len(recent) < room; index-- {
		wrapped := terminal.Wrap(outputLine(lines[index]), inner)
		recent = append(wrapped, recent...)
	}
	if len(recent) > room {
		recent = recent[len(recent)-room:]
	}
	return recent
}

func (m *model) askingOverlay(width, bodyRows int) (string, overlayMeta) {
	meta := overlayMeta{helpDocsLine: -1}
	inner := max(width-4, 1)
	question, rows, _ := strings.Cut(m.asking.part.View().Content, "\n")
	qLines := terminal.Wrap(question, inner)
	var rowLines []string
	if rows != "" {
		rowLines = strings.Split(rows, "\n")
	}
	var lines []string
	if m.asking.preview != "" {
		lines = append(lines, terminal.Wrap(terminal.Accent.Render("$ "+m.asking.preview), inner)...)
		lines = append(lines, rule(inner))
	}
	if m.asking.run != nil && len(m.asking.run.lines) > 0 {
		promptHeight := len(qLines) + len(rowLines)
		room := max(bodyRows-6-len(lines)-promptHeight, 3)
		lines = append(lines, recentRunLines(m.asking.run.lines, inner, room)...)
		lines = append(lines, rule(inner))
	}
	lines = append(lines, qLines...)
	if len(rowLines) > 0 {
		if p, ok := m.asking.part.(*terminal.Picker); ok && len(p.Choices) > 0 && !strings.HasPrefix(strings.TrimSpace(ansi.Strip(rowLines[0])), "nothing has ") {
			meta.pickerStartLine = len(lines)
			meta.pickerCount = len(rowLines)
		}
		lines = append(lines, rowLines...)
	}
	return modal(m.asking.title, lines, width), meta
}

func (m *model) helpOverlay(width, bodyRows int) (string, overlayMeta) {
	meta := overlayMeta{helpDocsLine: -1}
	lines := m.helpLines()
	room := max(bodyRows-4, 3)
	m.helpMax = max(len(lines)-room, 0)
	first := min(max(m.helpScroll, 0), m.helpMax)
	m.helpScroll = first
	visible := lines[first:min(len(lines), first+room)]
	for i, line := range visible {
		if strings.HasPrefix(ansi.Strip(line), "Docs:") {
			meta.helpDocsLine = i
			break
		}
	}
	title := "Keys"
	if m.helpMax > 0 {
		title = fmt.Sprintf("Keys (%d-%d of %d)", first+1, first+len(visible), len(lines))
	}
	return modal(title, visible, width), meta
}

func (m *model) overlay(bodyRows int) (string, overlayMeta) {
	meta := overlayMeta{helpDocsLine: -1}
	if !m.overlayVisible() {
		return "", meta
	}
	width := min(m.width-4, 96)
	switch {
	case m.asking != nil:
		return m.askingOverlay(width, bodyRows)
	case m.help:
		return m.helpOverlay(width, bodyRows)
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
	if m.asking != nil && !m.overlayVisible() {
		return terminal.Warn(m.overlayResizeHint())
	}
	if m.message != "" {
		return singleLine(m.message)
	}
	r := m.background
	if r == nil {
		return ""
	}
	if r.ended {
		return singleLine(r.result()) + terminal.Muted.Render(" · press w to view")
	}
	if len(r.pending) > 0 {
		return terminal.Warn(singleLine(r.line) + " needs an answer, press w")
	}
	line := terminal.Spinner(m.frame) + " " + singleLine(r.line)
	if said := r.lines; len(said) > 0 {
		line += terminal.Muted.Render(" · " + singleLine(said[len(said)-1]))
	}
	return line + terminal.Took(time.Since(r.since))
}

func (m *model) keys(width int) []string {
	switch {
	case m.asking != nil && !m.overlayVisible():
		return terminal.KeyLines(width, "esc", "cancel")
	case m.asking != nil:
		return m.askingKeys(width)
	case m.help:
		return terminal.KeyLines(width, "↑/↓", "scroll", "esc/q/?", "close")
	case m.shown() && m.run.find != "" && m.run.changes():
		return terminal.KeyLines(width, "↑/↓", "scroll", "n", "next", "/", "find", "ctrl+c", "stop watching", "esc", "clear")
	case m.shown() && m.run.find != "":
		return terminal.KeyLines(width, "↑/↓", "scroll", "n", "next", "/", "find", "esc", "clear")
	case m.shown() && m.run.changes():
		return terminal.KeyLines(width, "↑/↓", "scroll", "/", "find", "ctrl+c", "stop watching", "esc", "back")
	case m.shown():
		return terminal.KeyLines(width, "↑/↓", "scroll", "/", "find", "esc/q", "close")
	case m.filtering:
		return terminal.KeyLines(width, "type", "filter", "enter", "done", "esc", "clear")
	case m.focusDetail:
		return detailFooter(width, m.hasSubTabs())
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
		terminal.Muted.Render("Press ctrl+k to run any "+build.Name+" command."),
		terminal.Muted.Render("Press / to filter the list or search output."),
		terminal.Muted.Render("Refreshes every "+human.Duration(refreshEvery)+"."))
}

func fact(label, value string) string {
	return terminal.Muted.Render(terminal.Pad(label, 13)) + value
}

func joinOrMuted(items []string, empty string) string {
	if len(items) == 0 {
		return terminal.Muted.Render(empty)
	}
	return strings.Join(items, ", ")
}

func deployName(number int) string {
	return "v" + strconv.Itoa(number)
}

package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/ui/terminal"
)

type rect struct {
	x, y, w, h int
}

func (r rect) contains(x, y int) bool {
	return r.w > 0 && r.h > 0 && x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h
}

type rowKind int

const (
	rowNone rowKind = iota
	rowApp
	rowServer
	rowCatalog
	rowCloud
	rowSubTab
	rowAction
	rowBackupFilter
)

type rowTarget struct {
	kind      rowKind
	app       appKey
	server    string
	catalog   string
	cloud     string
	actionIdx int
	actionKey string
}

type tabHit struct {
	box rect
	tab tab
}

type subTabHit struct {
	box   rect
	index int
}

type backupFilterHit struct {
	box   rect
	index int
}

type masterHit struct {
	box    rect
	target rowTarget
}

type actionHit struct {
	box       rect
	actionIdx int
	actionKey string
}

type pickerHit struct {
	box rect
	row int
}

type hitMap struct {
	tabRects          []tabHit
	subTabRects       []subTabHit
	backupFilterRects []backupFilterHit
	masterPane        rect
	detailPane        rect
	masterRects       []masterHit
	actionRects       []actionHit
	overlayRect       rect
	pickerRects       []pickerHit
	helpDocsRect      rect
}

func (m *model) clearOverlayHits() {
	m.hits.overlayRect = rect{}
	m.hits.pickerRects = nil
	m.hits.helpDocsRect = rect{}
}

func (m *model) clearPaneHits() {
	m.hits.subTabRects = nil
	m.hits.backupFilterRects = nil
	m.hits.masterPane = rect{}
	m.hits.detailPane = rect{}
	m.hits.masterRects = nil
	m.hits.actionRects = nil
	m.clearOverlayHits()
}

func (m *model) clicked(msg tea.MouseClickMsg) tea.Cmd {
	if msg.Button != tea.MouseLeft {
		return nil
	}
	x, y := msg.X, msg.Y

	if m.asking != nil || m.help || m.shown() {
		return m.clickedOverlay(x, y)
	}

	m.filtering = false

	for _, hit := range m.hits.tabRects {
		if hit.box.contains(x, y) {
			return m.selectTab(hit.tab)
		}
	}
	for _, hit := range m.hits.subTabRects {
		if hit.box.contains(x, y) {
			return m.clickSubTab(hit.index)
		}
	}
	for _, hit := range m.hits.backupFilterRects {
		if !hit.box.contains(x, y) {
			continue
		}
		if hit.index >= 0 && hit.index < len(backupFilterNames) {
			m.backupFilter = hit.index
			m.message = terminal.Muted.Render("Backups filter: " + m.backupFilterName())
		}
		return nil
	}
	for _, hit := range m.hits.masterRects {
		if hit.box.contains(x, y) {
			return m.selectMasterTarget(hit.target)
		}
	}
	for _, hit := range m.hits.actionRects {
		if hit.box.contains(x, y) {
			m.focusDetail = true
			m.actionIdx = hit.actionIdx
			m.actionKey = hit.actionKey
			return m.runDetailAction("")
		}
	}
	return nil
}

func (m *model) clickedOverlay(x, y int) tea.Cmd {
	if !m.hits.overlayRect.contains(x, y) {
		switch {
		case m.asking != nil:
			return m.answer(tea.KeyPressMsg{Code: tea.KeyEscape})
		case m.help:
			m.closeHelp()
			return nil
		default:
			return m.backKey("")
		}
	}
	if m.asking != nil {
		return m.clickedPicker(x, y)
	}
	if m.help && m.hits.helpDocsRect.contains(x, y) {
		m.closeHelp()
		return m.openDocs("")
	}
	return nil
}

func (m *model) clickedPicker(x, y int) tea.Cmd {
	p, ok := m.asking.part.(*terminal.Picker)
	if !ok {
		return nil
	}
	for _, hit := range m.hits.pickerRects {
		if !hit.box.contains(x, y) {
			continue
		}
		if p.PickVisible(hit.row) {
			return m.answer(tea.KeyPressMsg{Code: tea.KeyEnter})
		}
		return nil
	}
	return nil
}

func (m *model) clickSubTab(index int) tea.Cmd {
	switch m.tab {
	case appsTab:
		if index >= 0 && index < len(appSubTabNames) {
			m.appTab = appSubTab(index)
			m.resetAction()
			return m.askTabData()
		}
	case serversTab:
		if index >= 0 && index < len(serverSubTabNames) {
			m.serverTab = serverSubTab(index)
			m.resetAction()
			return m.askTabData()
		}
	}
	return nil
}

func (m *model) selectMasterTarget(target rowTarget) tea.Cmd {
	m.focusDetail = false
	m.resetAction()
	switch target.kind {
	case rowApp:
		if target.app != m.selected {
			m.selected = target.app
			m.appTab = appOverviewSubTab
		}
	case rowServer:
		if target.server != m.selectedServer {
			m.selectedServer = target.server
			m.serverTab = serverOverviewSubTab
		}
	case rowCatalog:
		m.selectedCatalog = target.catalog
	case rowCloud:
		m.selectedCloud = target.cloud
	default:
		return nil
	}
	return m.askTabData()
}

func (m *model) wheeled(msg tea.MouseWheelMsg) tea.Cmd {
	if msg.Button != tea.MouseWheelUp && msg.Button != tea.MouseWheelDown {
		return nil
	}
	up := msg.Button == tea.MouseWheelUp

	if m.asking != nil {
		if !m.overlayVisible() {
			return nil
		}
		if _, ok := m.asking.part.(*terminal.Picker); !ok {
			return nil
		}
		code := tea.KeyDown
		if up {
			code = tea.KeyUp
		}
		return m.answer(tea.KeyPressMsg{Code: code})
	}
	if m.help {
		delta := 3
		if up {
			delta = -3
		}
		m.helpScroll = min(max(m.helpScroll+delta, 0), m.helpMax)
		return nil
	}
	if m.shown() {
		delta := -3
		if up {
			delta = 3
		}
		m.run.scroll = min(max(m.run.scroll+delta, 0), max(len(m.run.lines)-1, 0))
		return nil
	}

	if m.hits.masterPane.contains(msg.X, msg.Y) {
		step := 1
		if up {
			step = -1
		}
		m.move(step)
		return m.askTabData()
	}
	if m.hits.detailPane.contains(msg.X, msg.Y) {
		m.focusDetail = true
		if up {
			return m.moveActionKey("up")
		}
		return m.moveActionKey("down")
	}
	return nil
}

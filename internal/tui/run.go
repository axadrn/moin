package tui

import (
	"context"
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/charmbracelet/x/ansi"
)

const keptOutput = 10000

type run struct {
	id      int
	job     *job
	back    *job
	line    string
	proc    *runner.Process
	pending []terminal.Part
	lines   []string
	since   time.Time
	took    time.Duration
	err     error
	ended   bool
	stopped bool
	scroll  int
	find    string
	found   int
}

type outputMsg struct {
	id   int
	line string
}

type questionMsg struct {
	id   int
	part terminal.Part
}

type endedMsg struct {
	id  int
	err error
}

func (r *run) changes() bool {
	return !r.ended && !r.job.command.Reads
}

func (r *run) cancelled() bool {
	return r.stopped || errors.Is(r.err, context.Canceled)
}

func (m *model) changeRun() *run {
	if m.background != nil && !m.background.ended {
		return m.background
	}
	if m.run != nil && m.run.changes() {
		return m.run
	}
	return nil
}

func (m *model) shown() bool {
	return m.run != nil
}

func (m *model) busy(command runner.Command) bool {
	r := m.changeRun()
	if r == nil || command.Reads {
		return false
	}
	m.message = terminal.Warn(r.line + " still runs. Wait for it")
	return true
}

func (m *model) leaveRun() {
	if m.run != nil && m.run.changes() {
		if m.background != nil {
			m.drop(m.background)
		}
		m.background, m.run = m.run, nil
		m.clearOverlayHits()
		return
	}
	m.closeRun()
}

func (m *model) launch(j *job) tea.Cmd {
	if m.busy(j.command) {
		return nil
	}
	var back *job
	if m.run != nil && m.run.job.command.Reads {
		back = m.run.job
	}
	m.leaveRun()
	m.runs++
	args := j.args()
	r := &run{
		id:    m.runs,
		job:   j,
		back:  back,
		line:  runner.ShellLine(args),
		since: time.Now(),
		found: -1,
	}
	m.run = r
	m.clearOverlayHits()
	proc, err := runner.Start(m.ctx, m.cli.Binary, args)
	if err != nil {
		r.lines = []string{terminal.SymbolFailed + " " + err.Error()}
		return func() tea.Msg { return endedMsg{id: r.id, err: err} }
	}
	r.proc = proc
	return r.next
}

func (r *run) next() tea.Msg {
	if r.proc == nil {
		return nil
	}
	event, ok := <-r.proc.Events()
	if !ok {
		return nil
	}
	switch {
	case event.Ended:
		return endedMsg{id: r.id, err: event.Err}
	case event.Question != nil:
		return questionMsg{id: r.id, part: event.Question}
	default:
		return outputMsg{id: r.id, line: event.Output}
	}
}

func (m *model) current(id int) *run {
	for _, r := range []*run{m.run, m.background} {
		if r != nil && r.id == id {
			return r
		}
	}
	return nil
}

func (m *model) gotOutput(msg outputMsg) tea.Cmd {
	r := m.current(msg.id)
	if r == nil {
		return nil
	}
	r.lines = append(r.lines, msg.line)
	if r.scroll > 0 {
		r.scroll++
	}
	if cut := len(r.lines) - keptOutput; cut > 0 {
		r.lines = r.lines[cut:]
		r.scroll = min(r.scroll, len(r.lines)-1)
		r.found = max(r.found-cut, -1)
	}
	return r.next
}

func (m *model) gotQuestion(msg questionMsg) tea.Cmd {
	r := m.current(msg.id)
	if r == nil {
		return nil
	}
	r.pending = append(r.pending, msg.part)
	m.askPending()
	return r.next
}

func (m *model) askPending() {
	r := m.run
	if m.asking != nil || r == nil || len(r.pending) == 0 {
		return
	}
	part := r.pending[0]
	r.pending = r.pending[1:]
	m.clearOverlayHits()
	m.asking = &asking{title: r.line, part: part, run: r, then: func() tea.Cmd {
		if r.proc != nil {
			_ = r.proc.Answer(part.Answer())
		}
		return nil
	}}
}

func (m *model) gotEnded(msg endedMsg) tea.Cmd {
	r := m.current(msg.id)
	if r == nil {
		return nil
	}
	r.ended, r.err, r.took = true, msg.err, time.Since(r.since)
	r.pending = nil
	if m.asking != nil && m.asking.run == r {
		m.asking = nil
	}
	if r.err == nil && !r.cancelled() && r.job != nil {
		m.trackPendingChange(r.job, r.lines)
	}
	var back tea.Cmd
	switch {
	case r == m.background && r.cancelled():
		m.message = terminal.Muted.Render("cancelled")
		m.drop(r)
		m.background = nil
	case r.cancelled():
		m.message = terminal.Muted.Render("cancelled")
	case r == m.background && r.err == nil && quiet(r.lines):
		m.message = r.result()
		m.drop(r)
		m.background = nil
	case r.err == nil && quiet(r.lines):
		m.message = r.result()
		back = m.leave()
	}
	m.resetDetailCaches()
	var cloudCmd tea.Cmd
	if m.tab == cloudTab {
		cloudCmd = m.askCloud()
	}
	return tea.Batch(m.askAll(), m.askSelectedDetail(), cloudCmd, back)
}

func (m *model) trackPendingChange(j *job, lines []string) {
	if len(j.command.Words) < 2 {
		return
	}
	key := appKey{server: j.flags["server"], app: j.flags["app"]}
	if key.server == "" || key.app == "" {
		return
	}
	switch strings.Join(j.command.Words[:2], " ") {
	case "env set", "env rm":
		if outputNoPending(lines) {
			return
		}
		p := m.pendingChanges[key]
		p.record("env")
		m.pendingChanges[key] = p
	case "domain add", "domain rm":
		if outputNoPending(lines) {
			return
		}
		p := m.pendingChanges[key]
		p.record("domains")
		m.pendingChanges[key] = p
	case "password set", "password rm":
		if outputNoPending(lines) {
			return
		}
		p := m.pendingChanges[key]
		p.record("password")
		m.pendingChanges[key] = p
	case "app restart", "app start", "app deploy", "app rollback", "app update", "app rm":
		delete(m.pendingChanges, key)
	}
}

func outputNoPending(lines []string) bool {
	for _, line := range lines {
		plain := ansi.Strip(line)
		if strings.Contains(plain, "Nothing changed.") || strings.Contains(plain, "first deploy") {
			return true
		}
	}
	return false
}

func quiet(lines []string) bool {
	for _, line := range lines {
		plain := ansi.Strip(line)
		if plain == "" || strings.HasPrefix(plain, terminal.SymbolStep+" ") || strings.HasPrefix(plain, terminal.SymbolDone+" ") {
			continue
		}
		if strings.HasPrefix(plain, "  Restart ") ||
			strings.Contains(plain, "starts with it on its first deploy:") ||
			strings.HasPrefix(plain, "  Point the DNS of ") ||
			strings.HasPrefix(plain, "  Webhooks and API clients of ") {
			continue
		}
		return false
	}
	return true
}

func (r *run) result() string {
	if r.cancelled() {
		return terminal.Muted.Render("cancelled") + terminal.Took(r.took)
	}
	symbol, mark := terminal.SymbolDone+" ", terminal.Done
	if r.err != nil {
		symbol, mark = terminal.SymbolFailed+" ", terminal.Failed
	}
	for i := len(r.lines) - 1; i >= 0; i-- {
		if text, ok := strings.CutPrefix(r.lines[i], symbol); ok {
			return mark(text) + terminal.Took(r.took)
		}
	}
	if r.err != nil {
		return terminal.Failed(r.err.Error())
	}
	return terminal.Done("Done.") + terminal.Took(r.took)
}

func (m *model) leave() tea.Cmd {
	back := m.run.back
	m.closeRun()
	if back == nil {
		return nil
	}
	return m.launch(back)
}

func (m *model) closeRun() {
	if m.run != nil {
		m.drop(m.run)
		m.run = nil
		m.clearOverlayHits()
	}
}

func (m *model) drop(r *run) {
	if r.proc != nil {
		r.proc.Drop()
	}
	if m.asking != nil && m.asking.run == r {
		m.asking = nil
		m.clearOverlayHits()
	}
}

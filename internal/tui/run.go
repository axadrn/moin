package tui

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/terminal"
)

type run struct {
	id      int
	job     *job
	back    *job
	line    string
	cancel  func()
	events  chan tea.Msg
	answers *os.File
	lines   []string
	since   time.Time
	took    time.Duration
	ended   bool
	failed  bool
	hidden  bool
	scroll  int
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

func (m *model) changing() bool {
	return m.run != nil && !m.run.ended && !m.run.job.command.Reads
}

func (m *model) shown() bool {
	return m.run != nil && !m.run.hidden
}

func (m *model) launch(j *job) tea.Cmd {
	if m.changing() {
		m.message = terminal.Warn(m.run.line + " still runs. Wait for it, or stop it with esc")
		return nil
	}
	var back *job
	if m.run != nil && m.run.job.command.Reads {
		back = m.run.job
	}
	m.closeRun()
	m.runs++
	ctx, cancel := context.WithCancel(m.ctx)
	args := j.args()
	r := &run{id: m.runs, job: j, back: back, line: shellLine(args), cancel: cancel, events: make(chan tea.Msg), since: time.Now()}
	m.run = r
	output, outputDone, err := os.Pipe()
	if err != nil {
		return r.fail(err)
	}
	questions, questionsDone, err := os.Pipe()
	if err != nil {
		return r.fail(err)
	}
	answersRead, answers, err := os.Pipe()
	if err != nil {
		return r.fail(err)
	}
	cmd := exec.CommandContext(ctx, m.cli.Binary, args...)
	cmd.Stdout, cmd.Stderr = outputDone, outputDone
	cmd.ExtraFiles = []*os.File{questionsDone, answersRead}
	cmd.Env = append(os.Environ(), build.Env("ASK")+"=1")
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Start()
	outputDone.Close()
	questionsDone.Close()
	answersRead.Close()
	if err != nil {
		return r.fail(err)
	}
	r.answers = answers
	go r.work(ctx, cmd, output, questions)
	return r.next
}

func (r *run) fail(err error) tea.Cmd {
	return func() tea.Msg { return endedMsg{id: r.id, err: err} }
}

func (r *run) work(ctx context.Context, cmd *exec.Cmd, output, questions *os.File) {
	defer close(r.events)
	go func() {
		<-ctx.Done()
		r.answers.Close()
	}()
	var reading sync.WaitGroup
	reading.Go(func() {
		lines := bufio.NewScanner(output)
		lines.Buffer(make([]byte, 64*1024), 1024*1024)
		for lines.Scan() {
			r.send(ctx, outputMsg{id: r.id, line: lines.Text()})
		}
	})
	reading.Go(func() {
		asked := json.NewDecoder(questions)
		for {
			var question terminal.Question
			if asked.Decode(&question) != nil {
				return
			}
			if part := question.Part(); part != nil {
				r.send(ctx, questionMsg{id: r.id, part: part})
			}
		}
	})
	reading.Wait()
	err := cmd.Wait()
	r.send(ctx, endedMsg{id: r.id, err: err})
}

func (r *run) send(ctx context.Context, msg tea.Msg) {
	select {
	case r.events <- msg:
	case <-ctx.Done():
	}
}

func (r *run) next() tea.Msg {
	msg, ok := <-r.events
	if !ok {
		return nil
	}
	return msg
}

func (m *model) current(id int) *run {
	if m.run == nil || m.run.id != id {
		return nil
	}
	return m.run
}

func (m *model) gotOutput(msg outputMsg) tea.Cmd {
	r := m.current(msg.id)
	if r == nil {
		return nil
	}
	r.lines = append(r.lines, strings.ReplaceAll(strings.TrimRight(msg.line, "\r"), "\t", "    "))
	return r.next
}

func (m *model) gotQuestion(msg questionMsg) tea.Cmd {
	r := m.current(msg.id)
	if r == nil {
		return nil
	}
	m.asking = &asking{title: r.line, part: msg.part, run: r, then: func() tea.Cmd {
		json.NewEncoder(r.answers).Encode(msg.part.Answer())
		return nil
	}}
	return r.next
}

func (m *model) gotEnded(msg endedMsg) tea.Cmd {
	r := m.current(msg.id)
	if r == nil {
		return nil
	}
	r.ended, r.failed, r.took = true, msg.err != nil, time.Since(r.since)
	if m.asking != nil && m.asking.run == r {
		m.asking = nil
	}
	stopped := r.failed && !slices.ContainsFunc(r.lines, func(line string) bool { return strings.HasPrefix(line, terminal.SymbolFailed+" ") })
	var back tea.Cmd
	switch {
	case stopped || !r.failed && quiet(r.lines):
		m.message = r.result()
		if r.hidden {
			m.closeRun()
		} else {
			back = m.leave()
		}
	case r.hidden:
		r.hidden = false
	}
	m.facts = map[appKey]*facts{}
	return tea.Batch(m.askAll(), m.askFacts(), back)
}

func quiet(lines []string) bool {
	for _, line := range lines {
		if line != "" && !strings.HasPrefix(line, terminal.SymbolStep+" ") && !strings.HasPrefix(line, terminal.SymbolDone+" ") {
			return false
		}
	}
	return true
}

func (r *run) result() string {
	symbol, mark := terminal.SymbolDone+" ", terminal.Done
	if r.failed {
		symbol, mark = terminal.SymbolFailed+" ", terminal.Failed
	}
	last := ""
	for i := len(r.lines) - 1; i >= 0; i-- {
		if text, ok := strings.CutPrefix(r.lines[i], symbol); ok {
			return mark(text) + terminal.Took(r.took)
		}
		if last == "" {
			last = strings.TrimSpace(r.lines[i])
		}
	}
	if r.failed {
		return terminal.Muted.Render(last)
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
	if m.run == nil {
		return
	}
	m.run.cancel()
	if m.asking != nil && m.asking.run == m.run {
		m.asking = nil
	}
	m.run = nil
}

func shellLine(args []string) string {
	words := []string{build.Name}
	for _, arg := range args {
		if arg == "" || strings.ContainsAny(arg, " \t\"'$`\\*?;&|<>()") {
			arg = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
		}
		words = append(words, arg)
	}
	return strings.Join(words, " ")
}

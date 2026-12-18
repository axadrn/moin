package tui

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/charmbracelet/x/ansi"
)

const keptOutput = 10000

type run struct {
	id      int
	job     *job
	back    *job
	line    string
	stop    func()
	dropped chan struct{}
	exited  chan struct{}
	events  chan tea.Msg
	answers *os.File
	pending []terminal.Part
	lines   []string
	since   time.Time
	took    time.Duration
	err     error
	ended   bool
	hidden  bool
	stopped bool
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

func (m *model) busy() bool {
	if m.changing() {
		m.message = terminal.Warn(m.run.line + " still runs. Wait for it")
	}
	return m.changing()
}

func (m *model) launch(j *job) tea.Cmd {
	if m.busy() {
		return nil
	}
	var back *job
	if m.run != nil && m.run.job.command.Reads {
		back = m.run.job
	}
	m.closeRun()
	m.runs++
	args := j.args()
	ctx, stop := context.WithCancel(m.ctx)
	r := &run{id: m.runs, job: j, back: back, line: shellLine(args), stop: stop, dropped: make(chan struct{}), exited: make(chan struct{}), events: make(chan tea.Msg), since: time.Now()}
	m.run = r
	cmd, output, questions, err := r.start(ctx, m.cli.Binary, args)
	if err != nil {
		close(r.exited)
		r.lines = []string{terminal.SymbolFailed + " " + err.Error()}
		return func() tea.Msg { return endedMsg{id: r.id, err: err} }
	}
	go r.work(ctx, cmd, output, questions)
	return r.next
}

func (r *run) start(ctx context.Context, binary string, args []string) (*exec.Cmd, *os.File, *os.File, error) {
	output, outputDone, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, err
	}
	questions, questionsDone, err := os.Pipe()
	if err != nil {
		closeAll(output, outputDone)
		return nil, nil, nil, err
	}
	answersRead, answers, err := os.Pipe()
	if err != nil {
		closeAll(output, outputDone, questions, questionsDone)
		return nil, nil, nil, err
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Stdout, cmd.Stderr = outputDone, outputDone
	cmd.ExtraFiles = []*os.File{questionsDone, answersRead}
	cmd.Env = append(os.Environ(), build.Env("ASK")+"=1", "NO_COLOR=1")
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Start()
	closeAll(outputDone, questionsDone, answersRead)
	if err != nil {
		closeAll(output, questions, answers)
		return nil, nil, nil, err
	}
	r.answers = answers
	return cmd, output, questions, nil
}

func closeAll(files ...*os.File) {
	for _, file := range files {
		file.Close()
	}
}

func (r *run) work(ctx context.Context, cmd *exec.Cmd, output, questions *os.File) {
	defer close(r.events)
	go func() {
		<-ctx.Done()
		r.answers.Close()
	}()
	var reading sync.WaitGroup
	reading.Go(func() {
		lines := bufio.NewReader(output)
		for {
			line, err := lines.ReadString('\n')
			if line != "" {
				r.send(outputMsg{id: r.id, line: line})
			}
			if err != nil {
				return
			}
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
				r.send(questionMsg{id: r.id, part: part})
			}
		}
	})
	err := cmd.Wait()
	close(r.exited)
	reading.Wait()
	closeAll(output, questions)
	r.send(endedMsg{id: r.id, err: err})
}

func (r *run) send(msg tea.Msg) {
	select {
	case r.events <- msg:
	case <-r.dropped:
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
	line := strings.TrimRight(msg.line, "\r\n")
	if cut := strings.LastIndex(line, "\r"); cut >= 0 {
		line = line[cut+1:]
	}
	r.lines = append(r.lines, strings.ReplaceAll(ansi.Strip(line), "\t", "    "))
	if len(r.lines) > keptOutput {
		r.lines = r.lines[len(r.lines)-keptOutput:]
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
	m.asking = &asking{title: r.line, part: part, run: r, then: func() tea.Cmd {
		json.NewEncoder(r.answers).Encode(part.Answer())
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
	var back tea.Cmd
	switch {
	case r.err == nil && quiet(r.lines) && r.hidden:
		m.message = r.result()
		m.closeRun()
	case r.err == nil && quiet(r.lines):
		m.message = r.result()
		back = m.leave()
	default:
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
	if m.run == nil {
		return
	}
	m.run.stop()
	close(m.run.dropped)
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

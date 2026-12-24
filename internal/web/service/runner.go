package service

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/internal/web/model"
)

const keptOutput = 10000

var (
	ErrBusy     = errors.New("another command is already changing something; wait for it to finish")
	ErrNotFound = errors.New("run not found")
)

type Runner struct {
	ctx      context.Context
	binary   string
	commands []runner.Command
	onChange func(args []string, ok, changed bool)

	mu           sync.Mutex
	nextID       int
	activeChange string
	runs         map[string]*runEntry
}

func (r *Runner) SetOnChange(fn func(args []string, ok, changed bool)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onChange = fn
}

type runEntry struct {
	id        string
	line      string
	args      []string
	inputs    []string
	reads     bool
	proc      *runner.Process
	startedAt time.Time
	took      time.Duration
	ended     bool
	errText   string
	lines     []string
	pending   []terminal.Part
	subs      map[chan model.Event]struct{}
}

func NewRunner(ctx context.Context, binary string, commands []runner.Command) *Runner {
	return &Runner{
		ctx:      ctx,
		binary:   binary,
		commands: commands,
		runs:     map[string]*runEntry{},
	}
}

func (r *Runner) Commands() []runner.Command {
	return r.commands
}

func (r *Runner) Start(args []string, inputs []string) (model.RunSnapshot, error) {
	command, err := runner.ValidateArgs(r.commands, args)
	if err != nil {
		return model.RunSnapshot{}, err
	}
	r.mu.Lock()
	if !command.Reads && r.activeChange != "" {
		active := r.runs[r.activeChange]
		r.mu.Unlock()
		if active != nil {
			return model.RunSnapshot{}, ErrBusy
		}
	}
	r.nextID++
	id := strconv.Itoa(r.nextID)
	line := runner.ShellLine(args)
	proc, err := runner.Start(r.ctx, r.binary, args)
	if err != nil {
		r.mu.Unlock()
		return model.RunSnapshot{}, err
	}
	entry := &runEntry{
		id:        id,
		line:      line,
		args:      slices.Clone(args),
		inputs:    slices.Clone(inputs),
		reads:     command.Reads,
		proc:      proc,
		startedAt: time.Now(),
		subs:      map[chan model.Event]struct{}{},
	}
	r.runs[id] = entry
	if !command.Reads {
		r.activeChange = id
	}
	snap := entry.snapshotLocked()
	r.mu.Unlock()

	go r.pump(entry)
	return snap, nil
}

func (r *Runner) pump(entry *runEntry) {
	for ev := range entry.proc.Events() {
		r.mu.Lock()
		switch {
		case ev.Ended:
			var onChange func(args []string, ok, changed bool)
			var args []string
			ok := ev.Err == nil
			changed := ok && !outputNoPending(entry.lines)
			if !entry.reads && r.onChange != nil {
				onChange = r.onChange
				args = entry.args
			}
			r.mu.Unlock()
			if onChange != nil {
				onChange(args, ok, changed)
			}
			r.mu.Lock()
			entry.ended = true
			entry.took = time.Since(entry.startedAt)
			entry.pending = nil
			clear(entry.inputs)
			entry.inputs = nil
			if ev.Err != nil {
				entry.errText = ev.Err.Error()
			}
			if r.activeChange == entry.id {
				r.activeChange = ""
			}
			r.broadcastLocked(entry, model.Event{
				Kind:   "ended",
				Ended:  true,
				Err:    entry.errText,
				TookMS: entry.took.Milliseconds(),
			})
			for ch := range entry.subs {
				close(ch)
				delete(entry.subs, ch)
			}
		case ev.Question != nil:
			q := terminal.Asked(ev.Question)
			if q.Input != nil && len(entry.inputs) > 0 {
				val := entry.inputs[0]
				entry.inputs[0] = ""
				entry.inputs = entry.inputs[1:]
				proc := entry.proc
				r.mu.Unlock()
				_ = proc.Answer(terminal.Answer{Text: val})
				continue
			}
			wasEmpty := len(entry.pending) == 0
			entry.pending = append(entry.pending, ev.Question)
			if wasEmpty {
				r.broadcastLocked(entry, model.Event{Kind: "question", Question: &q})
			}
		default:
			entry.lines = append(entry.lines, ev.Output)
			if cut := len(entry.lines) - keptOutput; cut > 0 {
				entry.lines = entry.lines[cut:]
			}
			r.broadcastLocked(entry, model.Event{Kind: "output", Line: ev.Output})
		}
		r.mu.Unlock()
	}
}

func (r *Runner) broadcastLocked(entry *runEntry, ev model.Event) {
	critical := ev.Kind == "question" || ev.Kind == "question_clear" || ev.Kind == "ended"
	for ch := range entry.subs {
		select {
		case ch <- ev:
		default:
			if !critical {
				continue
			}
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- ev:
			default:
			}
		}
	}
}

func (r *Runner) Subscribe(id string) (model.RunSnapshot, <-chan model.Event, func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.runs[id]
	if !ok {
		return model.RunSnapshot{}, nil, func() {}, ErrNotFound
	}
	snap := entry.snapshotLocked()
	if entry.ended {
		ch := make(chan model.Event)
		close(ch)
		return snap, ch, func() {}, nil
	}
	ch := make(chan model.Event, 256)
	entry.subs[ch] = struct{}{}
	unsub := func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if _, exists := entry.subs[ch]; exists {
			delete(entry.subs, ch)
			close(ch)
		}
	}
	return snap, ch, unsub, nil
}

func (r *Runner) Answer(id string, answer terminal.Answer) error {
	r.mu.Lock()
	entry, ok := r.runs[id]
	if !ok || entry.ended {
		r.mu.Unlock()
		return ErrNotFound
	}
	proc := entry.proc
	if len(entry.pending) > 0 {
		entry.pending = entry.pending[1:]
	}
	if len(entry.pending) > 0 {
		q := terminal.Asked(entry.pending[0])
		r.broadcastLocked(entry, model.Event{Kind: "question", Question: &q})
	} else {
		r.broadcastLocked(entry, model.Event{Kind: "question_clear"})
	}
	r.mu.Unlock()
	return proc.Answer(answer)
}

func (r *Runner) Cancel(id string) error {
	r.mu.Lock()
	entry, ok := r.runs[id]
	r.mu.Unlock()
	if !ok {
		return ErrNotFound
	}
	entry.proc.Cancel()
	return nil
}

func (r *Runner) ActiveChange() *model.RunSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.activeChange == "" {
		return nil
	}
	entry := r.runs[r.activeChange]
	if entry == nil || entry.ended {
		return nil
	}
	snap := entry.snapshotLocked()
	return &snap
}

func (r *Runner) Close() {
	r.mu.Lock()
	procs := make([]*runner.Process, 0, len(r.runs))
	for _, entry := range r.runs {
		if entry.proc != nil {
			procs = append(procs, entry.proc)
		}
	}
	r.mu.Unlock()
	for _, proc := range procs {
		proc.Drop()
	}
	for _, proc := range procs {
		<-proc.Exited()
	}
}

func outputNoPending(lines []string) bool {
	for _, line := range lines {
		if strings.Contains(line, "Nothing changed.") || strings.Contains(line, "first deploy") {
			return true
		}
	}
	return false
}

func (e *runEntry) snapshotLocked() model.RunSnapshot {
	lines := make([]string, len(e.lines))
	copy(lines, e.lines)
	var pending *terminal.Question
	if len(e.pending) > 0 {
		q := terminal.Asked(e.pending[0])
		pending = &q
	}
	return model.RunSnapshot{
		ID:        e.id,
		Line:      e.line,
		Reads:     e.reads,
		Ended:     e.ended,
		Err:       e.errText,
		Lines:     lines,
		Pending:   pending,
		StartedAt: e.startedAt,
		TookMS:    e.took.Milliseconds(),
	}
}

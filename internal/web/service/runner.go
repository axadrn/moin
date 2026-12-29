package service

import (
	"cmp"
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

const (
	keptOutput           = 10000
	maxEndedRuns         = 20
	subBufferSize        = 256
	defaultReadIdleGrace = 5 * time.Second
)

var (
	ErrBusy          = errors.New("another command is running; wait for it to finish")
	ErrNotFound      = errors.New("run not found")
	ErrStaleQuestion = errors.New("question is no longer waiting for an answer")
)

type Runner struct {
	ctx           context.Context
	binary        string
	commands      []runner.Command
	onChange      func(args []string, ok, changed bool)
	readIdleGrace time.Duration

	mu           sync.Mutex
	nextID       int
	nextEnded    uint64
	activeChange string
	runs         map[string]*runEntry
}

func (r *Runner) SetOnChange(fn func(args []string, ok, changed bool)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onChange = fn
}

type pendingQuestion struct {
	id   string
	part terminal.Part
}

type subscriber struct {
	entry        *runEntry
	out          chan model.Event
	wake         chan struct{}
	done         chan struct{}
	closed       bool
	unsubscribed bool
	dirty        bool
	queue        []model.Event
}

type runEntry struct {
	id           string
	line         string
	args         []string
	inputs       []string
	reads        bool
	proc         *runner.Process
	startedAt    time.Time
	took         time.Duration
	ended        bool
	endedSeq     uint64
	errText      string
	lines        []string
	nextQuestion int
	pending      []pendingQuestion
	subs         map[*subscriber]struct{}
	idleTimer    *time.Timer
	idleGen      uint64
	done         chan struct{}
}

func NewRunner(ctx context.Context, binary string, commands []runner.Command) *Runner {
	return &Runner{
		ctx:           ctx,
		binary:        binary,
		commands:      commands,
		readIdleGrace: defaultReadIdleGrace,
		runs:          map[string]*runEntry{},
	}
}

func (r *Runner) Commands() []runner.Command {
	return slices.DeleteFunc(slices.Clone(r.commands), func(command runner.Command) bool {
		_, err := runner.ValidateArgs(r.commands, command.Words)
		return err != nil
	})
}

func (r *Runner) Start(args []string, inputs []string) (model.Snapshot, error) {
	command, err := runner.ValidateArgs(r.commands, args)
	if err != nil {
		return model.Snapshot{}, err
	}
	r.mu.Lock()
	if !command.Reads && r.activeChange != "" && r.runs[r.activeChange] != nil {
		r.mu.Unlock()
		return model.Snapshot{}, ErrBusy
	}
	r.nextID++
	id := strconv.Itoa(r.nextID)
	line := runner.ShellLine(args)
	proc, err := runner.Start(r.ctx, r.binary, args)
	if err != nil {
		r.mu.Unlock()
		return model.Snapshot{}, err
	}
	entry := &runEntry{
		id:        id,
		line:      line,
		args:      slices.Clone(args),
		inputs:    slices.Clone(inputs),
		reads:     command.Reads,
		proc:      proc,
		startedAt: time.Now(),
		subs:      map[*subscriber]struct{}{},
		done:      make(chan struct{}),
	}
	r.runs[id] = entry
	r.pruneEndedLocked()
	if command.Reads {
		r.scheduleReadCancelLocked(entry)
	} else {
		r.activeChange = id
	}
	snap := entry.snapshotLocked()
	r.mu.Unlock()

	go r.pump(entry)
	return snap, nil
}

func (r *Runner) pump(entry *runEntry) {
	for ev := range entry.proc.Events() {
		switch {
		case ev.Ended:
			r.finishRun(entry, ev.Err)
		case ev.Question != nil:
			r.handleQuestion(entry, ev.Question)
		default:
			r.appendOutput(entry, ev.Output)
		}
	}
}

func (r *Runner) finishRun(entry *runEntry, runErr error) {
	r.mu.Lock()
	var onChange func(args []string, ok, changed bool)
	var args []string
	ok := runErr == nil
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
	defer r.mu.Unlock()
	wasEnded := entry.ended
	entry.ended = true
	r.nextEnded++
	entry.endedSeq = r.nextEnded
	entry.took = time.Since(entry.startedAt)
	entry.pending = nil
	clear(entry.inputs)
	entry.inputs = nil
	r.stopReadCancelLocked(entry)
	if runErr != nil {
		entry.errText = runErr.Error()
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
	for sub := range entry.subs {
		sub.closed = true
		sub.signal()
		delete(entry.subs, sub)
	}
	r.pruneEndedLocked()
	if !wasEnded && entry.done != nil {
		close(entry.done)
	}
}

func (r *Runner) handleQuestion(entry *runEntry, part terminal.Part) {
	q := terminal.Asked(part)
	r.mu.Lock()
	if q.Input != nil && len(entry.inputs) > 0 {
		val := entry.inputs[0]
		entry.inputs[0] = ""
		entry.inputs = entry.inputs[1:]
		proc := entry.proc
		r.mu.Unlock()
		_ = proc.Answer(terminal.Answer{Text: val})
		return
	}
	entry.nextQuestion++
	qid := strconv.Itoa(entry.nextQuestion)
	wasEmpty := len(entry.pending) == 0
	entry.pending = append(entry.pending, pendingQuestion{id: qid, part: part})
	if wasEmpty {
		r.broadcastLocked(entry, model.Event{Kind: "question", QuestionID: qid, Question: &q})
	}
	r.mu.Unlock()
}

func (r *Runner) appendOutput(entry *runEntry, line string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry.lines = append(entry.lines, line)
	if cut := len(entry.lines) - keptOutput; cut > 0 {
		entry.lines = entry.lines[cut:]
	}
	r.broadcastLocked(entry, model.Event{Kind: "output", Line: line})
}

func (r *Runner) broadcastLocked(entry *runEntry, ev model.Event) {
	for sub := range entry.subs {
		sub.enqueueLocked(ev)
	}
}

func (s *subscriber) enqueueLocked(ev model.Event) {
	if s.dirty {
		s.signal()
		return
	}
	if len(s.queue) >= subBufferSize {
		s.queue = nil
		s.dirty = true
		s.signal()
		return
	}
	s.queue = append(s.queue, ev)
	s.signal()
}

func (s *subscriber) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (r *Runner) deliver(sub *subscriber) {
	defer close(sub.out)
	for {
		ev, ok := r.nextSubEvent(sub)
		if !ok {
			return
		}
		select {
		case sub.out <- ev:
		case <-sub.done:
			return
		}
	}
}

func (r *Runner) nextSubEvent(sub *subscriber) (model.Event, bool) {
	for {
		r.mu.Lock()
		if sub.dirty {
			sub.dirty = false
			snap := sub.entry.snapshotLocked()
			r.mu.Unlock()
			return model.Event{
				Kind:     "snapshot",
				Snapshot: &snap,
				Ended:    snap.Ended,
				Err:      snap.Err,
				TookMS:   snap.TookMS,
			}, true
		}
		if len(sub.queue) > 0 {
			ev := sub.queue[0]
			sub.queue[0] = model.Event{}
			sub.queue = sub.queue[1:]
			r.mu.Unlock()
			return ev, true
		}
		if sub.closed {
			r.mu.Unlock()
			return model.Event{}, false
		}
		r.mu.Unlock()
		select {
		case <-sub.wake:
		case <-sub.done:
			return model.Event{}, false
		}
	}
}

func (r *Runner) Subscribe(id string) (model.Snapshot, <-chan model.Event, func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.runs[id]
	if !ok {
		return model.Snapshot{}, nil, func() {}, ErrNotFound
	}
	snap := entry.snapshotLocked()
	if entry.ended {
		ch := make(chan model.Event)
		close(ch)
		return snap, ch, func() {}, nil
	}
	r.stopReadCancelLocked(entry)
	sub := &subscriber{
		entry: entry,
		out:   make(chan model.Event),
		wake:  make(chan struct{}, 1),
		done:  make(chan struct{}),
	}
	entry.subs[sub] = struct{}{}
	go r.deliver(sub)
	unsub := func() {
		r.unsubscribe(entry, sub)
	}
	return snap, sub.out, unsub, nil
}

func (r *Runner) unsubscribe(entry *runEntry, sub *subscriber) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if sub.unsubscribed {
		return
	}
	r.closeSubLocked(entry, sub)
	if entry.reads && !entry.ended && len(entry.subs) == 0 {
		r.scheduleReadCancelLocked(entry)
	}
}

func (r *Runner) closeSubLocked(entry *runEntry, sub *subscriber) {
	if !sub.unsubscribed {
		sub.unsubscribed = true
		close(sub.done)
	}
	sub.closed = true
	delete(entry.subs, sub)
}

func (r *Runner) stopReadCancelLocked(entry *runEntry) {
	entry.idleGen++
	if entry.idleTimer != nil {
		entry.idleTimer.Stop()
		entry.idleTimer = nil
	}
}

func (r *Runner) scheduleReadCancelLocked(entry *runEntry) {
	if !entry.reads || entry.ended || len(entry.subs) > 0 {
		return
	}
	if entry.idleTimer != nil {
		entry.idleTimer.Stop()
	}
	grace := r.readIdleGrace
	if grace <= 0 {
		grace = defaultReadIdleGrace
	}
	entry.idleGen++
	gen := entry.idleGen
	entry.idleTimer = time.AfterFunc(grace, func() {
		r.cancelIdleRead(entry, gen)
	})
}

func (r *Runner) cancelIdleRead(entry *runEntry, gen uint64) {
	r.mu.Lock()
	if !entry.reads || entry.ended || len(entry.subs) > 0 || entry.idleGen != gen {
		r.mu.Unlock()
		return
	}
	entry.idleTimer = nil
	proc := entry.proc
	r.mu.Unlock()
	if proc != nil {
		proc.Cancel()
	}
}

func (r *Runner) pruneEndedLocked() {
	var ended []*runEntry
	for _, entry := range r.runs {
		if entry.ended {
			ended = append(ended, entry)
		}
	}
	if len(ended) <= maxEndedRuns {
		return
	}
	slices.SortFunc(ended, func(a, b *runEntry) int {
		return cmp.Compare(a.endedSeq, b.endedSeq)
	})
	for _, entry := range ended[:len(ended)-maxEndedRuns] {
		delete(r.runs, entry.id)
	}
}

func (r *Runner) Answer(id, questionID string, answer terminal.Answer) error {
	r.mu.Lock()
	entry, ok := r.runs[id]
	if !ok || entry.ended {
		r.mu.Unlock()
		return ErrNotFound
	}
	if questionID == "" || len(entry.pending) == 0 || entry.pending[0].id != questionID {
		r.mu.Unlock()
		return ErrStaleQuestion
	}
	proc := entry.proc
	entry.pending = entry.pending[1:]
	if len(entry.pending) > 0 {
		next := entry.pending[0]
		q := terminal.Asked(next.part)
		r.broadcastLocked(entry, model.Event{Kind: "question", QuestionID: next.id, Question: &q})
	} else {
		r.broadcastLocked(entry, model.Event{Kind: "question_clear"})
	}
	r.mu.Unlock()
	return proc.Answer(answer)
}

func (r *Runner) Cancel(id string) error {
	r.mu.Lock()
	entry, ok := r.runs[id]
	if !ok {
		r.mu.Unlock()
		return ErrNotFound
	}
	r.stopReadCancelLocked(entry)
	proc := entry.proc
	r.mu.Unlock()
	if proc != nil {
		proc.Cancel()
	}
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
	snap := entry.runSnapshotLocked()
	return &snap
}

func (r *Runner) Close() {
	r.mu.Lock()
	procs := make([]*runner.Process, 0, len(r.runs))
	for _, entry := range r.runs {
		r.stopReadCancelLocked(entry)
		for sub := range entry.subs {
			r.closeSubLocked(entry, sub)
		}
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

func (e *runEntry) runSnapshotLocked() model.RunSnapshot {
	var pending *terminal.Question
	if len(e.pending) > 0 {
		q := terminal.Asked(e.pending[0].part)
		pending = &q
	}
	return model.RunSnapshot{
		ID:        e.id,
		Line:      e.line,
		Reads:     e.reads,
		Ended:     e.ended,
		Err:       e.errText,
		Lines:     slices.Clone(e.lines),
		Pending:   pending,
		StartedAt: e.startedAt,
		TookMS:    e.took.Milliseconds(),
	}
}

func (e *runEntry) snapshotLocked() model.Snapshot {
	snap := model.Snapshot{
		RunSnapshot: e.runSnapshotLocked(),
		Args:        slices.Clone(e.args),
	}
	if len(e.pending) > 0 {
		snap.PendingID = e.pending[0].id
	}
	return snap
}

package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/terminal"
)

const maxOutputLineBytes = 64 * 1024

var (
	killGrace      = 2 * time.Second
	pipeDrainDelay = 500 * time.Millisecond
)

type Event struct {
	Output   string
	Question terminal.Part
	Ended    bool
	Err      error
}

type Process struct {
	stop     context.CancelFunc
	answers  *os.File
	events   chan Event
	activity chan struct{}
	sending  atomic.Int32
	dropped  chan struct{}
	exited   chan struct{}
	dropOnce sync.Once
	mu       sync.Mutex
	closed   bool
}

func Start(ctx context.Context, binary string, args []string) (*Process, error) {
	runCtx, stop := context.WithCancel(ctx)
	output, outputDone, err := os.Pipe()
	if err != nil {
		stop()
		return nil, err
	}
	questions, questionsDone, err := os.Pipe()
	if err != nil {
		stop()
		closeAll(output, outputDone)
		return nil, err
	}
	answersRead, answers, err := os.Pipe()
	if err != nil {
		stop()
		closeAll(output, outputDone, questions, questionsDone)
		return nil, err
	}
	cmd := exec.CommandContext(runCtx, binary, args...)
	cmd.Stdout, cmd.Stderr = outputDone, outputDone
	cmd.ExtraFiles = []*os.File{questionsDone, answersRead}
	cmd.Env = append(os.Environ(), build.Env("ASK")+"=1", "NO_COLOR=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return signalGroup(cmd.Process.Pid, syscall.SIGTERM)
	}
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Start()
	closeAll(outputDone, questionsDone, answersRead)
	if err != nil {
		stop()
		closeAll(output, questions, answers)
		return nil, err
	}
	p := &Process{
		stop:     stop,
		answers:  answers,
		events:   make(chan Event),
		activity: make(chan struct{}, 1),
		dropped:  make(chan struct{}),
		exited:   make(chan struct{}),
	}
	go p.work(runCtx, cmd, output, questions)
	return p, nil
}

func (p *Process) Events() <-chan Event {
	return p.events
}

func (p *Process) Exited() <-chan struct{} {
	return p.exited
}

func (p *Process) Answer(answer terminal.Answer) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.answers == nil {
		return errors.New("process is no longer running")
	}
	return json.NewEncoder(p.answers).Encode(answer)
}

func (p *Process) Cancel() {
	p.stop()
}

func (p *Process) Drop() {
	p.stop()
	p.dropOnce.Do(func() { close(p.dropped) })
}

func (p *Process) closeAnswers() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed && p.answers != nil {
		p.closed = true
		p.answers.Close()
	}
}

func (p *Process) work(ctx context.Context, cmd *exec.Cmd, output, questions *os.File) {
	defer close(p.events)
	defer p.stop()
	pgid := cmd.Process.Pid
	waitDone := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
		case <-waitDone:
			return
		}
		p.closeAnswers()
		timer := time.NewTimer(killGrace)
		defer timer.Stop()
		select {
		case <-waitDone:
		case <-timer.C:
			_ = signalGroup(pgid, syscall.SIGKILL)
		}
	}()
	var reading sync.WaitGroup
	reading.Go(func() {
		p.readOutput(output)
	})
	reading.Go(func() {
		asked := json.NewDecoder(questions)
		for {
			var question terminal.Question
			if asked.Decode(&question) != nil {
				return
			}
			p.markActivity()
			if part := question.Part(); part != nil {
				p.send(Event{Question: part})
			}
		}
	})
	err := cmd.Wait()
	canceled := ctx.Err() != nil
	close(waitDone)
	p.stop()
	p.closeAnswers()
	<-done
	close(p.exited)
	p.waitReaders(&reading, output, questions, pgid, canceled)
	closeAll(output, questions)
	p.send(Event{Ended: true, Err: err})
}

func (p *Process) readOutput(r io.Reader) {
	lines := bufio.NewReaderSize(r, maxOutputLineBytes)
	var pending []byte
	for {
		chunk, err := lines.ReadSlice('\n')
		if len(chunk) > 0 {
			p.markActivity()
		}
		full := errors.Is(err, bufio.ErrBufferFull)
		pending = p.flushOutput(pending, chunk, full)
		if err != nil && !full {
			return
		}
	}
}

func (p *Process) flushOutput(pending, chunk []byte, more bool) []byte {
	if len(pending) == 0 && !more {
		if len(chunk) > 0 {
			p.send(Event{Output: cleanLine(string(chunk))})
		}
		return nil
	}
	pending = append(pending, chunk...)
	for len(pending) > maxOutputLineBytes || (more && len(pending) == maxOutputLineBytes) {
		cut := utf8Split(pending[:maxOutputLineBytes])
		p.send(Event{Output: cleanLine(string(pending[:cut]))})
		pending = append(pending[:0], pending[cut:]...)
	}
	if !more && len(pending) > 0 {
		p.send(Event{Output: cleanLine(string(pending))})
		return nil
	}
	if len(pending) == 0 {
		return nil
	}
	return pending
}

func utf8Split(b []byte) int {
	limit := max(len(b)-utf8.UTFMax+1, 0)
	for i := len(b) - 1; i >= limit; i-- {
		if !utf8.RuneStart(b[i]) {
			continue
		}
		if !utf8.FullRune(b[i:]) {
			return i
		}
		return len(b)
	}
	return len(b)
}

func (p *Process) markActivity() {
	select {
	case p.activity <- struct{}{}:
	default:
	}
}

func (p *Process) stillActive(canceled bool) bool {
	if canceled {
		return false
	}
	if p.sending.Load() > 0 {
		return true
	}
	select {
	case <-p.activity:
		return true
	default:
		return false
	}
}

func (p *Process) waitForDrain(drained <-chan struct{}, canceled bool) bool {
	activity := p.activity
	if canceled {
		activity = nil
	}
	timer := time.NewTimer(pipeDrainDelay)
	defer timer.Stop()
	for {
		select {
		case <-drained:
			return true
		case <-p.dropped:
			return false
		case <-activity:
			timer.Reset(pipeDrainDelay)
		case <-timer.C:
			if p.stillActive(canceled) {
				timer.Reset(pipeDrainDelay)
				continue
			}
			return false
		}
	}
}

func (p *Process) waitReaders(reading *sync.WaitGroup, output, questions *os.File, pgid int, canceled bool) {
	drained := make(chan struct{})
	go func() {
		reading.Wait()
		close(drained)
	}()
	if p.waitForDrain(drained, canceled) {
		return
	}
	if canceled {
		_ = signalGroup(pgid, syscall.SIGKILL)
	}
	closeAll(output, questions)
	<-drained
}

func signalGroup(pid int, sig syscall.Signal) error {
	if pid <= 0 {
		return nil
	}
	err := syscall.Kill(-pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

func (p *Process) send(event Event) {
	p.sending.Add(1)
	defer p.sending.Add(-1)
	select {
	case p.events <- event:
		p.markActivity()
	case <-p.dropped:
	}
}

func cleanLine(line string) string {
	line = strings.TrimRight(line, "\r\n")
	if cut := strings.LastIndex(line, "\r"); cut >= 0 {
		line = line[cut+1:]
	}
	return terminal.Sanitize(line)
}

func closeAll(files ...*os.File) {
	for _, file := range files {
		file.Close()
	}
}

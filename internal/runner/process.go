package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/charmbracelet/x/ansi"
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
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Start()
	closeAll(outputDone, questionsDone, answersRead)
	if err != nil {
		stop()
		closeAll(output, questions, answers)
		return nil, err
	}
	p := &Process{
		stop:    stop,
		answers: answers,
		events:  make(chan Event),
		dropped: make(chan struct{}),
		exited:  make(chan struct{}),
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
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		p.closeAnswers()
	}()
	var reading sync.WaitGroup
	reading.Go(func() {
		lines := bufio.NewReader(output)
		for {
			line, err := lines.ReadString('\n')
			if line != "" {
				p.send(Event{Output: cleanLine(line)})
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
				p.send(Event{Question: part})
			}
		}
	})
	err := cmd.Wait()
	p.stop()
	<-done
	close(p.exited)
	reading.Wait()
	closeAll(output, questions)
	p.send(Event{Ended: true, Err: err})
}

func (p *Process) send(event Event) {
	select {
	case p.events <- event:
	case <-p.dropped:
	}
}

func cleanLine(line string) string {
	line = strings.TrimRight(line, "\r\n")
	if cut := strings.LastIndex(line, "\r"); cut >= 0 {
		line = line[cut+1:]
	}
	return strings.ReplaceAll(ansi.Strip(line), "\t", "    ")
}

func closeAll(files ...*os.File) {
	for _, file := range files {
		file.Close()
	}
}

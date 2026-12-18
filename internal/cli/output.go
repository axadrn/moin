package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/charmbracelet/colorprofile"
	"golang.org/x/term"
)

func colors(w io.Writer) io.Writer {
	return colorprofile.NewWriter(w, os.Environ())
}

func raw(w io.Writer) io.Writer {
	if colors, ok := w.(*colorprofile.Writer); ok {
		return colors.Forward
	}
	return w
}

func isTTY(w io.Writer) bool {
	writer, ok := w.(*colorprofile.Writer)
	return ok && writer.Profile > colorprofile.NoTTY
}

func hasColor(w io.Writer) bool {
	writer, ok := w.(*colorprofile.Writer)
	return ok && writer.Profile > colorprofile.ASCII
}

func command(w io.Writer, text string) string {
	if hasColor(w) {
		return terminal.Accent.Render(text)
	}
	return "`" + text + "`"
}

func commands(w io.Writer, message string) string {
	parts := strings.Split(message, "`")
	if len(parts)%2 == 0 {
		return message
	}
	var out strings.Builder
	for index, part := range parts {
		if index%2 == 1 {
			part = command(w, part)
		}
		out.WriteString(part)
	}
	return out.String()
}

func done(w io.Writer, format string, args ...any) {
	fmt.Fprintln(w, terminal.Done(commands(w, fmt.Sprintf(format, args...))))
}

func step(w io.Writer, format string, args ...any) {
	fmt.Fprintln(w, terminal.Step(commands(w, fmt.Sprintf(format, args...))))
}

func warn(w io.Writer, text string) {
	fmt.Fprintln(w, terminal.Warn(commands(w, text)))
}

func note(w io.Writer, text string) {
	fmt.Fprintln(w, terminal.Note(text))
}

func hint(w io.Writer, lead, next string) {
	fmt.Fprintln(w, terminal.Hint(lead, command(w, next)))
}

func noServers(w io.Writer) {
	fmt.Fprintln(w, "No servers yet.")
	hint(w, "Add one:", build.Name+" servers add <user@host>")
}

var errReported = errors.New("reported")

func printError(w io.Writer, err error) {
	width := 0
	if isTTY(w) {
		width = terminalWidth()
	}
	fmt.Fprintln(w, strings.Join(terminal.Hang(terminal.Failed(""), commands(w, explain(err)), width), "\n"))
}

func explain(err error) string {
	return err.Error()
}

func printJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func table(w io.Writer, header []string, rows [][]string) {
	width := 0
	if isTTY(w) {
		width = terminalWidth()
	}
	fmt.Fprintln(w, terminal.Table(header, rows, width))
}

func badge(w io.Writer, styled, plain string) string {
	if isTTY(w) {
		return styled
	}
	return plain
}

type progress struct {
	w   io.Writer
	tty bool

	mu      sync.Mutex
	current string
	since   time.Time
	tail    []string
	frame   int
	drawn   int
	stop    chan struct{}
	stopped chan struct{}
}

func task(w io.Writer, text string, work func() error) error {
	p := newProgress(w, text)
	err := work()
	p.end(err != nil)
	return err
}

const (
	liveLines = 4
	keptLines = 12
)

func newProgress(w io.Writer, current string) *progress {
	p := &progress{w: w, tty: isTTY(w), current: current, since: time.Now(), stop: make(chan struct{}), stopped: make(chan struct{})}
	if !p.tty {
		fmt.Fprintln(w, terminal.Step(current))
		close(p.stopped)
		return p
	}
	go func() {
		defer close(p.stopped)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-p.stop:
				return
			case <-ticker.C:
				p.mu.Lock()
				p.frame++
				p.clear()
				p.draw()
				p.mu.Unlock()
			}
		}
	}()
	return p
}

func (p *progress) line(raw string) {
	text, isStep := terminal.LogLine(raw)
	if text == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.tty {
		switch {
		case !isStep:
			fmt.Fprintln(p.w, toolLine(text, 0))
		case !strings.HasSuffix(text, " is live"):
			fmt.Fprintln(p.w, terminal.Step(text))
		}
		return
	}
	p.clear()
	switch {
	case !isStep:
		p.tail = append(p.tail, text)
		if len(p.tail) > keptLines {
			p.tail = p.tail[len(p.tail)-keptLines:]
		}
	case strings.HasSuffix(text, " is live"):
		p.finish(false)
	case strings.HasPrefix(text, "deploy failed"):
		p.finish(true)
		fmt.Fprintln(p.w, terminal.Step(text))
	default:
		p.finish(false)
		p.current, p.since = text, time.Now()
	}
	p.draw()
}

func (p *progress) finish(failed bool) {
	if p.current == "" {
		return
	}
	took := terminal.Took(time.Since(p.since))
	if failed {
		for _, line := range p.tail {
			fmt.Fprintln(p.w, toolLine(line, terminalWidth()))
		}
		fmt.Fprintln(p.w, terminal.Failed(p.current+took))
	} else {
		fmt.Fprintln(p.w, terminal.Done(p.current+took))
	}
	p.current, p.tail = "", nil
}

func (p *progress) draw() {
	if !p.tty || p.current == "" {
		return
	}
	width := terminalWidth()
	took := terminal.Took(time.Since(p.since))
	lines := []string{terminal.Spinner(p.frame) + " " + terminal.Fit(p.current, max(width-2-lipgloss.Width(took), 10)) + took}
	for _, line := range p.tail[max(len(p.tail)-liveLines, 0):] {
		lines = append(lines, toolLine(line, width))
	}
	fmt.Fprint(p.w, strings.Join(lines, "\n"))
	p.drawn = len(lines)
}

func toolLine(line string, width int) string {
	if width > 0 {
		line = terminal.Fit(line, max(width-5, 10))
	}
	return "    " + terminal.Noise(line)
}

func (p *progress) clear() {
	if p.drawn == 0 {
		return
	}
	fmt.Fprint(p.w, "\r\x1b[2K"+strings.Repeat("\x1b[1A\x1b[2K", p.drawn-1))
	p.drawn = 0
}

func (p *progress) end(failed bool) {
	if p.tty {
		close(p.stop)
	}
	<-p.stopped
	p.mu.Lock()
	defer p.mu.Unlock()
	p.clear()
	if p.tty {
		p.finish(failed)
	}
}

func terminalWidth() int {
	if columns, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && columns > 0 {
		return columns
	}
	return 80
}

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

// colors wraps stdout and stderr: colors only on a terminal without
// NO_COLOR, plain text for pipes and CI.
func colors(w io.Writer) io.Writer {
	return colorprofile.NewWriter(w, os.Environ())
}

// raw is w without the writer of colors, which takes out or changes colors a
// terminal cannot show. Bytes from a server, like a copy, the output of
// exec or an app's logs, go out through it as they are.
func raw(w io.Writer) io.Writer {
	if colors, ok := w.(*colorprofile.Writer); ok {
		return colors.Forward
	}
	return w
}

// isTTY reports whether w is a terminal, so spinners and symbols make sense.
func isTTY(w io.Writer) bool {
	writer, ok := w.(*colorprofile.Writer)
	return ok && writer.Profile > colorprofile.NoTTY
}

// hasColor reports whether w shows colors.
func hasColor(w io.Writer) bool {
	writer, ok := w.(*colorprofile.Writer)
	return ok && writer.Profile > colorprofile.ASCII
}

// command renders a command people type next: in the accent on a color
// terminal, in backticks everywhere else.
func command(w io.Writer, text string) string {
	if hasColor(w) {
		return terminal.Accent.Render(text)
	}
	return "`" + text + "`"
}

// commands renders every `command` in a message like command does.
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

// done writes a result: ✓ and the text.
func done(w io.Writer, format string, args ...any) {
	fmt.Fprintln(w, terminal.Done(commands(w, fmt.Sprintf(format, args...))))
}

// step writes a step: → and the text.
func step(w io.Writer, format string, args ...any) {
	fmt.Fprintln(w, terminal.Step(commands(w, fmt.Sprintf(format, args...))))
}

// warn writes what needs you: ! and the text.
func warn(w io.Writer, text string) {
	fmt.Fprintln(w, terminal.Warn(commands(w, text)))
}

// note writes a quiet line, indented under a result.
func note(w io.Writer, text string) {
	fmt.Fprintln(w, terminal.Note(text))
}

// hint writes the next thing to do, indented under a result, with the
// command in the accent.
func hint(w io.Writer, lead, next string) {
	fmt.Fprintln(w, terminal.Hint(lead, command(w, next)))
}

// noServers says there is no server yet, and how to add one.
func noServers(w io.Writer) {
	fmt.Fprintln(w, "No servers yet.")
	hint(w, "Add one:", build.Name+" servers add <user@host>")
}

// errReported is an error whose message is already on the screen.
var errReported = errors.New("reported")

// printError writes an error as ✗ and a sentence that says what to do.
// On a terminal it wraps at spaces, never in a word.
func printError(w io.Writer, err error) {
	width := 0
	if isTTY(w) {
		width = terminalWidth()
	}
	fmt.Fprintln(w, strings.Join(terminal.Hang(terminal.Failed(""), commands(w, explain(err)), width), "\n"))
}

// explain is what an error says. It is never capitalized: it may start
// with the name of a server, an app or a domain, which are lowercase.
func explain(err error) string {
	return err.Error()
}

// printJSON writes value as indented JSON, for --json.
func printJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

// table writes aligned columns under a muted header. On a terminal the
// last column is cut to its width, so a row never wraps.
func table(w io.Writer, header []string, rows [][]string) {
	width := 0
	if isTTY(w) {
		width = terminalWidth()
	}
	fmt.Fprintln(w, terminal.Table(header, rows, width))
}

// badge is a colored status with its symbol on a terminal, the plain word in
// pipes, so scripts can read the columns.
func badge(w io.Writer, styled, plain string) string {
	if isTTY(w) {
		return styled
	}
	return plain
}

// progress prints a log as it streams, like the log of a deploy.
//
// On a terminal every step of the server gets one line: a spinner while
// it runs, then ✓ and how long it took. The tool output of the running
// step, like docker's build lines, shows as its last few lines, dimmed,
// and goes away when the step is done. When it fails, the lines that say
// why stay on the screen.
//
// Without a terminal, as in CI, every line is printed as it comes.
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

// task runs work as one step: a spinner while it runs, then ✓ or ✗
// and how long it took.
func task(w io.Writer, text string, work func() error) error {
	p := newProgress(w, text)
	err := work()
	p.end(err != nil)
	return err
}

// liveLines is how many tool lines show under the running step; keptLines
// how many stay on the screen when it fails.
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

// line takes one line of the log.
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
			// "v2 is live" the result says, with the address, after the
			// wait for a new address's certificate.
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
		// The result says it, with the address.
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

// finish writes the running step as done, or as failed with the lines
// that say why; the caller holds mu.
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

// draw writes the spinner with the running step and its last tool lines;
// the caller holds mu.
func (p *progress) draw() {
	if !p.tty || p.current == "" {
		return
	}
	// One row each: a wrapped line would not clear.
	width := terminalWidth()
	took := terminal.Took(time.Since(p.since))
	lines := []string{terminal.Spinner(p.frame) + " " + terminal.Fit(p.current, max(width-2-lipgloss.Width(took), 10)) + took}
	for _, line := range p.tail[max(len(p.tail)-liveLines, 0):] {
		lines = append(lines, toolLine(line, width))
	}
	fmt.Fprint(p.w, strings.Join(lines, "\n"))
	p.drawn = len(lines)
}

// toolLine is one line of tool output under a step, indented, as Noise
// shows it. With a width it is cut to fit in one row.
func toolLine(line string, width int) string {
	if width > 0 {
		line = terminal.Fit(line, max(width-5, 10))
	}
	return "    " + terminal.Noise(line)
}

// clear removes what draw wrote; the caller holds mu.
func (p *progress) clear() {
	if p.drawn == 0 {
		return
	}
	fmt.Fprint(p.w, "\r\x1b[2K"+strings.Repeat("\x1b[1A\x1b[2K", p.drawn-1))
	p.drawn = 0
}

// end stops the spinner and writes the last step as done, or as failed.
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

// terminalWidth is how many columns the terminal has, 80 when it does
// not say.
func terminalWidth() int {
	if columns, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && columns > 0 {
		return columns
	}
	return 80
}

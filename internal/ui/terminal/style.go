// Package terminal is the look of moin in the terminal, for the CLI and
// the TUI alike: the colors, symbols and text styles, and the parts built
// from them, one per job: the questions (picker, input, confirm), the
// lines that say how something went, tables, rows, keys and the spinner.
// It is the terminal's sibling of the site's kit in internal/ui/components.
package terminal

import (
	"image/color"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
)

// The grays follow the terminal's background, light or dark: SetDark
// sets them. Line is a hairline rule, Border the frame of a window.
var (
	Line   color.Color
	Border color.Color
)

// Symbols. Status symbols always come with a word, never alone.
const (
	SymbolLive    = "●"
	SymbolRunning = "◐"
	SymbolFailed  = "✗"
	SymbolIdle    = "○"
	SymbolDone    = "✓"
	SymbolStep    = "→"
	SymbolWarn    = "!"
	// SymbolSelected marks the selected row of a list.
	SymbolSelected = "▌"
)

// Text styles. Colors carry status only, green, amber and red; the brand
// is monochrome, like the web UI. The accent is bold text in the
// terminal's own foreground color, so it works on light and dark
// terminals. Muted and Dim are set by SetDark.
var (
	Bold    = lipgloss.NewStyle().Bold(true)
	Muted   lipgloss.Style
	Dim     lipgloss.Style
	Accent  = lipgloss.NewStyle().Bold(true)
	Mark    = lipgloss.NewStyle().Reverse(true).Bold(true).Padding(0, 1)
	Success = lipgloss.NewStyle().Foreground(lipgloss.Color("#3FCF7A"))
	Warning = lipgloss.NewStyle().Foreground(lipgloss.Color("#F2B544"))
	Danger  = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF5A4E"))
)

func init() { SetDark(true) }

// SetDark sets the grays for a dark or a light background. The CLI asks
// the terminal once, the TUI hears it from Bubble Tea. Until then they
// are the ones for dark, which most terminals have.
func SetDark(dark bool) {
	pick := lipgloss.LightDark(dark)
	Muted = lipgloss.NewStyle().Foreground(pick(lipgloss.Color("#52525b"), lipgloss.Color("#a1a1aa")))
	Dim = lipgloss.NewStyle().Foreground(pick(lipgloss.Color("#a1a1aa"), lipgloss.Color("#52525b")))
	Line = pick(lipgloss.Color("#e4e4e7"), lipgloss.Color("#27272a"))
	Border = pick(lipgloss.Color("#d4d4d8"), lipgloss.Color("#3f3f46"))
}

// Status kinds map every status word of servers, apps and deploys to one look.
type Status int

const (
	StatusIdle Status = iota
	StatusLive
	StatusRunning
	StatusFailed
	// StatusWaiting is a server whose daemon never connected: hollow, in the
	// running color.
	StatusWaiting
	// StatusDone is a deploy that succeeded but is no longer live.
	StatusDone
	// StatusOK is all good, like a backup that restored fine.
	StatusOK
	// StatusWarn needs you, like a database with no copy yet.
	StatusWarn
)

// StatusOf maps a status word to its kind: online, live, succeeded and a
// running app are live; deploying is running; waiting waits; failed,
// offline, crashed and unreachable are failed; everything else, like a
// stopped app, is idle.
func StatusOf(word string) Status {
	switch word {
	case "online", "live", "succeeded", "running":
		return StatusLive
	case "deploying":
		return StatusRunning
	case "waiting":
		return StatusWaiting
	case "failed", "offline", "crashed", "unreachable":
		return StatusFailed
	}
	return StatusIdle
}

// Symbol is the symbol of a status kind.
func Symbol(status Status) string {
	switch status {
	case StatusLive:
		return SymbolLive
	case StatusRunning:
		return SymbolRunning
	case StatusFailed:
		return SymbolFailed
	case StatusDone, StatusOK:
		return SymbolDone
	case StatusWarn:
		return SymbolWarn
	}
	return SymbolIdle
}

// Of is the text style of a status kind.
func Of(status Status) lipgloss.Style {
	switch status {
	case StatusLive, StatusOK:
		return Success
	case StatusRunning, StatusWaiting, StatusWarn:
		return Warning
	case StatusFailed:
		return Danger
	}
	return Muted
}

// Badge renders a status as its colored symbol and text, like "● live v3".
func Badge(status Status, text string) string {
	return Of(status).Render(Symbol(status) + " " + text)
}

// State is the badge of a status word, like "● running" for an app.
func State(word string) string {
	return Badge(StatusOf(word), word)
}

// steps are how the daemon's own deploy log lines start (logf in
// internal/daemon/apps.go); every other line is tool output.
var steps = []string{"downloading the source", "pulling ", "detected ", "building", "starting", "rolling back to ", "database ", "health check ", "waiting for the certificate", "deploy failed: "}

// LogLine sorts a deploy log line. Steps are what the daemon says ("building",
// "health check …"); everything else is tool output such as docker build
// lines. text is the line without the indent docker adds.
func LogLine(line string) (text string, step bool) {
	text = strings.TrimRight(line, " \t\r")
	for _, prefix := range steps {
		if strings.HasPrefix(text, prefix) {
			return text, true
		}
	}
	if number, ok := strings.CutSuffix(text, " is live"); ok && strings.HasPrefix(number, "v") {
		return text, true
	}
	return strings.TrimLeft(text, " \t"), false
}

// Noise renders tool output in a deploy log: dimmed, errors in the failed
// color so they stand out of the build noise.
func Noise(text string) string {
	lower := strings.ToLower(text)
	if strings.Contains(lower, "error") || strings.Contains(lower, "failed") {
		return Danger.Render(text)
	}
	return Dim.Render(text)
}

// SplitAppLog splits a line of an app's logs, as docker compose logs
// --timestamps prints it, like "web-1  | 2026-11-27T16:39:08.672Z hello",
// into the container, the time as docker wrote it and the text. A part
// it does not find stays empty, and the text keeps the rest.
func SplitAppLog(line string) (container, stamp, text string) {
	text = strings.TrimRight(line, "\r\n")
	if name, after, ok := strings.Cut(text, " | "); ok {
		container, text = strings.TrimSpace(name), after
	}
	first, after, _ := strings.Cut(text, " ")
	if _, err := time.Parse(time.RFC3339Nano, first); err == nil {
		stamp, text = first, after
	}
	return container, stamp, text
}

// AppLog renders a line of an app's logs for people: the time in the
// terminal's time zone and the container dimmed, the text as it is.
func AppLog(line string) string {
	container, stamp, text := SplitAppLog(line)
	head := container
	if at, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
		head = strings.TrimSpace(at.Local().Format("15:04:05") + " " + container)
	}
	if head == "" {
		return text
	}
	return Dim.Render(head) + "  " + text
}

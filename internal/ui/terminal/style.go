package terminal

import (
	"image/color"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
)

var (
	Line   color.Color
	Border color.Color
)

type gray struct{ light, either, dark string }

var (
	mutedGray  = gray{"#52525b", "#71717a", "#a1a1aa"}
	dimGray    = gray{"#a1a1aa", "#71717a", "#52525b"}
	lineGray   = gray{"#e4e4e7", "#71717a", "#27272a"}
	borderGray = gray{"#d4d4d8", "#71717a", "#3f3f46"}
)

const (
	SymbolLive     = "●"
	SymbolRunning  = "◐"
	SymbolFailed   = "✗"
	SymbolIdle     = "○"
	SymbolDone     = "✓"
	SymbolStep     = "→"
	SymbolWarn     = "!"
	SymbolSelected = "▌"
)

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

func init() { setGrays(func(g gray) string { return g.either }) }

func SetDark(dark bool) {
	setGrays(func(g gray) string {
		if dark {
			return g.dark
		}
		return g.light
	})
}

func setGrays(shade func(gray) string) {
	Muted = lipgloss.NewStyle().Foreground(lipgloss.Color(shade(mutedGray)))
	Dim = lipgloss.NewStyle().Foreground(lipgloss.Color(shade(dimGray)))
	Line = lipgloss.Color(shade(lineGray))
	Border = lipgloss.Color(shade(borderGray))
}

type Status int

const (
	StatusIdle Status = iota
	StatusLive
	StatusRunning
	StatusFailed
	StatusWaiting
	StatusDone
	StatusOK
	StatusWarn
)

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

func Badge(status Status, text string) string {
	return Of(status).Render(Symbol(status) + " " + text)
}

func State(word string) string {
	return Badge(StatusOf(word), word)
}

var steps = []string{"downloading the source", "pulling ", "detected ", "building", "starting", "rolling back to ", "database ", "health check ", "waiting for the certificate", "deploy failed: "}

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

func Noise(text string) string {
	lower := strings.ToLower(text)
	if strings.Contains(lower, "error") || strings.Contains(lower, "failed") {
		return Danger.Render(text)
	}
	return Dim.Render(text)
}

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

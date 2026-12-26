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
	mutedGray   = gray{"#6b685f", "#8a867c", "#9a968b"}
	dimGray     = gray{"#9e9a8f", "#7a766c", "#5e5b54"}
	lineGray    = gray{"#e3dfd5", "#3a3834", "#2b2a27"}
	borderGray  = gray{"#d5d0c4", "#5e5b54", "#3a3834"}
	successTone = gray{"#2f7d4c", "#499965", "#63b57f"}
	warningTone = gray{"#a66d1f", "#bf8830", "#d9a441"}
	dangerTone  = gray{"#b83b32", "#cc534a", "#e06c62"}
)

const (
	SymbolLive    = "●"
	SymbolRunning = "◐"
	SymbolFailed  = "✗"
	SymbolIdle    = "○"
	SymbolDone    = "✓"
	SymbolStep    = "→"
	SymbolWarn    = "!"
)

var (
	Bold    = lipgloss.NewStyle().Bold(true)
	Muted   lipgloss.Style
	Dim     lipgloss.Style
	Accent  = lipgloss.NewStyle().Bold(true)
	Mark    = lipgloss.NewStyle().Reverse(true).Bold(true).Padding(0, 1)
	Success lipgloss.Style
	Warning lipgloss.Style
	Danger  lipgloss.Style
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
	Success = lipgloss.NewStyle().Foreground(lipgloss.Color(shade(successTone)))
	Warning = lipgloss.NewStyle().Foreground(lipgloss.Color(shade(warningTone)))
	Danger = lipgloss.NewStyle().Foreground(lipgloss.Color(shade(dangerTone)))
}

type Status int

const (
	StatusIdle Status = iota
	StatusLive
	StatusRunning
	StatusFailed
	StatusOK
	StatusWarn
)

func StatusOf(word string) Status {
	switch word {
	case "live", "running":
		return StatusLive
	case "failed", "crashed":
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
	case StatusOK:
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
	case StatusRunning, StatusWarn:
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
	text = Sanitize(text)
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
	container, stamp, text := SplitAppLog(Sanitize(line))
	head := container
	if at, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
		head = strings.TrimSpace(at.Local().Format("15:04:05") + " " + container)
	}
	if head == "" {
		return text
	}
	return Dim.Render(head) + "  " + text
}

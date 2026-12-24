package terminal

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
)

type RowState int

const (
	RowIdle RowState = iota
	RowHover
	RowActive
	RowFocused
)

func Row(text string, selected bool) string {
	if selected {
		return paintRow(text, Border, true)
	}
	return " " + text + " "
}

func FillRow(text string, width int, state RowState) string {
	inner := max(width-2, 1)
	content := Pad(Fit(text, inner), inner)
	switch state {
	case RowFocused:
		return paintRow(content, Border, true)
	case RowActive:
		return paintRow(content, Line, true)
	case RowHover:
		return paintRow(content, Line, false)
	default:
		return " " + content + " "
	}
}

func paintRow(content string, bg color.Color, bold bool) string {
	style := lipgloss.NewStyle().Background(bg)
	if bold {
		style = style.Bold(true)
	}
	prefix := bgSequence(bg, bold)
	if prefix == "" {
		return style.Render(" " + content + " ")
	}
	body := strings.ReplaceAll(content, "\x1b[0m", "\x1b[0m"+prefix)
	body = strings.ReplaceAll(body, "\x1b[m", "\x1b[m"+prefix)
	return prefix + " " + body + " \x1b[0m"
}

func bgSequence(bg color.Color, bold bool) string {
	style := lipgloss.NewStyle().Background(bg)
	if bold {
		style = style.Bold(true)
	}
	rendered := style.Render("\x00")
	seq, _, ok := strings.Cut(rendered, "\x00")
	if !ok {
		return ""
	}
	return seq
}

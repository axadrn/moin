package terminal

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// Fit cuts text to width cells, ending with … when it was longer, so a
// line never wraps. Colors stay.
func Fit(text string, width int) string {
	switch {
	case width <= 0:
		return ""
	case lipgloss.Width(text) <= width:
		return text
	case width == 1:
		return lipgloss.NewStyle().MaxWidth(1).Render(text)
	}
	return lipgloss.NewStyle().MaxWidth(width-1).Render(text) + "…"
}

// Pad fills text with spaces to width cells.
func Pad(text string, width int) string {
	return text + strings.Repeat(" ", max(width-lipgloss.Width(text), 0))
}

// Wrap breaks plain text into lines of at most width cells, at spaces.
func Wrap(text string, width int) []string {
	if width <= 0 {
		return []string{text}
	}
	lines := strings.Split(lipgloss.NewStyle().Width(width).Render(text), "\n")
	for index := range lines {
		lines[index] = strings.TrimRight(lines[index], " ")
	}
	return lines
}

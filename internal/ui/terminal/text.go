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

// Spread puts left at the start of a line of width cells and right at
// its end. Without room for both, it is left alone, cut to width.
func Spread(left, right string, width int) string {
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 2 {
		return Fit(left, width)
	}
	return left + strings.Repeat(" ", gap) + right
}

// Hang wraps text to width cells under lead, like the ✗ of Failed("")
// or an indent: lead on the first line, as many spaces on the rest.
// Without a width it does not wrap.
func Hang(lead, text string, width int) []string {
	indent := strings.Repeat(" ", lipgloss.Width(lead))
	if width > 0 {
		width = max(width-len(indent), 12)
	}
	lines := Wrap(text, width)
	for index := range lines {
		if index == 0 {
			lines[index] = lead + lines[index]
		} else {
			lines[index] = indent + lines[index]
		}
	}
	return lines
}

// Wrap breaks text into lines of at most width cells, at spaces. Colors
// stay on every line.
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

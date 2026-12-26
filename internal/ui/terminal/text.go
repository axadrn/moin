package terminal

import (
	"strings"

	"charm.land/lipgloss/v2"
)

func Width(text string) int {
	return lipgloss.Width(strings.ReplaceAll(text, "\t", "    "))
}

func Fit(text string, width int) string {
	text = cleanStyled(text)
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

func Pad(text string, width int) string {
	return text + strings.Repeat(" ", max(width-Width(text), 0))
}

func Spread(left, right string, width int) string {
	gap := width - Width(left) - Width(right)
	if gap < 2 {
		return Fit(left, width)
	}
	return left + strings.Repeat(" ", gap) + right
}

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

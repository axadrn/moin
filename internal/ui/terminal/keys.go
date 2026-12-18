package terminal

import "charm.land/lipgloss/v2"

func Keys(width int, pairs ...string) string {
	return KeyLines(width, pairs...)[0]
}

func KeyLines(width int, pairs ...string) []string {
	separator := Dim.Render(" · ")
	lines := []string{""}
	for index := 0; index+1 < len(pairs); index += 2 {
		pair := Bold.Render(pairs[index]) + " " + Muted.Render(pairs[index+1])
		last := len(lines) - 1
		switch {
		case lines[last] == "":
			lines[last] = pair
		case width > 0 && lipgloss.Width(lines[last]+separator+pair) > width:
			lines = append(lines, pair)
		default:
			lines[last] += separator + pair
		}
	}
	return lines
}

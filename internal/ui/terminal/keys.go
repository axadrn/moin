package terminal

import "charm.land/lipgloss/v2"

// Keys is the line of the keys that work now, as pairs of a key and what
// it does: the key bold, what it does muted. With a width, the pairs at
// the end that would not fit are left out.
func Keys(width int, pairs ...string) string {
	separator := Dim.Render(" · ")
	line := ""
	for index := 0; index+1 < len(pairs); index += 2 {
		pair := Bold.Render(pairs[index]) + " " + Muted.Render(pairs[index+1])
		if line != "" {
			pair = separator + pair
		}
		if width > 0 && lipgloss.Width(line+pair) > width {
			break
		}
		line += pair
	}
	return line
}

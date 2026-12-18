package terminal

import (
	"strings"

	"charm.land/lipgloss/v2"
)

func Table(header []string, rows [][]string, width int) string {
	all := rows
	if header != nil {
		all = append([][]string{header}, rows...)
	}
	widths := []int{}
	for _, row := range all {
		for column, cell := range row {
			if column == len(widths) {
				widths = append(widths, 0)
			}
			widths[column] = max(widths[column], lipgloss.Width(cell))
		}
	}
	room := 0
	if width > 0 && len(widths) > 0 {
		room = width
		for _, each := range widths[:len(widths)-1] {
			room -= each + 3
		}
	}
	line := func(row []string) string {
		cells := make([]string, len(row))
		for column, cell := range row {
			switch {
			case column < len(row)-1:
				cell = Pad(cell, widths[column])
			case room > 10:
				cell = Fit(cell, room)
			}
			cells[column] = cell
		}
		return strings.Join(cells, "   ")
	}
	lines := []string{}
	if header != nil {
		lines = append(lines, Muted.Render(line(header)))
	}
	for _, row := range rows {
		lines = append(lines, line(row))
	}
	return strings.Join(lines, "\n")
}

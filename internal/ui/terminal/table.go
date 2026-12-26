package terminal

import (
	"strings"

	"charm.land/lipgloss/v2"
)

func cleanCells(row []string) []string {
	if row == nil {
		return nil
	}
	out := make([]string, len(row))
	for i, cell := range row {
		out[i] = cleanStyled(cell)
	}
	return out
}

func Table(header []string, rows [][]string, width int) string {
	cleanHeader := cleanCells(header)
	cleanRows := make([][]string, len(rows))
	for i, row := range rows {
		cleanRows[i] = cleanCells(row)
	}
	all := cleanRows
	if cleanHeader != nil {
		all = append([][]string{cleanHeader}, cleanRows...)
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
	if cleanHeader != nil {
		lines = append(lines, Muted.Render(line(cleanHeader)))
	}
	for _, row := range cleanRows {
		lines = append(lines, line(row))
	}
	return strings.Join(lines, "\n")
}

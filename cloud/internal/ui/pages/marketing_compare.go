package pages

import (
	"fmt"
	"slices"
	"strings"

	"github.com/axadrn/moin/cloud/internal/brand"
	"github.com/axadrn/moin/cloud/internal/compare"
	"github.com/axadrn/moin/cloud/internal/ui/marketing"
)

// compareIndexDescription names the first tools and counts the rest, for
// /compare in search.
func compareIndexDescription() string {
	names := make([]string, 0, 3)
	for _, competitor := range compare.Competitors[:3] {
		names = append(names, competitor.Name)
	}
	return fmt.Sprintf("%s next to %s and %d more tools. Fact by fact, from each tool's own docs.", brand.Name, strings.Join(names, ", "), len(compare.Competitors)-len(names))
}

// homeCompare is the home table: this tool, then the others, each with
// its answer to the facts of homeCompareRows.
func homeCompare() marketing.CompareProps {
	rows := homeCompareRows()
	p := marketing.CompareProps{}
	for _, row := range rows {
		p.Rows = append(p.Rows, compare.Rows[row].Label)
	}
	column := func(name string, featured bool, cell func(row int) compare.Cell) marketing.CompareColumn {
		col := marketing.CompareColumn{Name: name, Featured: featured}
		for _, row := range rows {
			c := cell(row)
			col.Cells = append(col.Cells, marketing.CompareCell{Mark: string(c.Mark), Title: c.Short})
		}
		return col
	}
	p.Columns = append(p.Columns, column(brand.Name, true, func(row int) compare.Cell { return compare.Rows[row].Ours }))
	for _, competitor := range compare.Competitors {
		p.Columns = append(p.Columns, column(competitor.Name, false, func(row int) compare.Cell { return competitor.Cells[row] }))
	}
	return p
}

// homeCompareLabels are the facts the home page shows: who commands the
// server, what is open to the internet, the daily check, and who notices
// a dead server.
var homeCompareLabels = []string{
	"Only you can command your server",
	"Closed to the internet",
	"Restored and checked every day",
	"Notices when a server is gone",
}

// homeCompareRows are the places of homeCompareLabels in compare.Rows, in
// the table's order. A new row in compare.Rows never moves them.
func homeCompareRows() []int {
	var rows []int
	for i, row := range compare.Rows {
		if slices.Contains(homeCompareLabels, row.Label) {
			rows = append(rows, i)
		}
	}
	return rows
}

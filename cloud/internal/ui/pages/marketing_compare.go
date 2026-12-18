package pages

import (
	"fmt"
	"slices"
	"strings"

	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/cloud/internal/ui/marketing"
	"github.com/axadrn/moin/internal/build"
)

func compareIndexDescription() string {
	names := make([]string, 0, 3)
	for _, competitor := range model.Competitors[:3] {
		names = append(names, competitor.Name)
	}
	return fmt.Sprintf("%s next to %s and %d more tools. Fact by fact, from each tool's own docs.", build.Name, strings.Join(names, ", "), len(model.Competitors)-len(names))
}

func homeCompare() marketing.CompareProps {
	rows := homeCompareRows()
	p := marketing.CompareProps{}
	for _, row := range rows {
		p.Rows = append(p.Rows, model.CompareRows[row].Label)
	}
	column := func(name string, featured bool, cell func(row int) model.CompareCell) marketing.CompareColumn {
		col := marketing.CompareColumn{Name: name, Featured: featured}
		for _, row := range rows {
			c := cell(row)
			col.Cells = append(col.Cells, marketing.CompareCell{Mark: string(c.Mark), Title: c.Short})
		}
		return col
	}
	p.Columns = append(p.Columns, column(build.Name, true, func(row int) model.CompareCell { return model.CompareRows[row].Ours }))
	for _, competitor := range model.Competitors {
		p.Columns = append(p.Columns, column(competitor.Name, false, func(row int) model.CompareCell { return competitor.Cells[row] }))
	}
	return p
}

var homeCompareLabels = []string{
	"Only you can command your server",
	"Closed to the internet",
	"Restored and checked every day",
	"Notices when a server is gone",
}

func homeCompareRows() []int {
	var rows []int
	for i, row := range model.CompareRows {
		if slices.Contains(homeCompareLabels, row.Label) {
			rows = append(rows, i)
		}
	}
	return rows
}

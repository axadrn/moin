package pages

import (
	"fmt"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/components"
	"github.com/axadrn/moin/site/internal/model"
)

func compareIndexDescription() string {
	names := make([]string, 0, 3)
	for _, competitor := range model.Competitors[:3] {
		names = append(names, competitor.Name)
	}
	return fmt.Sprintf("%s next to %s and %d more tools. Fact by fact, from each tool's own docs.", build.Name, strings.Join(names, ", "), len(model.Competitors)-len(names))
}

func homeCompare() components.CompareProps {
	rows := homeCompareRows()
	p := components.CompareProps{}
	for _, row := range rows {
		p.Rows = append(p.Rows, model.CompareRows[row].Label)
	}
	buildCol := func(name, href string, featured bool, cell func(row int) model.CompareCell) components.CompareColumn {
		col := components.CompareColumn{Name: name, Href: href, Featured: featured}
		for _, row := range rows {
			c := cell(row)
			cc := components.CompareCell{Mark: string(c.Mark), Title: c.Short}
			if c.Mark == "" {
				cc.Text = c.Short
			}
			col.Cells = append(col.Cells, cc)
		}
		return col
	}
	p.Columns = append(p.Columns, buildCol(build.Name, "/docs/security", true, func(row int) model.CompareCell { return model.CompareRows[row].Ours }))
	for _, competitor := range model.Competitors {
		p.Columns = append(p.Columns, buildCol(competitor.Name, "/compare/"+competitor.Slug, false, func(row int) model.CompareCell { return competitor.Cells[row] }))
	}
	return p
}

var homeCompareLabels = []string{
	"Only you can command your server",
	"Closed to the internet",
	"The web proxy can't control Docker",
	"A break-in stays on one server",
	"Database backups",
	"Restored and checked every day",
	"Signed releases, checked",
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

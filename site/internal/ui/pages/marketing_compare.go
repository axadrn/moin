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
	return fmt.Sprintf("%s next to %s and %d more tools. Fact by fact, from each tool's own docs and code.", build.Name, strings.Join(names, ", "), len(model.Competitors)-len(names))
}

func homeCompare() components.CompareProps {
	rows := homeCompareRows()
	p := components.CompareProps{}
	for _, row := range rows {
		p.Rows = append(p.Rows, model.CompareRows[row].Label)
	}
	p.Columns = append(p.Columns, homeCompareColumn(build.Name, "/docs/security", true, rows, func(row int) model.CompareCell {
		return model.CompareRows[row].Ours
	}))
	for _, competitor := range model.Competitors {
		p.Columns = append(p.Columns, homeCompareColumn(competitor.Name, "/compare/"+competitor.Slug, false, rows, func(row int) model.CompareCell {
			return competitor.Cells[row]
		}))
	}
	return p
}

func homeCompareColumn(name, href string, featured bool, rows []int, cell func(int) model.CompareCell) components.CompareColumn {
	col := components.CompareColumn{Name: name, Href: href, Featured: featured}
	yesCount := 0
	total := 0
	for _, row := range rows {
		c := cell(row)
		ours := model.CompareRows[row].Ours.Mark
		counted := ours.Counted() && c.Mark.Counted()
		if counted {
			total++
		}
		if counted && c.Mark == model.MarkYes {
			yesCount++
		}
		cc := components.CompareCell{Mark: string(c.Mark), Title: c.Short}
		if c.Mark == "" {
			cc.Text = c.Short
		}
		col.Cells = append(col.Cells, cc)
	}
	col.Caption = fmt.Sprintf("%d / %d", yesCount, total)
	return col
}

var homeCompareLabels = []string{
	"Only you can command your server",
	"Can close every public TCP port",
	"The web proxy can't control Docker",
	"A break-in stays on one server",
	"Database backups",
	"Restored and checked every day",
	"Signed releases, checked",
	"Zero-downtime deploys",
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

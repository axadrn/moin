package pages

import (
	"fmt"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/components"
	"github.com/axadrn/moin/site/internal/model"
)

func compareTable(competitor model.Competitor) components.CompareProps {
	ours := components.CompareColumn{Name: build.Name, Featured: true}
	theirs := components.CompareColumn{Name: competitor.Name}
	var p components.CompareProps
	for i, row := range model.CompareRows {
		p.Rows = append(p.Rows, row.Label)
		p.Groups = append(p.Groups, row.Group)
		ours.Cells = append(ours.Cells, compareCell(row.Ours))
		theirs.Cells = append(theirs.Cells, compareCell(competitor.Cells[i]))
	}
	p.Columns = []components.CompareColumn{ours, theirs}
	return p
}

func compareCell(cell model.CompareCell) components.CompareCell {
	return components.CompareCell{Mark: string(cell.Mark), Text: cell.Short, Note: cell.Detail, Href: cell.Source}
}

func compareSources(competitor model.Competitor) string {
	return fmt.Sprintf("%s. From %s's own docs, read %s. Every answer links to where it is written. \"Not documented\" and a line without a mark count for neither side.", competitor.ScoreLine(), competitor.Name, competitor.Read)
}

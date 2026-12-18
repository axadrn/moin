package pages

import (
	"fmt"

	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/cloud/internal/ui/marketing"
	"github.com/axadrn/moin/internal/build"
)

func compareTable(competitor model.Competitor) marketing.CompareProps {
	ours := marketing.CompareColumn{Name: build.Name, Featured: true}
	theirs := marketing.CompareColumn{Name: competitor.Name}
	var p marketing.CompareProps
	for i, row := range model.CompareRows {
		p.Rows = append(p.Rows, row.Label)
		p.Groups = append(p.Groups, row.Group)
		ours.Cells = append(ours.Cells, compareCell(row.Ours))
		theirs.Cells = append(theirs.Cells, compareCell(competitor.Cells[i]))
	}
	p.Columns = []marketing.CompareColumn{ours, theirs}
	return p
}

func compareCell(cell model.CompareCell) marketing.CompareCell {
	return marketing.CompareCell{Mark: string(cell.Mark), Text: cell.Short, Note: cell.Detail, Href: cell.Source}
}

func compareSources(competitor model.Competitor) string {
	return fmt.Sprintf("%s. From %s's own docs, read %s. Every answer links to where it is written. \"Not documented\" and a line without a mark count for neither side.", competitor.ScoreLine(), competitor.Name, competitor.Read)
}

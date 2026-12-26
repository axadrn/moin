package pages

import (
	"fmt"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/components"
	"github.com/axadrn/moin/site/internal/model"
)

func compareTable(competitor model.Competitor) components.CompareProps {
	score := competitor.Score()
	ours := components.CompareColumn{
		Name:     build.Name,
		Caption:  fmt.Sprintf("%d / %d", score.Ours, score.Facts),
		Badge:    competitor.ScoreLine(),
		Featured: true,
	}
	theirs := components.CompareColumn{
		Name:    competitor.Name,
		Caption: fmt.Sprintf("%d / %d", score.Theirs, score.Facts),
	}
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

var compareSummaries = map[string]string{
	"coolify": "Coolify keeps a key to your servers. " + build.Name + " cloud never gets one.",
	"dokploy": "Dokploy logs in to your servers. With " + build.Name + " only you do.",
	"kamal":   "Kamal ships to many servers. " + build.Name + " tests your backups every day.",
	"uncloud": "uncloud joins many machines. " + build.Name + " tests your backups every day.",
	"dokku":   "Dokku leaves backup tests to you. " + build.Name + " runs one every day.",
}

func compareSummary(competitor model.Competitor) string {
	if summary, ok := compareSummaries[competitor.Slug]; ok {
		return summary
	}
	return competitor.Lead
}

func compareSources(competitor model.Competitor) string {
	return fmt.Sprintf("%s. From %s's own docs and code, read %s. Unknowns count for nobody.", competitor.ScoreLine(), competitor.Name, competitor.Read)
}

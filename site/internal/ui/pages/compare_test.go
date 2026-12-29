package pages

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/site/internal/model"
)

func TestHomeCompareScorecards(t *testing.T) {
	rows := homeCompareRows()
	total := 0
	for _, row := range rows {
		if model.CompareRows[row].Ours.Mark.Counted() {
			total++
		}
	}
	if total == 0 || total != len(rows) {
		t.Fatalf("counted home rows = %d, len(rows) = %d", total, len(rows))
	}

	props := homeCompare()
	if len(props.Columns) != 1+len(model.Competitors) {
		t.Fatalf("len(Columns) = %d, want %d", len(props.Columns), 1+len(model.Competitors))
	}

	ours := props.Columns[0]
	wantOurs := fmt.Sprintf("%d / %d", total, total)
	if ours.Name != build.Name || !ours.Featured {
		t.Errorf("featured column = %+v, want %q featured", ours, build.Name)
	}
	if ours.Caption != wantOurs {
		t.Errorf("featured caption = %q, want %q", ours.Caption, wantOurs)
	}
	if ours.Badge != "" {
		t.Errorf("featured home badge = %q, want empty", ours.Badge)
	}

	for i, competitor := range model.Competitors {
		col := props.Columns[i+1]
		yesCount, compTotal := countHomeScore(rows, competitor)
		wantCaption := fmt.Sprintf("%d / %d", yesCount, compTotal)
		if col.Name != competitor.Name || col.Featured {
			t.Errorf("column %d = %q featured=%v, want %q featured=false", i+1, col.Name, col.Featured, competitor.Name)
		}
		if col.Caption != wantCaption {
			t.Errorf("%s home caption = %q, want %q", competitor.Name, col.Caption, wantCaption)
		}
		if yesCount >= compTotal {
			t.Errorf("%s home yes count = %d, want strictly less than %d", competitor.Name, yesCount, compTotal)
		}
		if (competitor.Slug == "kamal" || competitor.Slug == "dokku") && compTotal >= total {
			t.Errorf("%s home total = %d, want strictly less than %d so unknowns are skipped", competitor.Name, compTotal, total)
		}
	}

	var buf bytes.Buffer
	if err := HomeCompare().Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	if !strings.Contains(html, wantOurs) {
		t.Errorf("HomeCompare() missing %q", wantOurs)
	}
	if strings.ContainsRune(html, '\u2014') {
		t.Errorf("HomeCompare() rendered forbidden em-dash")
	}
}

func countHomeScore(rows []int, competitor model.Competitor) (yesCount, total int) {
	for _, row := range rows {
		if !model.CompareRows[row].Ours.Mark.Counted() || !competitor.Cells[row].Mark.Counted() {
			continue
		}
		total++
		if competitor.Cells[row].Mark == model.MarkYes {
			yesCount++
		}
	}
	return yesCount, total
}

func TestCompareTableScorecards(t *testing.T) {
	for _, competitor := range model.Competitors {
		if len(competitor.Cells) != len(model.CompareRows) {
			t.Fatalf("%s has %d cells, want %d", competitor.Name, len(competitor.Cells), len(model.CompareRows))
		}
		score := competitor.Score()
		if score.Facts == 0 {
			t.Fatalf("%s score.Facts = 0", competitor.Name)
		}
		if score.Ours != score.Facts {
			t.Errorf("%s score.Ours = %d, want %d", competitor.Name, score.Ours, score.Facts)
		}
		if score.Ours <= score.Theirs || score.Wins == 0 {
			t.Errorf("%s score = %+v, want %s to strictly beat %s", competitor.Name, score, build.Name, competitor.Name)
		}

		props := compareTable(competitor)
		if len(props.Columns) != 2 {
			t.Fatalf("%s len(Columns) = %d, want 2", competitor.Name, len(props.Columns))
		}

		ours, theirs := props.Columns[0], props.Columns[1]
		wantOurs := fmt.Sprintf("%d / %d", score.Ours, score.Facts)
		wantTheirs := fmt.Sprintf("%d / %d", score.Theirs, score.Facts)
		wantBadge := competitor.ScoreLine()

		if ours.Name != build.Name || !ours.Featured {
			t.Errorf("%s ours column = %q featured=%v", competitor.Name, ours.Name, ours.Featured)
		}
		if ours.Caption != wantOurs {
			t.Errorf("%s ours caption = %q, want %q", competitor.Name, ours.Caption, wantOurs)
		}
		if ours.Badge != wantBadge {
			t.Errorf("%s ours badge = %q, want %q", competitor.Name, ours.Badge, wantBadge)
		}
		if theirs.Name != competitor.Name || theirs.Featured {
			t.Errorf("%s theirs column = %q featured=%v", competitor.Name, theirs.Name, theirs.Featured)
		}
		if theirs.Caption != wantTheirs {
			t.Errorf("%s theirs caption = %q, want %q", competitor.Name, theirs.Caption, wantTheirs)
		}
		if theirs.Badge != "" {
			t.Errorf("%s theirs badge = %q, want empty", competitor.Name, theirs.Badge)
		}

		var buf bytes.Buffer
		if err := Compare(competitor).Render(context.Background(), &buf); err != nil {
			t.Fatal(err)
		}
		html := buf.String()
		for _, want := range []string{wantOurs, wantTheirs, wantBadge} {
			if !strings.Contains(html, want) {
				t.Errorf("Compare(%s) missing %q", competitor.Slug, want)
			}
		}
		if strings.ContainsRune(html, '\u2014') {
			t.Errorf("Compare(%s) rendered forbidden em-dash", competitor.Slug)
		}
	}
}

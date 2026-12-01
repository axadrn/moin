package pages

import (
	"slices"
	"testing"

	"github.com/axadrn/moin/cloud/internal/compare"
)

// TestHomeCompareLabelsExist fails when a fact the home page shows is no
// longer a row of the comparison, for example after a rename.
func TestHomeCompareLabelsExist(t *testing.T) {
	for _, label := range homeCompareLabels {
		if !slices.ContainsFunc(compare.Rows, func(row compare.Row) bool { return row.Label == label }) {
			t.Errorf("the home page shows %q, which is not a row of compare.Rows", label)
		}
	}
	if got := len(homeCompareRows()); got != len(homeCompareLabels) {
		t.Errorf("homeCompareRows found %d rows, want %d", got, len(homeCompareLabels))
	}
}

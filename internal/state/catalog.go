package state

import (
	"cmp"
	"slices"
	"strings"

	"github.com/axadrn/moin/catalog"
)

func (e CatalogEntry) Label() string { return cmp.Or(e.Title, e.Name) }

func GroupCatalog(entries []CatalogEntry) []catalog.Group[CatalogEntry] {
	sorted := slices.Clone(entries)
	slices.SortFunc(sorted, func(a, b CatalogEntry) int {
		return strings.Compare(strings.ToLower(a.Label()), strings.ToLower(b.Label()))
	})
	return catalog.GroupByCategory(sorted, func(e CatalogEntry) string { return e.Category })
}

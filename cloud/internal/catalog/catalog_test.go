package catalog

import (
	"testing"

	catalogfiles "github.com/axadrn/moin/catalog"
)

func TestCatalogLoads(t *testing.T) {
	entries, err := Load(catalogfiles.Files)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("no apps")
	}
}

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/catalog"
	"github.com/axadrn/moin/internal/state"
)

func TestCatalogEveryAppHasAKnownCategory(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"catalog", "--json"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	var entries []state.CatalogEntry
	if err := json.Unmarshal(out.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("the catalog is empty")
	}
	for _, entry := range entries {
		if !slices.Contains(catalog.Categories, entry.Category) {
			t.Errorf("%s has category %q, want one of %v", entry.Name, entry.Category, catalog.Categories)
		}
	}
	shown := 0
	for _, group := range state.GroupCatalog(entries) {
		shown += len(group.Apps)
	}
	if shown != len(entries) {
		t.Errorf("the groups show %d of %d apps", shown, len(entries))
	}
}

func TestCatalogTableShowsCategory(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"catalog"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"CATEGORY", "Analytics", "init --catalog <name>"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("moin catalog misses %q:\n%s", want, out.String())
		}
	}
}

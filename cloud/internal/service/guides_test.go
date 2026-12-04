package service

import (
	"testing"
	"testing/fstest"
)

func TestGuidesNewestFirst(t *testing.T) {
	files := fstest.MapFS{
		"guides/old.md": {Data: []byte("---\ntitle: \"Old\"\ndescription: \"An old guide.\"\ndate: \"2026-01-02\"\n---\n\nText.\n")},
		"guides/new.md": {Data: []byte("---\ntitle: \"New\"\ndescription: \"A new guide.\"\ndate: \"2026-03-04\"\n---\n\n**Bold**\n")},
	}
	guides, err := Guides(files)
	if err != nil {
		t.Fatal(err)
	}
	if len(guides) != 2 || guides[0].Slug != "new" || guides[1].Slug != "old" {
		t.Fatalf("guides = %+v, want new then old", guides)
	}
	if guides[0].HTML != "<p><strong>Bold</strong></p>\n" {
		t.Errorf("html = %q", guides[0].HTML)
	}
	if _, ok := GuideBySlug(guides, "old"); !ok {
		t.Error("old not found")
	}
}

func TestGuideNeedsADate(t *testing.T) {
	files := fstest.MapFS{"guides/x.md": {Data: []byte("---\ntitle: \"X\"\ndescription: \"No date.\"\n---\n\nText.\n")}}
	if _, err := Guides(files); err == nil {
		t.Fatal("a guide without a date was taken")
	}
}

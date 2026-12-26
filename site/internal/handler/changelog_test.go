package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestChangelogFeedMarksGUIDNotPermaLink(t *testing.T) {
	files := fstest.MapFS{
		"changelog.md": &fstest.MapFile{
			Data: []byte("# Changelog\n\n## v1.0.0\n\nApril 1, 2026\n\n**In short:** First release.\n"),
		},
	}
	rec := httptest.NewRecorder()
	ChangelogFeed(files, "https://moin.run/", "moin")(rec, httptest.NewRequest(http.MethodGet, "/changelog.xml", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /changelog.xml = %d, want 200", rec.Code)
	}
	want := `<guid isPermaLink="false">https://moin.run/changelog#v1.0.0</guid>`
	if !strings.Contains(rec.Body.String(), want) {
		t.Errorf("feed body missing %q:\n%s", want, rec.Body.String())
	}
}

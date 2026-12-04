package handler

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/axadrn/moin/cloud/internal/ui/pages"
)

// TestHomeGuides shows the three newest guides, newest first, and a link
// to all of them.
func TestHomeGuides(t *testing.T) {
	guide := func(title, date string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte("---\ntitle: " + title + "\ndescription: About " + title + ".\ndate: \"" + date + "\"\n---\n\nText.\n")}
	}
	files := fstest.MapFS{
		"guides/first.md":  guide("First", "2026-11-01"),
		"guides/fourth.md": guide("Fourth", "2026-11-04"),
		"guides/second.md": guide("Second", "2026-11-02"),
		"guides/third.md":  guide("Third", "2026-11-03"),
	}
	w := httptest.NewRecorder()
	knocks := func() *pages.HomeKnocks { return nil }
	numbers := func() *pages.HomeNumbers { return nil }
	Home(files, knocks, numbers)(w, httptest.NewRequest("GET", "/", nil))
	data, _ := io.ReadAll(w.Result().Body)
	body := string(data)

	if strings.Contains(body, `href="/guides/first"`) {
		t.Error("the oldest of four guides shows on the home page")
	}
	last := -1
	for _, slug := range []string{"fourth", "third", "second"} {
		at := strings.Index(body, `href="/guides/`+slug+`"`)
		if at < 0 {
			t.Fatalf("no link to /guides/%s", slug)
		}
		if at < last {
			t.Errorf("/guides/%s is out of order", slug)
		}
		last = at
	}
	if !strings.Contains(body, `<a href="/guides" class="moin-link moin-foreground">All guides</a>`) {
		t.Error("no link to /guides")
	}
}

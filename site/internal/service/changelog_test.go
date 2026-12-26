package service

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/axadrn/moin/site/content"
)

func TestChangelogFormat(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "..", "content", "changelog.md"))
	if err != nil {
		t.Fatal(err)
	}
	order := []string{"Why", "New", "Changed", "Fixed", "Removed", "Upgrade"}
	note := regexp.MustCompile(`^- \*\*.+?\*\*: \S`)
	releases := strings.Split(string(source), "\n## ")[1:]
	if len(releases) == 0 {
		t.Fatal("no releases")
	}
	for _, release := range releases {
		lines := strings.Split(strings.TrimSpace(release), "\n")
		version := lines[0]
		if !strings.HasPrefix(version, "v") || len(lines) < 5 {
			t.Errorf("%q: not a version with notes", version)
			continue
		}
		if _, err := time.Parse("January 2, 2006", lines[2]); err != nil {
			t.Errorf("%s: the line under the version is no date like November 3, 2026: %q", version, lines[2])
		}
		if !strings.HasPrefix(lines[4], "**In short:** ") {
			t.Errorf("%s: does not start with **In short:**", version)
		}
		last := -1
		var sections []string
		for _, line := range lines {
			if strings.HasPrefix(line, "- ") && !note.MatchString(line) {
				t.Errorf("%s: a note is not `- **Name**: sentence`: %q", version, line)
			}
			heading, ok := strings.CutPrefix(line, "### ")
			if !ok {
				continue
			}
			index := slices.Index(order, heading)
			if index <= last {
				t.Errorf("%s: section %q is unknown or out of order", version, heading)
			}
			last = max(last, index)
			sections = append(sections, heading)
		}
		if !slices.Contains(sections, "Upgrade") {
			t.Errorf("%s: no Upgrade section", version)
		}
	}
}

func TestChangelogReleasesCaching(t *testing.T) {
	embedded := content.FS(false)
	first, err := ChangelogReleases(embedded)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) == 0 {
		t.Fatal("expected at least one release")
	}
	second, err := ChangelogReleases(embedded)
	if err != nil {
		t.Fatal(err)
	}
	if &first[0] != &second[0] {
		t.Errorf("expected embedded changelog releases to reuse cached slice")
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := ChangelogReleases(embedded)
			if err != nil {
				t.Errorf("concurrent ChangelogReleases error: %v", err)
				return
			}
			if len(got) != len(first) || &got[0] != &first[0] {
				t.Errorf("concurrent ChangelogReleases did not return cached slice")
			}
		}()
	}
	wg.Wait()

	dir := t.TempDir()
	path := filepath.Join(dir, "changelog.md")
	v1 := "# Changelog\n\n## v1.0.0\n\nApril 1, 2026\n\n**In short:** First.\n"
	if err := os.WriteFile(path, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	live := os.DirFS(dir)
	got1, err := ChangelogReleases(live)
	if err != nil {
		t.Fatal(err)
	}
	if len(got1) != 1 || got1[0].Version != "v1.0.0" {
		t.Fatalf("live read 1 = %+v, want v1.0.0", got1)
	}
	v2 := "# Changelog\n\n## v2.0.0\n\nApril 2, 2026\n\n**In short:** Second.\n"
	if err := os.WriteFile(path, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	got2, err := ChangelogReleases(live)
	if err != nil {
		t.Fatal(err)
	}
	if len(got2) != 1 || got2[0].Version != "v2.0.0" {
		t.Fatalf("live read 2 = %+v, want v2.0.0", got2)
	}
}

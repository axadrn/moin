package service

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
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

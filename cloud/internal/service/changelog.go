package service

import (
	"bufio"
	"bytes"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"time"

	"github.com/axadrn/moin/cloud/internal/githubrepo"
	"github.com/axadrn/moin/cloud/internal/markdown"
)

var issueAtEnd = regexp.MustCompile(`(?m)^(- .*) \(#(\d+)\)$`)

type Release struct {
	Version     string
	Date        time.Time
	InShort     string
	InShortHTML string
	Notes       string
}

func (r Release) Anchor() string {
	return strings.ReplaceAll(r.Version, ".", "")
}

func ChangelogReleases(files fs.FS) ([]Release, error) {
	source, err := fs.ReadFile(files, "changelog.md")
	if err != nil {
		return nil, fmt.Errorf("read changelog: %w", err)
	}
	var releases []Release
	var notes [][]byte
	scanner := bufio.NewScanner(bytes.NewReader(source))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "## v"):
			releases = append(releases, Release{Version: strings.TrimPrefix(line, "## ")})
			notes = append(notes, nil)
		case len(releases) == 0:
		case releases[len(releases)-1].Date.IsZero():
			if date, err := time.Parse("January 2, 2006", line); err == nil {
				releases[len(releases)-1].Date = date
			}
		case strings.HasPrefix(line, "**In short:**") && releases[len(releases)-1].InShort == "":
			releases[len(releases)-1].InShort = strings.TrimSpace(strings.TrimPrefix(line, "**In short:**"))
			releases[len(releases)-1].InShortHTML = markdown.Inline(releases[len(releases)-1].InShort)
		case releases[len(releases)-1].InShort != "":
			notes[len(notes)-1] = append(append(notes[len(notes)-1], scanner.Bytes()...), '\n')
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read changelog: %w", err)
	}
	for i := range notes {
		notes[i] = issueAtEnd.ReplaceAll(notes[i], []byte("$1 ([#$2](https://github.com/"+githubrepo.Repo+"/issues/$2))"))
	}
	html, err := markdown.NewParser().ParseParts(notes)
	if err != nil {
		return nil, fmt.Errorf("render changelog: %w", err)
	}
	for i := range releases {
		releases[i].Notes = string(html[i])
	}
	return releases, nil
}

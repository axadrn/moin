package service

import (
	"bufio"
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/axadrn/moin/site/internal/model"
)

var issueAtEnd = regexp.MustCompile(`(?m)^(- .*) \(#(\d+)\)$`)

type changelogCache struct {
	mu       sync.RWMutex
	files    embed.FS
	releases []model.Release
	loaded   bool
}

var cachedChangelog changelogCache

func (c *changelogCache) get(files embed.FS) ([]model.Release, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.loaded && c.files == files {
		return c.releases, true
	}
	return nil, false
}

func (c *changelogCache) set(files embed.FS, releases []model.Release) []model.Release {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loaded && c.files == files {
		return c.releases
	}
	c.files = files
	c.releases = releases
	c.loaded = true
	return releases
}

func ChangelogReleases(files fs.FS) ([]model.Release, error) {
	embedded, immutable := files.(embed.FS)
	if immutable {
		if cached, ok := cachedChangelog.get(embedded); ok {
			return cached, nil
		}
	}
	releases, err := parseChangelogReleases(files)
	if err != nil {
		return nil, err
	}
	if !immutable {
		return releases, nil
	}
	return cachedChangelog.set(embedded, releases), nil
}

func parseChangelogReleases(files fs.FS) ([]model.Release, error) {
	source, err := fs.ReadFile(files, "changelog.md")
	if err != nil {
		return nil, fmt.Errorf("read changelog: %w", err)
	}
	var releases []model.Release
	var notes [][]byte
	scanner := bufio.NewScanner(bytes.NewReader(source))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "## v") {
			releases = append(releases, model.Release{Version: strings.TrimPrefix(line, "## ")})
			notes = append(notes, nil)
			continue
		}
		if len(releases) == 0 {
			continue
		}
		last := len(releases) - 1
		current := &releases[last]
		if current.Date.IsZero() {
			current.Date, _ = time.Parse("January 2, 2006", line)
			continue
		}
		if strings.HasPrefix(line, "**In short:**") && current.InShort == "" {
			current.InShort = strings.TrimSpace(strings.TrimPrefix(line, "**In short:**"))
			current.InShortHTML = InlineMarkdown(current.InShort)
			continue
		}
		if current.InShort != "" {
			notes[last] = append(append(notes[last], scanner.Bytes()...), '\n')
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read changelog: %w", err)
	}
	for i := range notes {
		notes[i] = issueAtEnd.ReplaceAll(notes[i], []byte("$1 ([#$2](https://github.com/"+model.Repo+"/issues/$2))"))
	}
	html, err := NewParser().ParseParts(notes)
	if err != nil {
		return nil, fmt.Errorf("render changelog: %w", err)
	}
	for i := range releases {
		releases[i].Notes = string(html[i])
	}
	return releases, nil
}

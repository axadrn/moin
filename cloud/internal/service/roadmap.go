package service

import (
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/axadrn/moin/cloud/internal/markdown"
)

var roadmapEntry = regexp.MustCompile(`^- (?:\*\*(.+?)\*\*[\s:,]*)?(.*)$`)

var roadmapLink = regexp.MustCompile(`\s*\[[^\]]+\]\(([^)\s]+)\)$`)

type Roadmap struct {
	Title       string
	Description string
	Lead        string
	Sections    []RoadmapSection
}

type RoadmapSection struct {
	Title   string
	Entries []RoadmapEntry
}

type RoadmapEntry struct {
	Name string
	Text string
	Href string
}

func ReadRoadmap(files fs.FS) (Roadmap, error) {
	source, err := fs.ReadFile(files, "docs/roadmap.md")
	if err != nil {
		return Roadmap{}, fmt.Errorf("read roadmap: %w", err)
	}
	parser := markdown.NewParser()
	meta := parser.ExtractFrontmatter(source)
	title, _ := meta["title"].(string)
	description, _ := meta["description"].(string)
	roadmap := Roadmap{Title: title, Description: description}
	var lead []string
	_, body, _ := strings.Cut(strings.TrimPrefix(string(source), "---\n"), "\n---\n")
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "":
		case strings.HasPrefix(line, "## "):
			roadmap.Sections = append(roadmap.Sections, RoadmapSection{Title: strings.TrimPrefix(line, "## ")})
		case strings.HasPrefix(line, "- ") && len(roadmap.Sections) > 0:
			parts := roadmapEntry.FindStringSubmatch(line)
			entry := RoadmapEntry{Name: markdown.Inline(parts[1])}
			text := parts[2]
			if link := roadmapLink.FindStringSubmatch(text); link != nil && !strings.Contains(text[:len(text)-len(link[0])], "](") {
				entry.Href = link[1]
				text = text[:len(text)-len(link[0])]
			}
			if entry.Name != "" {
				text = capitalize(text)
			}
			entry.Text = markdown.Inline(text)
			section := &roadmap.Sections[len(roadmap.Sections)-1]
			section.Entries = append(section.Entries, entry)
		case len(roadmap.Sections) == 0:
			lead = append(lead, line)
		default:
			return Roadmap{}, fmt.Errorf("roadmap: under %q write a list item, not a paragraph: %q", roadmap.Sections[len(roadmap.Sections)-1].Title, line)
		}
	}
	roadmap.Lead = strings.Join(lead, " ")
	return roadmap, nil
}

func capitalize(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(first)) + text[size:]
}

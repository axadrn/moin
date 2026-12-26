package service

import (
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/axadrn/moin/site/internal/model"
)

var roadmapEntry = regexp.MustCompile(`^- (?:\*\*(.+?)\*\*[\s:,]*)?(.*)$`)

var roadmapLink = regexp.MustCompile(`\s*\[[^\]]+\]\(([^)\s]+)\)$`)

func ReadRoadmap(files fs.FS) (model.Roadmap, error) {
	source, err := fs.ReadFile(files, "roadmap.md")
	if err != nil {
		return model.Roadmap{}, fmt.Errorf("read roadmap: %w", err)
	}
	parser := NewParser()
	meta := parser.ExtractFrontmatter(source)
	title, _ := meta["title"].(string)
	description, _ := meta["description"].(string)
	roadmap := model.Roadmap{Title: title, Description: description}
	var lead []string
	_, body, _ := strings.Cut(strings.TrimPrefix(string(source), "---\n"), "\n---\n")
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "":
		case strings.HasPrefix(line, "## "):
			roadmap.Sections = append(roadmap.Sections, model.RoadmapSection{Title: strings.TrimPrefix(line, "## ")})
		case strings.HasPrefix(line, "- ") && len(roadmap.Sections) > 0:
			section := &roadmap.Sections[len(roadmap.Sections)-1]
			section.Entries = append(section.Entries, parseRoadmapEntry(line))
		case len(roadmap.Sections) == 0:
			lead = append(lead, line)
		default:
			return model.Roadmap{}, fmt.Errorf("roadmap: under %q write a list item, not a paragraph: %q", roadmap.Sections[len(roadmap.Sections)-1].Title, line)
		}
	}
	roadmap.Lead = strings.Join(lead, " ")
	return roadmap, nil
}

func parseRoadmapEntry(line string) model.RoadmapEntry {
	parts := roadmapEntry.FindStringSubmatch(line)
	entry := model.RoadmapEntry{Name: InlineMarkdown(parts[1])}
	text := parts[2]
	if link := roadmapLink.FindStringSubmatch(text); link != nil && !strings.Contains(text[:len(text)-len(link[0])], "](") {
		entry.Href = link[1]
		text = text[:len(text)-len(link[0])]
	}
	if entry.Name != "" {
		text = capitalize(text)
	}
	entry.Text = InlineMarkdown(text)
	return entry
}

func capitalize(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(first)) + text[size:]
}

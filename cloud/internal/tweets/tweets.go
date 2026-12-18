package tweets

import (
	"cmp"
	"encoding/json"
	"fmt"
	"html"
	"io/fs"
	"slices"
	"strings"
	"time"
)

type Tweet struct {
	ID       string    `json:"id"`
	URL      string    `json:"url"`
	Name     string    `json:"name"`
	Handle   string    `json:"handle"`
	Avatar   string    `json:"avatar"`
	Verified bool      `json:"verified"`
	Date     time.Time `json:"date"`
	Likes    int       `json:"likes"`
	Replies  int       `json:"replies"`
	Text     string    `json:"text"`
	Range    [2]int    `json:"range"`
	Links    []Link    `json:"links"`
	Mentions []Mention `json:"mentions"`
	Media    []Media   `json:"media"`
}

type Link struct {
	URL   string `json:"url"`
	Href  string `json:"href"`
	Shown string `json:"shown"`
	At    [2]int `json:"at"`
}

type Mention struct {
	Handle string `json:"handle"`
	At     [2]int `json:"at"`
}

type Media struct {
	URL string `json:"url"`
	At  [2]int `json:"at"`
}

type Part struct {
	Text string
	Href string
}

func Load(files fs.FS) ([]Tweet, error) {
	data, err := fs.ReadFile(files, "tweets.json")
	if err != nil {
		return nil, err
	}
	var all []Tweet
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, fmt.Errorf("tweets.json: %w", err)
	}
	return all, nil
}

func (t Tweet) Parts() []Part {
	text := []rune(t.Text)
	end := min(t.Range[1], len(text))

	type mark struct {
		at   [2]int
		part Part
	}
	var marks []mark
	for _, link := range t.Links {
		marks = append(marks, mark{link.At, Part{Text: link.Shown, Href: link.Href}})
	}
	for _, mention := range t.Mentions {
		marks = append(marks, mark{mention.At, Part{Href: "https://x.com/" + mention.Handle}})
	}
	for _, media := range t.Media {
		marks = append(marks, mark{media.At, Part{}})
	}
	slices.SortFunc(marks, func(a, b mark) int { return cmp.Compare(a.at[0], b.at[0]) })

	var parts []Part
	from := t.Range[0]
	for _, m := range marks {
		if m.at[0] < from || m.at[0] >= end {
			continue
		}
		parts = addWords(parts, text[from:m.at[0]])
		if m.part.Href != "" {
			if m.part.Text == "" {
				m.part.Text = string(text[m.at[0]:min(m.at[1], end)])
			}
			parts = append(parts, m.part)
		}
		from = m.at[1]
	}
	if from < end {
		parts = addWords(parts, text[from:end])
	}

	if last := len(parts) - 1; last >= 0 && parts[last].Href == "" {
		parts[last].Text = strings.TrimRight(parts[last].Text, " \n")
		if parts[last].Text == "" {
			parts = parts[:last]
		}
	}
	return parts
}

func addWords(parts []Part, raw []rune) []Part {
	if len(raw) == 0 {
		return parts
	}
	return append(parts, Part{Text: html.UnescapeString(string(raw))})
}

func (t Tweet) Day() string {
	return t.Date.Format("Jan 2, 2006")
}

func Count(n int) string {
	switch {
	case n < 1000:
		return fmt.Sprint(n)
	case n < 10_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1000), ".0") + "K"
	case n < 1_000_000:
		return fmt.Sprint(n/1000) + "K"
	default:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1_000_000), ".0") + "M"
	}
}

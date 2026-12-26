package model

import (
	"cmp"
	"html"
	"slices"
	"strings"
	"time"
)

type Tweet struct {
	ID       string         `json:"id"`
	URL      string         `json:"url"`
	Name     string         `json:"name"`
	Handle   string         `json:"handle"`
	Avatar   string         `json:"avatar"`
	Verified bool           `json:"verified"`
	Date     time.Time      `json:"date"`
	Likes    int            `json:"likes"`
	Replies  int            `json:"replies"`
	Text     string         `json:"text"`
	Range    [2]int         `json:"range"`
	Links    []TweetLink    `json:"links"`
	Mentions []TweetMention `json:"mentions"`
	Media    []TweetMedia   `json:"media"`
}

type TweetLink struct {
	URL   string `json:"url"`
	Href  string `json:"href"`
	Shown string `json:"shown"`
	At    [2]int `json:"at"`
}

type TweetMention struct {
	Handle string `json:"handle"`
	At     [2]int `json:"at"`
}

type TweetMedia struct {
	URL string `json:"url"`
	At  [2]int `json:"at"`
}

type TweetPart struct {
	Text string
	Href string
}

type tweetMark struct {
	at   [2]int
	part TweetPart
}

func (t Tweet) Parts() []TweetPart {
	text := []rune(t.Text)
	end := min(t.Range[1], len(text))

	var parts []TweetPart
	from := t.Range[0]
	for _, m := range t.marks() {
		if m.at[0] < from || m.at[0] >= end {
			continue
		}
		parts = addWords(parts, text[from:m.at[0]])
		from = m.at[1]
		if m.part.Href == "" {
			continue
		}
		if m.part.Text == "" {
			m.part.Text = string(text[m.at[0]:min(m.at[1], end)])
		}
		parts = append(parts, m.part)
	}
	if from < end {
		parts = addWords(parts, text[from:end])
	}
	return trimTrailingText(parts)
}

func (t Tweet) marks() []tweetMark {
	marks := make([]tweetMark, 0, len(t.Links)+len(t.Mentions)+len(t.Media))
	for _, link := range t.Links {
		marks = append(marks, tweetMark{link.At, TweetPart{Text: link.Shown, Href: link.Href}})
	}
	for _, mention := range t.Mentions {
		marks = append(marks, tweetMark{mention.At, TweetPart{Href: "https://x.com/" + mention.Handle}})
	}
	for _, media := range t.Media {
		marks = append(marks, tweetMark{media.At, TweetPart{}})
	}
	slices.SortFunc(marks, func(a, b tweetMark) int { return cmp.Compare(a.at[0], b.at[0]) })
	return marks
}

func trimTrailingText(parts []TweetPart) []TweetPart {
	last := len(parts) - 1
	if last < 0 || parts[last].Href != "" {
		return parts
	}
	parts[last].Text = strings.TrimRight(parts[last].Text, " \n")
	if parts[last].Text == "" {
		return parts[:last]
	}
	return parts
}

func addWords(parts []TweetPart, raw []rune) []TweetPart {
	if len(raw) == 0 {
		return parts
	}
	return append(parts, TweetPart{Text: html.UnescapeString(string(raw))})
}

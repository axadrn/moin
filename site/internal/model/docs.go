package model

type DocPage struct {
	Title       string
	Nav         string
	Slug        string
	Group       string
	Order       int
	Hidden      bool
	Description string
	Content     string
	HTMLContent string
	Headings    []DocHeading
}

func (p *DocPage) NavLabel() string {
	if p.Nav != "" {
		return p.Nav
	}
	return p.Title
}

func (p *DocPage) URL() string {
	if p == nil {
		return "/docs"
	}
	switch p.Slug {
	case "", "introduction":
		return "/docs"
	case "basics/introduction":
		return "/docs/basics"
	case "guides/introduction":
		return "/docs/guides"
	default:
		return "/docs/" + p.Slug
	}
}

func (p *DocPage) MarkdownURL() string {
	if p == nil || p.Slug == "" {
		return "/docs.md"
	}
	return "/docs/" + p.Slug + ".md"
}

type DocHeading struct {
	ID    string
	Text  string
	Level int
}

type DocGroup struct {
	Title string
	Pages []*DocPage
}

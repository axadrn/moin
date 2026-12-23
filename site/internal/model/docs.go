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

type DocHeading struct {
	ID    string
	Text  string
	Level int
}

type DocGroup struct {
	Title string
	Pages []*DocPage
}

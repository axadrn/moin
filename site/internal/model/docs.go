package model

type DocPage struct {
	Title       string
	Slug        string
	Group       string
	Order       int
	Description string
	Content     string
	HTMLContent string
	Headings    []DocHeading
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

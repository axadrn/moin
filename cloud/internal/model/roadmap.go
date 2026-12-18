package model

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

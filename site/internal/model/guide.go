package model

import "time"

type Guide struct {
	Slug        string
	Title       string
	Description string
	Group       string
	Date        time.Time
	HTML        string
}

type GuideGroup struct {
	Title  string
	Guides []Guide
}

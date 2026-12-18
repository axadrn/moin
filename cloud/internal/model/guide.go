package model

import "time"

type Guide struct {
	Slug        string
	Title       string
	Description string
	Date        time.Time
	HTML        string
}

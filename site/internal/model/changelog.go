package model

import (
	"strings"
	"time"
)

type Release struct {
	Version     string
	Date        time.Time
	InShort     string
	InShortHTML string
	Notes       string
}

func (r Release) Anchor() string {
	return strings.ReplaceAll(r.Version, ".", "")
}

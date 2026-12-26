package model

import (
	"math"
	"time"
)

type Price struct {
	Tool    string  `json:"tool"`
	Plan    string  `json:"plan"`
	USD     float64 `json:"usd"`
	PerSeat bool    `json:"perSeat"`
	Source  string  `json:"source"`
	Checked string  `json:"checked"`
	App     string  `json:"app"`
	Command string  `json:"command,omitempty"`
	What    string  `json:"what"`
	Ticked  bool    `json:"ticked"`
}

func (p Price) Cents() int64 { return int64(math.Round(p.USD * 100)) }

func (p Price) CheckedDay() (time.Time, error) { return time.Parse(time.DateOnly, p.Checked) }

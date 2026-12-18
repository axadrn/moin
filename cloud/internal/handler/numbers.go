package handler

import (
	"log/slog"
	"time"

	"github.com/axadrn/moin/cloud/internal/counts"
	"github.com/axadrn/moin/cloud/internal/githubrepo"
	"github.com/axadrn/moin/cloud/internal/ui/pages"
)

const sampleDownloads = 4212

var sampleTotals = counts.Totals{
	Deploys: counts.Period{Month: 412, Year: 3180, Total: 3180},
	Servers: 57,
	Apps:    143,
}

const numbersShowAt = 100

func (c *Cloud) SiteNumbers(development bool) func() *pages.HomeNumbers {
	return func() *pages.HomeNumbers {
		if development {
			return &pages.HomeNumbers{Stars: githubrepo.Stars(true), Downloads: sampleDownloads, Totals: sampleTotals, Sample: true}
		}
		downloads := githubrepo.Now().Downloads
		if downloads < numbersShowAt {
			return nil
		}
		totals, err := c.watchers.Counts().Totals(time.Now())
		if err != nil {
			slog.Warn("home: counts", "error", err)
			totals = counts.Totals{}
		}
		return &pages.HomeNumbers{Stars: githubrepo.Stars(false), Downloads: downloads, Totals: totals}
	}
}

package handler

import (
	"log/slog"
	"time"

	"github.com/axadrn/moin/cloud/internal/counts"
	"github.com/axadrn/moin/cloud/internal/githubrepo"
	"github.com/axadrn/moin/cloud/internal/ui/pages"
	"github.com/axadrn/moin/internal/report"
)

var sampleKnocks = report.Knocks{
	Today: 1843,
	Year:  212_904,
	Total: 389_117,
	TodayByName: map[string]int64{
		"ssh": 1120, "other": 211, "postgres": 142, "redis": 97, "docker": 71,
		"rdp": 61, "mysql": 52, "telnet": 48, "http-alt": 41,
	},
}

func (c *Cloud) SiteKnocks(workspaceID, server string, development bool) func() *pages.HomeKnocks {
	return func() *pages.HomeKnocks {
		if knocks := c.knocksOf(workspaceID, server); knocks != nil {
			return &pages.HomeKnocks{Knocks: *knocks}
		}
		if development {
			return &pages.HomeKnocks{Knocks: sampleKnocks, Sample: true}
		}
		return nil
	}
}

func (c *Cloud) knocksOf(workspaceID, server string) *report.Knocks {
	if workspaceID == "" {
		return nil
	}
	view, err := c.watchers.View(workspaceID)
	if err != nil {
		slog.Warn("home: knocks", "error", err)
		return nil
	}
	for _, s := range view.Servers {
		if s.Name == server && s.Problem == nil && s.Knocks != nil && s.Knocks.Today > 0 {
			return s.Knocks
		}
	}
	return nil
}

const sampleDownloads = 4212

var sampleTotals = counts.Totals{
	Deploys: counts.Period{Month: 412, Year: 3180, Total: 3180},
	Knocks:  counts.Period{Month: 1_204_311, Year: 9_877_120, Total: 9_877_120},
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

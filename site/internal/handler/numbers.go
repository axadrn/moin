package handler

import (
	"github.com/axadrn/moin/site/internal/model"
	"github.com/axadrn/moin/site/internal/service"
	"github.com/axadrn/moin/site/internal/ui/pages"
)

const sampleDownloads = 4212

var sampleTotals = model.Totals{
	Deploys: model.Period{Month: 412, Total: 3180},
	Servers: 57,
	Apps:    143,
}

const numbersShowAt = 100

func SiteNumbers(development bool) func() *pages.HomeNumbers {
	return func() *pages.HomeNumbers {
		if development {
			return &pages.HomeNumbers{Stars: service.Stars(true), Downloads: sampleDownloads, Totals: sampleTotals, Sample: true}
		}
		downloads := service.Repo().Downloads
		if downloads < numbersShowAt {
			return nil
		}
		return &pages.HomeNumbers{Stars: service.Stars(false), Downloads: downloads}
	}
}

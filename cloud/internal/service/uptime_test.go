package service

import (
	"net/http"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/report"
)

func TestComputeUptime(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	t.Run("no outages is 100%", func(t *testing.T) {
		got := computeUptime(nil, "prod", "app.example.com", now)
		if got.H24 != 100 || got.D7 != 100 || got.D30 != 100 || got.D90 != 100 {
			t.Errorf("uptime = %+v, want all 100", got)
		}
	})

	t.Run("overlapping server and domain outages merge without double counting", func(t *testing.T) {
		outages := []outage{
			{Server: "prod", App: "shop", Domain: "shop.example.com", Started: now.Add(-6 * time.Hour), Ended: now.Add(-4 * time.Hour)},
			{Server: "prod", Started: now.Add(-5 * time.Hour), Ended: now.Add(-3 * time.Hour)},
			{Server: "prod", App: "blog", Domain: "blog.example.com", Started: now.Add(-12 * time.Hour), Ended: now},
		}
		got := computeUptime(outages, "prod", "shop.example.com", now)
		if got.H24 != 87.5 {
			t.Errorf("H24 = %v, want 87.5 (3h merged down in 24h)", got.H24)
		}
		if got.D7 != 98.21 {
			t.Errorf("D7 = %v, want 98.21", got.D7)
		}
	})

	t.Run("open outage counts until now", func(t *testing.T) {
		outages := []outage{
			{Server: "prod", App: "shop", Domain: "shop.example.com", Started: now.Add(-12 * time.Hour)},
		}
		got := computeUptime(outages, "prod", "shop.example.com", now)
		if got.H24 != 50 {
			t.Errorf("H24 = %v, want 50", got.H24)
		}
	})

	t.Run("outage straddling window boundary is clipped", func(t *testing.T) {
		outages := []outage{
			{Server: "prod", App: "shop", Domain: "shop.example.com", Started: now.Add(-30 * time.Hour), Ended: now.Add(-18 * time.Hour)},
		}
		got := computeUptime(outages, "prod", "shop.example.com", now)
		if got.H24 != 75 {
			t.Errorf("H24 = %v, want 75 (6h inside 24h window)", got.H24)
		}
	})

	t.Run("tiny outage never rounds up to 100", func(t *testing.T) {
		outages := []outage{
			{Server: "prod", App: "shop", Domain: "shop.example.com", Started: now.Add(-2 * time.Minute), Ended: now.Add(-1 * time.Minute)},
		}
		got := computeUptime(outages, "prod", "shop.example.com", now)
		if got.D90 != 99.99 {
			t.Errorf("D90 = %v, want 99.99", got.D90)
		}
	})

	t.Run("outage older than 90 days ignored", func(t *testing.T) {
		outages := []outage{
			{Server: "prod", App: "shop", Domain: "shop.example.com", Started: now.Add(-100 * 24 * time.Hour), Ended: now.Add(-95 * 24 * time.Hour)},
		}
		got := computeUptime(outages, "prod", "shop.example.com", now)
		if got.H24 != 100 || got.D7 != 100 || got.D30 != 100 || got.D90 != 100 {
			t.Errorf("uptime = %+v, want all 100", got)
		}
	})
}

func TestOutageRetentionAndViewSlice(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	w, err := newAt([]string{"prod"}, nil, testDB(t), "w1", now)
	if err != nil {
		t.Fatal(err)
	}
	w.state.receive("prod", testReport(report.App{Name: "shop", Deploy: 1, Running: true, Domains: []string{"shop.example.com"}}), now)
	w.state.Domains["shop.example.com"].visited("", "", http.StatusOK, now)

	w.state.addOutage(outage{
		Server: "prod", App: "shop", Domain: "shop.example.com",
		Started: now.Add(-95 * 24 * time.Hour), Ended: now.Add(-94 * 24 * time.Hour),
	}, now)
	for i := range 150 {
		at := now.Add(-time.Duration(150-i) * time.Hour)
		w.state.addOutage(outage{
			Server: "prod", App: "shop", Domain: "shop.example.com",
			Started: at, Ended: at.Add(time.Minute),
		}, now)
	}
	if len(w.state.Outages) != 150 {
		t.Fatalf("retained outages = %d, want 150 (old >90d pruned, recent 150 kept)", len(w.state.Outages))
	}
	view := w.view(now)
	if len(view.Outages) != kept {
		t.Errorf("view.Outages = %d, want %d", len(view.Outages), kept)
	}
	dom := view.Servers[0].Apps[0].Domains[0]
	if dom.Uptime == nil || dom.Uptime.H24 >= 100 || dom.Uptime.D7 >= 100 {
		t.Errorf("domain.Uptime = %+v, want < 100", dom.Uptime)
	}
}

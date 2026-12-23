package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/state"
	"github.com/axadrn/moin/protocol"
	"github.com/charmbracelet/x/ansi"
)

func testModel() *model {
	tunnelOn := true
	now := time.Now().Add(-2 * time.Hour)
	m := newModel(context.Background(), CLI{
		Servers:     []string{"prod-01"},
		Latest:      "v1.0.0-beta.51",
		Unreachable: func(err error) string { return err.Error() },
		Check:       func(protocol.DatabaseBackup, time.Time) string { return "Last check passed" },
	})
	m.servers[0] = server{
		name:     "prod-01",
		answered: true,
		status: daemon.Status{
			Name:      "prod-01",
			Version:   "v1.0.0-beta.51",
			Cloud:     true,
			PublicSSH: false,
			Tunnel:    &tunnelOn,
			Apps: []daemon.AppStatus{
				{Name: "umami", Deploy: 12, Running: true, Addresses: []string{"https://stats.example.com"}},
			},
		},
	}
	m.selected = appKey{server: "prod-01", app: "umami"}
	m.facts[m.selected] = &facts{
		loaded: true,
		asked:  time.Now(),
		backups: []protocol.DatabaseBackup{
			{
				Database: "postgres",
				Kind:     "postgres",
				Backups: []protocol.Backup{
					{ID: "20261223T120000Z", At: now, Size: 2048, Where: "bucket"},
				},
			},
		},
	}
	m.cloudLoaded = true
	m.cloud = state.CloudView{
		SignedIn: true,
		Mail:     "owner@example.com",
		Plan:     "Pro",
		Servers:  []state.CloudServerView{{Name: "prod-01", Cloud: true}},
	}
	return m
}

func TestUnifiedViewsAndFooter(t *testing.T) {
	sizes := []struct{ w, h int }{
		{120, 36},
		{80, 24},
	}
	for _, sz := range sizes {
		m := testModel()
		m.width, m.height = sz.w, sz.h

		appsText := ansi.Strip(m.View().Content)
		for _, want := range []string{"Apps", "Servers", "Backups", "Catalog", "Cloud", "1-5", "tabs", "move", "enter", "open", "commands", "help"} {
			if !strings.Contains(appsText, want) {
				t.Errorf("%dx%d Apps view missing %q", sz.w, sz.h, want)
			}
		}
		footerLines := universalFooter(sz.w)
		if len(footerLines) != 1 {
			t.Errorf("%dx%d footer wrapped to %d lines, want 1", sz.w, sz.h, len(footerLines))
		}

		m.tab = serversTab
		serversText := ansi.Strip(m.View().Content)
		for _, want := range []string{"Tailscale", "Tunnel", "Cloud", "on"} {
			if !strings.Contains(serversText, want) {
				t.Errorf("%dx%d Servers view missing %q", sz.w, sz.h, want)
			}
		}

		m.tab = backupsTab
		backupsText := ansi.Strip(m.View().Content)
		for _, want := range []string{"20261223T120000Z", "bucket"} {
			if !strings.Contains(backupsText, want) {
				t.Errorf("%dx%d Backups view missing %q", sz.w, sz.h, want)
			}
		}

		m.tab = cloudTab
		cloudText := ansi.Strip(m.View().Content)
		for _, want := range []string{"owner@example.com", "Pro", "prod-01"} {
			if !strings.Contains(cloudText, want) {
				t.Errorf("%dx%d Cloud view missing %q", sz.w, sz.h, want)
			}
		}
	}
}

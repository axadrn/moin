package handler

import (
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	catalogfiles "github.com/axadrn/moin/catalog"
	"github.com/axadrn/moin/site/content"
	"github.com/axadrn/moin/site/internal/model"
	"github.com/axadrn/moin/site/internal/service"
	"github.com/axadrn/moin/site/internal/ui/pages"
)

func TestKillSwapsUseCatalogApps(t *testing.T) {
	prices, err := service.Prices(content.FS(false))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := service.LoadCatalog(catalogfiles.Files)
	if err != nil {
		t.Fatal(err)
	}
	swaps := KillSwaps(prices, entries)
	if len(swaps) != len(prices) {
		t.Fatalf("KillSwaps returned %d swaps, want %d", len(swaps), len(prices))
	}
	for _, s := range swaps {
		if s.App == "" {
			t.Errorf("%s has no catalog app", s.Tool)
			continue
		}
		if want := "moin init --catalog " + s.App; s.Command != want {
			t.Errorf("%s command = %q, want %q", s.Tool, s.Command, want)
			continue
		}
		if s.Href != "/catalog/"+s.App {
			t.Errorf("%s href = %q, want %q", s.Tool, s.Href, "/catalog/"+s.App)
		}
	}
	if len(KillSwaps([]model.Price{{Tool: "Custom", Checked: "2026-11-28"}}, nil)) != 0 {
		t.Error("a price without a catalog app must not produce a swap")
	}
}

func TestKillSwapsGiveEveryAppItsOwnFolder(t *testing.T) {
	prices := []model.Price{{Tool: "Sentry", App: "glitchtip"}, {Tool: "Zapier", App: "n8n"}}
	for _, swap := range KillSwaps(prices, []model.CatalogEntry{{Slug: "glitchtip"}, {Slug: "n8n"}}) {
		if want := "moin init --catalog " + swap.App; swap.Command != want {
			t.Errorf("command = %q, want %q", swap.Command, want)
		}
	}
}

func TestKillPageRedesign(t *testing.T) {
	entries, err := service.LoadCatalog(catalogfiles.Files)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	Kill(content.FS(false), entries)(rec, httptest.NewRequest(http.MethodGet, "/kill-your-saas-subscriptions", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /kill-your-saas-subscriptions = %d, want 200", rec.Code)
	}
	body := rec.Body.String()

	sumIdx := strings.Index(body, `data-kill-sum`)
	billsIdx := strings.Index(body, `data-kill-bills`)
	if sumIdx < 0 || billsIdx < 0 || sumIdx > billsIdx {
		t.Errorf("expected data-kill-sum (%d) before data-kill-bills (%d)", sumIdx, billsIdx)
	}
	for _, want := range []string{
		`Kill your SaaS subscriptions.`,
		`You pay every month for tools you can run yourself. Tick your bills and copy the commands.`,
		`<p class="moin-receipt-total moin-digits"><span data-kill-year>$875.88</span> <small>a year. Gone.</small></p>`,
		`<span data-kill-total>$72.99</span> a month`,
		`<details class="moin-expand" data-quiet>`,
		`2 more bills`,
		`>$0<`,
		`from about $5 a month`,
		`Prices checked November 2026`,
		`Copy it. Run it. Move your data. Then cancel.`,
		`First time?`,
		`curl -fsSL https://moin.run/cli.sh | sh`,
		`moin server add root@&lt;ip&gt;`,
		`moin init --catalog glitchtip`,
		`Copy all commands`,
		`Get the commands`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("kill page missing %q", want)
		}
	}
	for _, unwanted := range []string{
		`Prices checked December 2026`,
		`Statuspage`,
		`Healthchecks.io`,
		`· Source`,
		`id="start"`,
		`See the swap`,
		`data-kill-count`,
		`10 bills.`,
		`moin" + " cloud`,
		`data-kill-connect`,
		`data-" + "cloud`,
	} {
		if strings.Contains(body, unwanted) {
			t.Errorf("kill page should not contain %q", unwanted)
		}
	}
	if strikes := strings.Count(body, `moin-tick-strike`); strikes != 5 {
		t.Errorf("moin-tick-strike count = %d, want 5 (price only)", strikes)
	}
}

func TestKillCopyAllJoinsTickedCommands(t *testing.T) {
	swaps := []pages.KillSwap{
		{
			Price:   model.Price{Tool: "Doppler", USD: 21, PerSeat: true, Checked: "2026-11-28", App: "infisical", Ticked: true},
			ID:      "doppler",
			Name:    "Infisical",
			Command: "moin init --catalog infisical",
		},
		{
			Price:   model.Price{Tool: "Ghost(Pro)", USD: 18, Checked: "2026-11-28", App: "ghost", Ticked: true},
			ID:      "ghostpro",
			Name:    "Ghost",
			Command: "moin init --catalog ghost",
		},
		{
			Price:   model.Price{Tool: "Placeholder", USD: 10, Checked: "2026-12-25", Ticked: true},
			ID:      "placeholder",
			Name:    "Placeholder",
			Command: `moin init --catalog <your-name>`,
		},
	}

	var buf strings.Builder
	if err := pages.Kill(swaps, 8).Render(t.Context(), &buf); err != nil {
		t.Fatal(err)
	}
	wantCopy := strings.Join([]string{
		"moin init --catalog infisical",
		"moin init --catalog ghost",
	}, " && \\\n")
	wantAttr := `data-copy="` + html.EscapeString(wantCopy) + `"`
	if !strings.Contains(buf.String(), wantAttr) {
		t.Errorf("Copy all did not join ticked commands and skip placeholders:\nwant attr: %s", wantAttr)
	}

	for i := range swaps {
		swaps[i].Ticked = false
	}
	buf.Reset()
	if err := pages.Kill(swaps, 8).Render(t.Context(), &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "Tick a bill to see its command.") {
		t.Errorf("expected empty-state message when 0 bills are ticked")
	}
}

func TestKillCopyAllSkipsPlaceholders(t *testing.T) {
	prices, err := service.Prices(content.FS(false))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := service.LoadCatalog(catalogfiles.Files)
	if err != nil {
		t.Fatal(err)
	}
	var buf strings.Builder
	if err := pages.Kill(KillSwaps(prices, entries), len(entries)).Render(t.Context(), &buf); err != nil {
		t.Fatal(err)
	}
	body := buf.String()
	_, afterEmpty, ok := strings.Cut(body, `data-kill-empty`)
	if !ok {
		t.Fatal("missing data-kill-empty")
	}
	_, afterCopy, ok := strings.Cut(afterEmpty, `data-copy="`)
	if !ok {
		t.Fatal("missing data-copy on Copy all button")
	}
	raw, _, ok := strings.Cut(afterCopy, `"`)
	if !ok {
		t.Fatal("unterminated data-copy attribute")
	}
	copyAll := html.UnescapeString(raw)
	if !strings.Contains(copyAll, "moin init --catalog glitchtip") {
		t.Errorf("Copy all missing catalog command: %q", copyAll)
	}
	for _, forbidden := range []string{"moin" + " cloud", "status add", "heartbeat", "<", ">"} {
		if strings.Contains(copyAll, forbidden) {
			t.Errorf("Copy all must not contain %q, got:\n%s", forbidden, copyAll)
		}
	}
}

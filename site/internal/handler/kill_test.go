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

func TestKillSwapsCloudCommands(t *testing.T) {
	prices, err := service.Prices(content.FS(false))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := service.LoadCatalog(catalogfiles.Files)
	if err != nil {
		t.Fatal(err)
	}
	swaps := KillSwaps(prices, entries)
	want := map[string]struct {
		command string
		what    string
	}{
		"UptimeRobot": {"moin cloud connect --server my-server", "1-minute checks alert you when your VPS or domain goes down."},
		"SnapShooter": {"moin backup set --server my-server --new-key", "50 GB of encrypted R2 database backups locked for 14 days that even root cannot delete."},
	}
	found := 0
	for _, s := range swaps {
		expected, ok := want[s.Tool]
		if !ok {
			continue
		}
		found++
		if s.Command != expected.command {
			t.Errorf("%s command = %q, want %q", s.Tool, s.Command, expected.command)
		}
		if s.What != expected.what {
			t.Errorf("%s what = %q, want %q", s.Tool, s.What, expected.what)
		}
	}
	if found != len(want) {
		t.Fatalf("found %d cloud swaps, want %d", found, len(want))
	}

	fallback := KillSwaps([]model.Price{{Tool: "Custom", Checked: "2026-11-28"}}, nil)
	if len(fallback) != 1 || fallback[0].Command != "moin cloud connect --server my-server" {
		t.Errorf("fallback swap = %+v, want connect command", fallback)
	}
}

func TestKillSwapsGiveEveryAppItsOwnFolder(t *testing.T) {
	prices := []model.Price{{Tool: "Sentry", App: "glitchtip"}, {Tool: "Zapier", App: "n8n"}}
	for _, swap := range KillSwaps(prices, []model.CatalogEntry{{Slug: "glitchtip"}, {Slug: "n8n"}}) {
		if want := "mkdir -p " + swap.App + " && cd " + swap.App + " && moin init --catalog " + swap.App; swap.Command != want {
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
		`<p class="moin-receipt-total moin-digits"><span data-kill-year>$1,247.88</span> <small>a year. Gone.</small></p>`,
		`<span data-kill-total>$103.99</span> a month`,
		`<details class="moin-expand" data-quiet>`,
		`2 more bills`,
		`>$0<`,
		`$49 a year`,
		`from about $5 a month`,
		`Prices checked November 2026`,
		`Copy it. Run it. Move your data. Then cancel.`,
		`First time?`,
		`curl -fsSL https://moin.run/cli.sh | sh`,
		`moin server add root@&lt;ip&gt;`,
		`mkdir -p glitchtip &amp;&amp; cd glitchtip &amp;&amp; moin init --catalog glitchtip`,
		`Copy all commands`,
		`Get the commands`,
		`data-kill-connect="moin cloud connect --server my-server"`,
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
	} {
		if strings.Contains(body, unwanted) {
			t.Errorf("kill page should not contain %q", unwanted)
		}
	}
	if strikes := strings.Count(body, `moin-tick-strike`); strikes != 7 {
		t.Errorf("moin-tick-strike count = %d, want 7 (price only)", strikes)
	}
}

func TestKillCopyAllConnectFirstAndJoining(t *testing.T) {
	swaps := []pages.KillSwap{
		{
			Price:   model.Price{Tool: "Doppler", USD: 21, PerSeat: true, Checked: "2026-11-28", App: "infisical", Ticked: true},
			ID:      "doppler",
			Name:    "Infisical",
			Command: "mkdir -p infisical && cd infisical && moin init --catalog infisical",
		},
		{
			Price:   model.Price{Tool: "UptimeRobot", USD: 12, Checked: "2026-12-25", Ticked: false},
			ID:      "uptimerobot",
			Name:    "moin cloud",
			Command: "moin cloud connect --server my-server",
		},
		{
			Price:   model.Price{Tool: "SnapShooter", USD: 19, Checked: "2026-12-25", Ticked: true},
			ID:      "snapshooter",
			Name:    "moin cloud",
			Command: "moin backup set --server my-server --new-key",
		},
		{
			Price:   model.Price{Tool: "Placeholder", USD: 10, Checked: "2026-12-25", Ticked: true},
			ID:      "placeholder",
			Name:    "moin cloud",
			Command: `moin cloud example <your-name>`,
		},
	}

	var buf strings.Builder
	if err := pages.Kill(swaps, 8).Render(t.Context(), &buf); err != nil {
		t.Fatal(err)
	}
	wantCopy := strings.Join([]string{
		"moin cloud connect --server my-server",
		"mkdir -p infisical && cd infisical && moin init --catalog infisical",
		"moin backup set --server my-server --new-key",
	}, " && \\\n")
	wantAttr := `data-copy="` + html.EscapeString(wantCopy) + `"`
	if !strings.Contains(buf.String(), wantAttr) {
		t.Errorf("Copy all did not prepend connect, join with && \\, and skip placeholder commands:\nwant attr: %s", wantAttr)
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
	if !strings.Contains(copyAll, "moin cloud connect --server my-server") {
		t.Errorf("Copy all missing connect command: %q", copyAll)
	}
	for _, forbidden := range []string{"status add", "heartbeat", "<", ">"} {
		if strings.Contains(copyAll, forbidden) {
			t.Errorf("Copy all must not contain %q, got:\n%s", forbidden, copyAll)
		}
	}
}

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
		"UptimeRobot":     {"moin cloud connect --server my-server", "Checks your site every minute. Tells you when it is down."},
		"Statuspage":      {`moin cloud status add <your-name> --title "My App" --domains <your-domain>`, "A public page that shows you are up."},
		"Healthchecks.io": {"moin cloud heartbeat add nightly-job --every 1d", "Tells you when a nightly job did not run."},
		"SnapShooter":     {"moin backup set --server my-server --new-key", "50 GB of database backups. A hacked server can't delete them."},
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
		`<p class="moin-receipt-total moin-digits"><span data-kill-year>$3,800.88</span> <small>a year. Gone.</small></p>`,
		`<span data-kill-total>$316.74</span> a month`,
		`<details class="moin-expand" data-quiet>`,
		`11 more bills`,
		`>$0<`,
		`$49 a year`,
		`from about $5 a month`,
		`Prices checked November 2026`,
		`Copy it. Run it. Move your data. Then cancel.`,
		`First time?`,
		`curl -fsSL https://moin.run/cli.sh | sh`,
		`moin server add root@&lt;ip&gt;`,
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
	if strikes := strings.Count(body, `moin-tick-strike`); strikes != 21 {
		t.Errorf("moin-tick-strike count = %d, want 21 (price only)", strikes)
	}
}

func TestKillCopyAllConnectFirstAndJoining(t *testing.T) {
	swaps := []pages.KillSwap{
		{
			Price:   model.Price{Tool: "Slack", USD: 8.75, PerSeat: true, Checked: "2026-11-28", App: "rocketchat", Ticked: true},
			ID:      "slack",
			Name:    "Rocket.Chat",
			Command: "moin app deploy --app rocketchat --server my-server --catalog rocketchat",
		},
		{
			Price:   model.Price{Tool: "UptimeRobot", USD: 12, Checked: "2026-12-25", Ticked: false},
			ID:      "uptimerobot",
			Name:    "moin cloud",
			Command: "moin cloud connect --server my-server",
		},
		{
			Price:   model.Price{Tool: "Healthchecks.io", USD: 20, Checked: "2026-12-25", Ticked: true},
			ID:      "healthchecks-io",
			Name:    "moin cloud",
			Command: "moin cloud heartbeat add nightly-job --every 1d",
		},
		{
			Price:   model.Price{Tool: "Statuspage", USD: 29, Checked: "2026-12-25", Ticked: true},
			ID:      "statuspage",
			Name:    "moin cloud",
			Command: `moin cloud status add <your-name> --title "My App" --domains <your-domain>`,
		},
	}

	var buf strings.Builder
	if err := pages.Kill(swaps, 10).Render(t.Context(), &buf); err != nil {
		t.Fatal(err)
	}
	wantCopy := strings.Join([]string{
		"moin cloud connect --server my-server",
		"moin app deploy --app rocketchat --server my-server --catalog rocketchat",
		"moin cloud heartbeat add nightly-job --every 1d",
	}, " && \\\n")
	wantAttr := `data-copy="` + html.EscapeString(wantCopy) + `"`
	if !strings.Contains(buf.String(), wantAttr) {
		t.Errorf("Copy all did not prepend connect, join with && \\, and skip placeholder commands:\nwant attr: %s", wantAttr)
	}

	for i := range swaps {
		swaps[i].Ticked = false
	}
	buf.Reset()
	if err := pages.Kill(swaps, 10).Render(t.Context(), &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "Tick a bill to see its command.") {
		t.Errorf("expected empty-state message when 0 bills are ticked")
	}
}

func TestKillCopyAllSkipsPlaceholderAndSharedStatusName(t *testing.T) {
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
	for _, forbidden := range []string{"status add", "my-app", "<your-name>", "<your-domain>", "<", ">"} {
		if strings.Contains(copyAll, forbidden) {
			t.Errorf("Copy all must not contain %q, got:\n%s", forbidden, copyAll)
		}
	}
}

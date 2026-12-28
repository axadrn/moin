package pages

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/axadrn/moin/site/internal/model"
)

func TestHomePricingRowsMatchPricesJSON(t *testing.T) {
	if len(homeFreeFeatures) != 6 {
		t.Errorf("len(homeFreeFeatures) = %d, want 6", len(homeFreeFeatures))
	}
	if len(homeCloudTools) != 2 {
		t.Errorf("len(homeCloudTools) = %d, want 2", len(homeCloudTools))
	}
	data, err := os.ReadFile("../../../content/prices.json")
	if err != nil {
		t.Fatal(err)
	}
	var prices []model.Price
	if err := json.Unmarshal(data, &prices); err != nil {
		t.Fatal(err)
	}
	cloudPrices := make(map[string]int64)
	for _, p := range prices {
		if p.App != "" {
			continue
		}
		cloudPrices[p.Tool] = p.Cents()
	}
	var sumUSD int
	for _, row := range homeCloudTools {
		wantCents, ok := cloudPrices[row.Tool]
		if !ok {
			t.Errorf("homeCloudTools tool %q missing from prices.json cloud tools", row.Tool)
			continue
		}
		gotCents := int64(row.USD) * 100
		if gotCents != wantCents {
			t.Errorf("homeCloudTools tool %q = %d cents, prices.json = %d cents", row.Tool, gotCents, wantCents)
		}
		sumUSD += row.USD
	}
	if len(homeCloudTools) != len(cloudPrices) {
		t.Errorf("homeCloudTools has %d cloud tools, prices.json has %d", len(homeCloudTools), len(cloudPrices))
	}
	if sumUSD != model.CloudReplacesUSD {
		t.Errorf("homeCloudTools tool USD sum = %d, want model.CloudReplacesUSD = %d", sumUSD, model.CloudReplacesUSD)
	}
}

func TestHomePricingFramesRenderCleanly(t *testing.T) {
	var buf bytes.Buffer
	if err := HomePricing().Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	for _, want := range []string{
		`data-free`,
		`data-featured`,
		`Open source · Apache-2.0`,
		`Yearly`,
		`Save $35`,
		`Monthly`,
		`$49`,
		`/ year`,
		`about $4.08 a month`,
		`$7`,
		`/ month`,
		`$84 a year`,
		`Try free for 30 days`,
		`Zero-downtime deploys and 1-command rollback`,
		`External offline &amp; uptime alerts: 1-minute checks alert you when your VPS or domain goes down.`,
		`UptimeRobot <s>$12/mo</s>`,
		`50 GB un-deletable off-site backups: encrypted R2 copies locked for 14 days that even root on a hacked server cannot delete.`,
		`SnapShooter <s>$19/mo</s>`,
		`2 tools separately`,
		`$31 / month`,
		`$4.08 / month`,
		`$7 / month`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("HomePricing() missing %q", want)
		}
	}
	for _, unwanted := range []string{
		`moin-bill`,
		`Statuspage`,
		`Healthchecks.io`,
		`Replaces $80 a month`,
		"\u2014",
	} {
		if strings.Contains(html, unwanted) {
			t.Errorf("HomePricing() rendered unwanted %q", unwanted)
		}
	}
}

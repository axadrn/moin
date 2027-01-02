package pages

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestHomePricingRendersFreePlanOnly(t *testing.T) {
	if len(homeFreeFeatures) != 6 {
		t.Errorf("len(homeFreeFeatures) = %d, want 6", len(homeFreeFeatures))
	}
	var buf bytes.Buffer
	if err := HomePricing().Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	for _, want := range []string{
		`data-free`,
		`Open source · Apache-2.0`,
		`$0`,
		`/ forever`,
		`Install moin for free`,
		`No account. No card. Pay only for your VPS.`,
		`Zero-downtime deploys and 1-command rollback`,
		`Declarative moin.yml in Git`,
		`Encrypted S3 backups, test-restored daily`,
		`Apache-2.0 open source, zero lock-in`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("HomePricing() missing %q", want)
		}
	}
	for _, unwanted := range []string{
		`data-featured`,
		`moin" + " cloud`,
		`$49`,
		`$7`,
		`Try free`,
		"moin-bill",
		"Statuspage",
		"Healthchecks.io",
		"\u2014",
	} {
		if strings.Contains(html, unwanted) {
			t.Errorf("HomePricing() rendered unwanted %q", unwanted)
		}
	}
}

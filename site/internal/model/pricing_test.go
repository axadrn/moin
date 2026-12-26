package model

import (
	"encoding/json"
	"os"
	"testing"
)

func TestCloudReplacesMatchesPricesJSON(t *testing.T) {
	data, err := os.ReadFile("../../content/prices.json")
	if err != nil {
		t.Fatal(err)
	}
	var prices []Price
	if err := json.Unmarshal(data, &prices); err != nil {
		t.Fatal(err)
	}
	var totalCents int64
	cloudTools := 0
	for _, p := range prices {
		if p.App != "" {
			continue
		}
		cloudTools++
		totalCents += p.Cents()
	}
	if cloudTools == 0 {
		t.Fatal("prices.json has no cloud replacement tools")
	}
	wantCents := int64(CloudReplacesUSD) * 100
	if totalCents != wantCents {
		t.Errorf("cloud replacement sum in prices.json = %d cents, want %d cents (CloudReplacesUSD = %d)", totalCents, wantCents, CloudReplacesUSD)
	}
}

func TestCloudPricingHelpers(t *testing.T) {
	if got := CloudYearlyRegularUSD(); got != 84 {
		t.Errorf("CloudYearlyRegularUSD() = %d, want 84", got)
	}
	if got := CloudYearlySaveUSD(); got != 35 {
		t.Errorf("CloudYearlySaveUSD() = %d, want 35", got)
	}
	if got := CloudMonthlyEquiv(); got != "$4.08" {
		t.Errorf("CloudMonthlyEquiv() = %q, want %q", got, "$4.08")
	}
}

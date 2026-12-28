package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestDomainListShowsManifestHintAndRejectsMutations(t *testing.T) {
	fakeServer(t, `[{"domain":"shop.example.com"}]`)
	var out bytes.Buffer
	if err := run(context.Background(), []string{"domain", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	shown := out.String()
	for _, want := range []string{"shop.example.com", "Edit domains in moin.yml and run", "moin app deploy"} {
		if !strings.Contains(shown, want) {
			t.Errorf("domain list out = %q, missing %q", shown, want)
		}
	}
	for _, args := range [][]string{
		{"domain", "add", "shop.example.com", "--app", "shop", "--server", "prod"},
		{"domain", "rm", "shop.example.com", "--app", "shop", "--server", "prod", "--yes"},
	} {
		if err := run(context.Background(), args, strings.NewReader(""), &bytes.Buffer{}); err == nil {
			t.Errorf("moin %s: want error for removed mutation action", strings.Join(args, " "))
		}
	}
}

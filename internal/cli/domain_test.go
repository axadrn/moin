package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestDomainAddAndRmDoNotAutoRestart(t *testing.T) {
	runs, _ := fakeServer(t, `{"app":"shop","deploy":2,"public_addresses":["203.0.113.10"]}`)
	var out bytes.Buffer
	if err := run(context.Background(), []string{"domain", "add", "shop.example.com", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "on-server domains add shop shop.example.com") || strings.Contains(ran, "on-server restart") {
		t.Errorf("ssh ran %q", ran)
	}
	shown := out.String()
	for _, want := range []string{"Saved.", "https://shop.example.com", "203.0.113.10", "app restart --app shop --server prod"} {
		if !strings.Contains(shown, want) {
			t.Errorf("domain add out = %q, missing %q", shown, want)
		}
	}

	out.Reset()
	if err := run(context.Background(), []string{"domain", "rm", "shop.example.com", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "on-server domains rm shop shop.example.com") {
		t.Errorf("ssh ran %q", ran)
	}
	shown = out.String()
	if !strings.Contains(shown, "Saved.") || !strings.Contains(shown, "app restart --app shop --server prod") {
		t.Errorf("domain rm out = %q, want saved message and restart hint", shown)
	}
}

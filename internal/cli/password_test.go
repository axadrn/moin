package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestPasswordSetComesOnStdin(t *testing.T) {
	runs, stdin := fakeServer(t, `{"app":"shop","release":4,"addresses":["https://shop.example.com"]}`)
	var out bytes.Buffer
	if err := run(context.Background(), []string{"password", "set", "--app", "shop", "--user", "ada", "--server", "prod"}, strings.NewReader("open sesame\n"), &out); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, stdin); got != "open sesame" {
		t.Errorf("the server read %q, want the password without its line break", got)
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "here password set shop --user ada") || strings.Contains(ran, "sesame") {
		t.Errorf("ssh ran %q", ran)
	}
	if !strings.Contains(out.String(), "asks every visitor") || !strings.Contains(out.String(), "Webhooks") || !strings.Contains(out.String(), "password rm --app shop --server prod") || strings.Contains(out.String(), "sesame") {
		t.Errorf("out = %q", out.String())
	}
}

func TestPasswordSetNeedsOne(t *testing.T) {
	runs, _ := fakeServer(t, "")
	err := run(context.Background(), []string{"password", "set", "--app", "shop", "--server", "prod"}, strings.NewReader("\n"), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "password set --app <app> --server <server>") || readFile(t, runs) != "" {
		t.Fatalf("err = %v, ran %q: want a refusal", err, readFile(t, runs))
	}
	err = run(context.Background(), []string{"password", "set", "--app", "shop"}, strings.NewReader("open sesame\n"), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "password set --app shop --server <server>") {
		t.Errorf("err = %v, want the command to type", err)
	}
}

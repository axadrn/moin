package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestPasswordSetComesOnStdin(t *testing.T) {
	runs, stdin := fakeServer(t, `{"app":"shop","deploy":4,"addresses":["https://shop.example.com"]}`)
	var out bytes.Buffer
	if err := run(context.Background(), []string{"password", "set", "--app", "shop", "--user", "ada", "--server", "prod"}, strings.NewReader("open sesame\n"), &out); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, stdin); got != "open sesame" {
		t.Errorf("the server read %q, want the password without its line break", got)
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "on-server password set shop --user ada") || strings.Contains(ran, "sesame") {
		t.Errorf("ssh ran %q", ran)
	}
	if strings.Contains(out.String(), "sesame") {
		t.Errorf("out = %q", out.String())
	}
	if !strings.Contains(out.String(), "Saved.") || !strings.Contains(out.String(), "app restart --app shop --server prod") {
		t.Errorf("out = %q, want saved message and restart hint", out.String())
	}
}

func TestPasswordSetWithoutUserFlagPreservesServerUser(t *testing.T) {
	runs, stdin := fakeServer(t, `{"app":"shop","deploy":4,"user":"ada"}`)
	var out bytes.Buffer
	if err := run(context.Background(), []string{"password", "set", "--app", "shop", "--server", "prod"}, strings.NewReader("new sesame\n"), &out); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, stdin); got != "new sesame" {
		t.Errorf("the server read %q, want new sesame", got)
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "on-server password set shop") || strings.Contains(ran, "--user") {
		t.Errorf("ssh ran %q, want no --user flag when omitted", ran)
	}
	if !strings.Contains(out.String(), "The user is ada") || !strings.Contains(out.String(), "https://ada:<password>@shop.example.com.") {
		t.Errorf("out = %q, want saved user ada", out.String())
	}
}

func TestPasswordRmDoesNotAutoRestart(t *testing.T) {
	runs, _ := fakeServer(t, `{"app":"shop","deploy":4}`)
	var out bytes.Buffer
	if err := run(context.Background(), []string{"password", "rm", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "on-server password rm shop") || strings.Contains(ran, "on-server restart") {
		t.Errorf("ssh ran %q", ran)
	}
	if !strings.Contains(out.String(), "Saved.") || !strings.Contains(out.String(), "app restart --app shop --server prod") {
		t.Errorf("out = %q, want saved message and restart hint", out.String())
	}
}

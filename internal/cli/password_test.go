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
	if strings.Contains(out.String(), "sesame") {
		t.Errorf("out = %q", out.String())
	}
}

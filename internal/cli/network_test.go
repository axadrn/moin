package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/ui/terminal"
)

func TestNetworkRmFailsClosedWhenLookupErrors(t *testing.T) {
	testComputer(t)
	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\nexit 255\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	err := run(context.Background(), []string{"network", "rm", "backend", "--app", "shop", "--server", "prod"}, strings.NewReader(""), io.Discard)
	if err == nil {
		t.Fatal("network rm with failing lookup: want error, got nil")
	}
	if ran := readFile(t, runs); strings.Contains(ran, "networks' 'rm'") || strings.Contains(ran, "networks rm") {
		t.Errorf("network rm must not run removal when lookup fails: %q", ran)
	}
}

func TestNetworkRmAsksWhenLastApp(t *testing.T) {
	runs, _ := fakeServer(t, `[{"name":"backend","apps":[{"app":"shop","service":"web","answers":"shop"}]}]`)

	err := run(context.Background(), []string{"network", "rm", "backend", "--app", "shop", "--server", "prod"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "last app on backend") {
		t.Fatalf("network rm last app without --yes: err = %v", err)
	}
	if ran := readFile(t, runs); strings.Contains(ran, "networks rm") {
		t.Errorf("unconfirmed network rm ran removal: %q", ran)
	}
}

func TestAppRmFailsClosedWhenNetworkLookupErrors(t *testing.T) {
	testComputer(t)
	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\nexit 255\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	var asked bytes.Buffer
	yes, _ := json.Marshal(terminal.Answer{Yes: true})
	var out strings.Builder
	w := &wire{questions: json.NewEncoder(&asked), answers: json.NewDecoder(bytes.NewReader(yes))}
	ctx := context.WithValue(context.Background(), terminalKey{}, tty{out: colors(&out), wire: w})

	err := run(ctx, []string{"app", "rm", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out)
	if err == nil {
		t.Fatal("app rm with failing network lookup: want error, got nil")
	}
	if ran := readFile(t, runs); strings.Contains(ran, "'rm' 'shop'") || strings.Contains(ran, "rm shop") {
		t.Errorf("app rm must not run removal when network lookup fails: %q", ran)
	}
}

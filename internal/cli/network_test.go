package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/ui/terminal"
)

func TestNetworkListShowsManifestHintAndRejectsMutations(t *testing.T) {
	fakeServer(t, `[{"name":"backend","apps":[{"app":"shop","service":"web","answers":"shop"}]}]`)
	var out bytes.Buffer
	if err := run(context.Background(), []string{"network", "--server", "prod"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	shown := out.String()
	for _, want := range []string{"backend", "Edit networks in moin.yml and run", "moin app deploy"} {
		if !strings.Contains(shown, want) {
			t.Errorf("network list out = %q, missing %q", shown, want)
		}
	}
	for _, args := range [][]string{
		{"network", "add", "backend", "--app", "shop", "--server", "prod"},
		{"network", "rm", "backend", "--app", "shop", "--server", "prod", "--yes"},
	} {
		if err := run(context.Background(), args, strings.NewReader(""), &bytes.Buffer{}); err == nil {
			t.Errorf("moin %s: want error for removed mutation action", strings.Join(args, " "))
		}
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

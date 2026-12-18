package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func fakeServer(t *testing.T, answer string) (runs, stdin string) {
	t.Helper()
	testComputer(t)
	dir := t.TempDir()
	runs, stdin = filepath.Join(dir, "runs"), filepath.Join(dir, "stdin")
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Skip("no cat")
	}
	tr, _ := exec.LookPath("tr")
	fake := "#!/bin/sh\necho \"$@\" | " + tr + " -d \"'\" >> " + runs + "\n" + cat + " >> " + stdin + "\nprintf '%s' '" + answer + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return runs, stdin
}

func readFile(t *testing.T, name string) string {
	t.Helper()
	body, _ := os.ReadFile(name)
	return string(body)
}

func TestEnvSetNeverTakesTheValueAsAnArgument(t *testing.T) {
	runs, _ := fakeServer(t, "")
	for _, args := range [][]string{{"API_KEY=hunter22", "--app", "shop"}, {"shop", "API_KEY=hunter22", "--server", "prod"}, {"API_KEY=hunter22", "--app", "shop", "--server", "root@prod"}} {
		err := run(context.Background(), append([]string{"env", "set"}, args...), strings.NewReader(""), &bytes.Buffer{})
		if err == nil || strings.Contains(err.Error(), "hunter22") {
			t.Errorf("%q: %v, want a refusal without the value", args, err)
		}
	}
	err := run(context.Background(), []string{"env", "set", "API_KEY=hunter22", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "never goes on the command line") || strings.Contains(err.Error(), "hunter22") {
		t.Fatalf("err = %v, want a refusal without the value", err)
	}
	if readFile(t, runs) != "" {
		t.Error("ssh ran")
	}
}

func TestEnvSetBeforeTheFirstDeploy(t *testing.T) {
	runs, stdin := fakeServer(t, `{"added":["API_KEY"],"replaced":[],"removed":[],"live":false}`)
	var out bytes.Buffer
	if err := run(context.Background(), []string{"env", "set", "API_KEY", "--app", "shop", "--server", "prod"}, strings.NewReader("hunter22\n"), &out); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, stdin); got != "hunter22" {
		t.Errorf("the server read %q, want the value without its line break", got)
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "here env set shop API_KEY") || strings.Contains(ran, "hunter22") {
		t.Errorf("ssh ran %q", ran)
	}
	if !strings.Contains(out.String(), "first deploy") || strings.Contains(out.String(), "hunter22") {
		t.Errorf("out = %q", out.String())
	}
}

func TestEnvSetFromAFile(t *testing.T) {
	runs, stdin := fakeServer(t, `{"added":["API_KEY"],"replaced":["PORT"],"removed":[],"live":false}`)
	file := filepath.Join(t.TempDir(), "prod.env")
	text := "PORT=3000\nAPI_KEY=hunter22\n"
	os.WriteFile(file, []byte(text), 0o600)
	var out bytes.Buffer
	err := run(context.Background(), []string{"env", "set", "--file", file, "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), "--yes") || strings.Contains(err.Error(), "hunter22") {
		t.Fatalf("err = %v, want it to ask for --yes", err)
	}
	if shown := out.String(); !strings.Contains(shown, "API_KEY") || !strings.Contains(shown, "PORT") || strings.Contains(shown, "hunter22") || strings.Contains(shown, "3000") {
		t.Errorf("shown = %q, want the names only", shown)
	}
	if readFile(t, runs) != "" {
		t.Fatal("it reached the server without a yes")
	}
	out.Reset()
	if err := run(context.Background(), []string{"env", "set", "--file", file, "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, stdin); got != text {
		t.Errorf("the server read %q, want the file", got)
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "here env set-file shop") || strings.Contains(ran, "hunter22") {
		t.Errorf("ssh ran %q", ran)
	}
	if strings.Contains(out.String(), "hunter22") || strings.Contains(out.String(), "3000") {
		t.Errorf("out = %q, want no value", out.String())
	}
}

func TestEnvSetFromStdin(t *testing.T) {
	_, stdin := fakeServer(t, `{"added":["API_KEY"],"replaced":[],"removed":[],"live":false}`)
	err := run(context.Background(), []string{"env", "set", "--file", "-", "--app", "shop", "--server", "prod"}, strings.NewReader("API_KEY=hunter22\n"), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("err = %v, want it to ask for --yes", err)
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"env", "set", "--file", "-", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader("API_KEY=hunter22\n"), &out); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, stdin); got != "API_KEY=hunter22\n" {
		t.Errorf("the server read %q", got)
	}
	if !strings.Contains(out.String(), "API_KEY") || strings.Contains(out.String(), "hunter22") {
		t.Errorf("out = %q", out.String())
	}
}

func TestEnvSetNameOrFile(t *testing.T) {
	runs, _ := fakeServer(t, "")
	for _, args := range [][]string{
		{"API_KEY", "--file", "-", "--app", "shop", "--server", "prod"},
		{"API_KEY", "--file", "-", "--app", "shop"},
		{"shop", "--file", "-", "--server", "prod"},
	} {
		err := run(context.Background(), append([]string{"env", "set"}, args...), strings.NewReader("API_KEY=hunter22\n"), &bytes.Buffer{})
		if err == nil || strings.Contains(err.Error(), "hunter22") {
			t.Errorf("%q: %v, want a stop", args, err)
		}
	}
	var out bytes.Buffer
	err := run(context.Background(), []string{"env", "set", "--file", "-", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader("https://ada:hunter22@example.com/?a=b\n"), &out)
	if err == nil || strings.Contains(err.Error()+out.String(), "hunter22") {
		t.Errorf("a line that is no KEY=value: %v, out %q", err, out.String())
	}
	if readFile(t, runs) != "" {
		t.Error("ssh ran")
	}
}

func TestRemoveAppAsksFirst(t *testing.T) {
	runs, _ := fakeServer(t, "")
	err := run(context.Background(), []string{"app", "rm", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--yes") || strings.Contains(readFile(t, runs), "here rm") {
		t.Fatalf("err = %v, ran %q: want a question first", err, readFile(t, runs))
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"app", "rm", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readFile(t, runs), "here rm shop") {
		t.Errorf("ssh ran %q", readFile(t, runs))
	}
	if !strings.Contains(out.String(), "volumes stay") {
		t.Errorf("out = %q, want it to say the volumes stay", out.String())
	}
}

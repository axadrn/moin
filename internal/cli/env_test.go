package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeServer puts an ssh in PATH that notes its arguments and its stdin
// and answers answer.
func fakeServer(t *testing.T, answer string) (runs, stdin string) {
	t.Helper()
	testLaptop(t)
	dir := t.TempDir()
	runs, stdin = filepath.Join(dir, "runs"), filepath.Join(dir, "stdin")
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Skip("no cat")
	}
	tr, _ := exec.LookPath("tr")
	// The words come quoted, like 'env' 'set': runs keeps them without.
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

// TestEnvSetNeverTakesTheValueAsAnArgument: KEY=value on the command line
// would stay in the shell history, so moin refuses it and runs nothing.
func TestEnvSetNeverTakesTheValueAsAnArgument(t *testing.T) {
	runs, _ := fakeServer(t, "")
	for _, args := range [][]string{{"API_KEY=hunter22", "--app", "shop"}, {"shop", "API_KEY=hunter22", "--server", "prod"}, {"API_KEY=hunter22", "--app", "shop", "--server", "root@prod"}} {
		err := envSet(context.Background(), args, strings.NewReader(""), &bytes.Buffer{})
		if err == nil || strings.Contains(err.Error(), "hunter22") {
			t.Errorf("%q: %v, want a refusal without the value", args, err)
		}
	}
	err := envSet(context.Background(), []string{"API_KEY=hunter22", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "never goes on the command line") || strings.Contains(err.Error(), "hunter22") {
		t.Fatalf("err = %v, want a refusal without the value", err)
	}
	if readFile(t, runs) != "" {
		t.Error("ssh ran")
	}
}

// TestEnvSetBeforeTheFirstDeploy: the value comes on stdin and goes to
// the server on stdin.
func TestEnvSetBeforeTheFirstDeploy(t *testing.T) {
	runs, stdin := fakeServer(t, `{"added":["API_KEY"],"replaced":[],"removed":[],"live":false}`)
	var out bytes.Buffer
	if err := envSet(context.Background(), []string{"API_KEY", "--app", "shop", "--server", "prod"}, strings.NewReader("hunter22\n"), &out); err != nil {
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

// TestEnvSetFromAFile: --file shows the names it sets, never a value, and
// without a terminal changes nothing unless --yes. The server gets the
// file on stdin, under set-file, which keeps the names not in it.
func TestEnvSetFromAFile(t *testing.T) {
	runs, stdin := fakeServer(t, `{"added":["API_KEY"],"replaced":["PORT"],"removed":[],"live":false}`)
	file := filepath.Join(t.TempDir(), "prod.env")
	text := "PORT=3000\nAPI_KEY=hunter22\n"
	os.WriteFile(file, []byte(text), 0o600)
	var out bytes.Buffer
	err := envSet(context.Background(), []string{"--file", file, "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out)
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
	// --file and its value may come before the verb too.
	if err := env(context.Background(), []string{"--file", file, "set", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader(""), &out); err != nil {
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

// TestEnvSetFromStdin: --file - reads the .env text from stdin, which is
// then no terminal to ask on: it needs --yes.
func TestEnvSetFromStdin(t *testing.T) {
	_, stdin := fakeServer(t, `{"added":["API_KEY"],"replaced":[],"removed":[],"live":false}`)
	err := envSet(context.Background(), []string{"--file", "-", "--app", "shop", "--server", "prod"}, strings.NewReader("API_KEY=hunter22\n"), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("err = %v, want it to ask for --yes", err)
	}
	var out bytes.Buffer
	if err := envSet(context.Background(), []string{"--file", "-", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader("API_KEY=hunter22\n"), &out); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, stdin); got != "API_KEY=hunter22\n" {
		t.Errorf("the server read %q", got)
	}
	if !strings.Contains(out.String(), "API_KEY") || strings.Contains(out.String(), "hunter22") {
		t.Errorf("out = %q", out.String())
	}
}

// TestEnvSetNameOrFile: a name and --file together stop, before ssh, even
// without --server. A file with a line that is no KEY=value stops before
// it shows a name, which may be a secret.
func TestEnvSetNameOrFile(t *testing.T) {
	runs, _ := fakeServer(t, "")
	for _, args := range [][]string{
		{"API_KEY", "--file", "-", "--app", "shop", "--server", "prod"},
		{"API_KEY", "--file", "-", "--app", "shop"},
		{"shop", "--file", "-", "--server", "prod"},
	} {
		err := envSet(context.Background(), args, strings.NewReader("API_KEY=hunter22\n"), &bytes.Buffer{})
		if err == nil || strings.Contains(err.Error(), "hunter22") {
			t.Errorf("%q: %v, want a stop", args, err)
		}
	}
	var out bytes.Buffer
	err := envSet(context.Background(), []string{"--file", "-", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader("https://ada:hunter22@example.com/?a=b\n"), &out)
	if err == nil || strings.Contains(err.Error()+out.String(), "hunter22") {
		t.Errorf("a line that is no KEY=value: %v, out %q", err, out.String())
	}
	if readFile(t, runs) != "" {
		t.Error("ssh ran")
	}
}

// TestEnvRmAsksFirst: without a terminal it needs --yes; then the server
// removes the one name.
func TestEnvRmAsksFirst(t *testing.T) {
	runs, _ := fakeServer(t, `{"added":[],"replaced":[],"removed":["API_KEY"],"live":false}`)
	err := envRm(context.Background(), []string{"API_KEY", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--yes") || readFile(t, runs) != "" {
		t.Fatalf("err = %v, ran %q: want a question first", err, readFile(t, runs))
	}
	var out bytes.Buffer
	if err := envRm(context.Background(), []string{"API_KEY", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readFile(t, runs), "here env rm shop API_KEY") {
		t.Errorf("ssh ran %q", readFile(t, runs))
	}
	if !strings.Contains(out.String(), "removes API_KEY") {
		t.Errorf("out = %q", out.String())
	}
	err = envRm(context.Background(), []string{"API_KEY=hunter22", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader(""), &bytes.Buffer{})
	if err == nil || strings.Contains(err.Error(), "hunter22") {
		t.Errorf("err = %v, want a refusal without the value", err)
	}
}

// TestEnvEditAndPushAreGone: they stop with the new form and reach no
// server.
func TestEnvEditAndPushAreGone(t *testing.T) {
	runs, _ := fakeServer(t, "")
	for _, args := range [][]string{{"edit", "--app", "shop", "--server", "prod"}, {"push", "prod.env", "--app", "shop", "--server", "prod", "--yes"}, {"--server", "prod", "push", "-"}} {
		err := env(context.Background(), args, strings.NewReader("API_KEY=hunter22\n"), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "does not exist") || !strings.Contains(err.Error(), "env set --file <file|-> --app <app> --server <server>") || !strings.Contains(err.Error(), "env rm <NAME>") {
			t.Errorf("%q: %v, want the new form", args, err)
		}
	}
	if readFile(t, runs) != "" {
		t.Error("ssh ran")
	}
}

// TestEnvNamesTheApp: moin env names the app and its server. The app as
// a word stops with the new form.
func TestEnvNamesTheApp(t *testing.T) {
	fakeServer(t, `["API_KEY"]`)
	var out bytes.Buffer
	if err := env(context.Background(), []string{"--app", "shop", "--server", "prod"}, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), "API_KEY") {
		t.Errorf("err = %v, out %q", err, out.String())
	}
	err := env(context.Background(), []string{"new-app"}, strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "The app is a flag") {
		t.Errorf("err = %v, want the new form", err)
	}
}

// TestEnvOfEveryApp: moin env lists the names of every app, each under
// its name and server. --app and --server narrow it.
func TestEnvOfEveryApp(t *testing.T) {
	testLaptop(t)
	dir := t.TempDir()
	fake := "#!/bin/sh\ncase \"$*\" in\n*apps*) echo '{\"apps\": [{\"name\": \"shop\"}, {\"name\": \"blog\"}]}' ;;\n*) echo '[\"API_KEY\"]' ;;\nesac\n"
	os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755)
	t.Setenv("PATH", dir)
	var out bytes.Buffer
	if err := env(context.Background(), []string{"--server", "prod", "--json"}, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), `"app": "shop"`) || !strings.Contains(out.String(), `"app": "blog"`) {
		t.Errorf("every app on prod: %v, out %s", err, out.String())
	}
	out.Reset()
	if err := env(context.Background(), []string{"--app", "blog", "--server", "prod", "--json"}, strings.NewReader(""), &out); err != nil || strings.Contains(out.String(), "shop") || !strings.Contains(out.String(), `"names": [`) {
		t.Errorf("--app blog: %v, out %s", err, out.String())
	}
}

// One app whose env cannot be read leaves the others in the list, and a
// list of many apps hints at no one of them.
func TestEnvListGoesOn(t *testing.T) {
	testLaptop(t)
	dir := t.TempDir()
	fake := "#!/bin/sh\ncase \"$*\" in\n*apps*) echo '{\"apps\": [{\"name\": \"shop\"}, {\"name\": \"blog\"}]}' ;;\n*blog*) exit 1 ;;\n*) echo '[\"API_KEY\"]' ;;\nesac\n"
	os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755)
	t.Setenv("PATH", dir)
	var out bytes.Buffer
	if err := env(context.Background(), []string{"--server", "prod"}, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), "API_KEY") {
		t.Errorf("err = %v, out %q", err, out.String())
	}
	if !strings.Contains(out.String(), "env set <NAME> --app shop --server prod") {
		t.Errorf("one app shown, the hint names it: %q", out.String())
	}
	fake = strings.Replace(fake, "*blog*) exit 1 ;;\n", "", 1)
	os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755)
	out.Reset()
	if err := env(context.Background(), []string{"--server", "prod"}, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), "env set <NAME> --app <app> --server <server>") {
		t.Errorf("two apps, the hint names none: %v, %q", err, out.String())
	}
}

// TestCompose prints the file as it is, or as JSON.
func TestCompose(t *testing.T) {
	fakeServer(t, `{"app":"shop","release":3,"compose":"name: moin-shop\n"}`)
	var out bytes.Buffer
	if err := compose(context.Background(), []string{"--app", "shop", "--server", "prod"}, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "name: moin-shop\n" {
		t.Errorf("out = %q, want the file alone", out.String())
	}
	out.Reset()
	if err := compose(context.Background(), []string{"--app", "shop", "--server", "prod", "--json"}, &out); err != nil || !strings.Contains(out.String(), `"release": 3`) {
		t.Errorf("json = %q, %v", out.String(), err)
	}
}

// TestRemoveAppAsksFirst: without a terminal it needs --yes; then the
// server removes it.
func TestRemoveAppAsksFirst(t *testing.T) {
	runs, _ := fakeServer(t, "")
	err := removeApp(context.Background(), []string{"--app", "shop", "--server", "prod"}, strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--yes") || strings.Contains(readFile(t, runs), "here rm") {
		t.Fatalf("err = %v, ran %q: want a question first", err, readFile(t, runs))
	}
	var out bytes.Buffer
	if err := removeApp(context.Background(), []string{"--app", "shop", "--server", "prod", "--yes"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readFile(t, runs), "here rm shop") {
		t.Errorf("ssh ran %q", readFile(t, runs))
	}
	if !strings.Contains(out.String(), "volumes stay") {
		t.Errorf("out = %q, want it to say the volumes stay", out.String())
	}
}

// A list where every app failed, like against a server of another
// version, fails too: it never says there is nothing.
func TestListWhereEveryAppFailed(t *testing.T) {
	testLaptop(t)
	dir := t.TempDir()
	fake := "#!/bin/sh\ncase \"$*\" in\n*apps*) echo '{\"apps\": [{\"name\": \"shop\"}, {\"name\": \"blog\"}]}' ;;\n*) exit 1 ;;\nesac\n"
	os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755)
	t.Setenv("PATH", dir)
	for name, list := range map[string]func(context.Context, []string, io.Reader, io.Writer) error{"env": env, "password": password, "follow": follow, "domains": domains} {
		var out bytes.Buffer
		err := list(context.Background(), []string{"--server", "prod", "--json"}, strings.NewReader(""), &out)
		if !errors.Is(err, errReported) || out.Len() != 0 {
			t.Errorf("%s: %v, out %q: want a failure and nothing on stdout", name, err, out.String())
		}
	}
}

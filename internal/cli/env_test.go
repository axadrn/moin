package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/ui/terminal"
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
	for _, args := range [][]string{
		{"API_KEY=hunter22", "--app", "shop"},
		{"shop", "API_KEY=hunter22", "--server", "prod"},
		{"API_KEY=hunter22", "--app", "shop", "--server", "root@prod"},
		{"API_KEY=hunter22", "--app", "shop", "--server", "prod"},
	} {
		err := run(context.Background(), append([]string{"env", "set"}, args...), strings.NewReader(""), &bytes.Buffer{})
		if err == nil || strings.Contains(err.Error(), "hunter22") {
			t.Errorf("%q: %v, want a refusal without the value", args, err)
		}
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
	if ran := readFile(t, runs); !strings.Contains(ran, "on-server env set shop API_KEY") || strings.Contains(ran, "hunter22") {
		t.Errorf("ssh ran %q", ran)
	}
	if strings.Contains(out.String(), "hunter22") {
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
	if ran := readFile(t, runs); !strings.Contains(ran, "on-server env set-file shop") || strings.Contains(ran, "hunter22") {
		t.Errorf("ssh ran %q", ran)
	}
	if strings.Contains(out.String(), "hunter22") || strings.Contains(out.String(), "3000") {
		t.Errorf("out = %q, want no value", out.String())
	}
}

func TestEnvSetFileStdinWireMode(t *testing.T) {
	runs, stdin := fakeServer(t, `{"added":["API_KEY"],"replaced":["PORT"],"removed":[],"live":false}`)
	const payload = "PORT=3000\nAPI_KEY=hunter22\n"

	var answers bytes.Buffer
	enc := json.NewEncoder(&answers)
	_ = enc.Encode(terminal.Answer{Text: payload})
	_ = enc.Encode(terminal.Answer{Yes: true})

	var asked bytes.Buffer
	var out bytes.Buffer
	w := &wire{questions: json.NewEncoder(&asked), answers: json.NewDecoder(&answers)}
	ctx := context.WithValue(context.Background(), terminalKey{}, tty{out: colors(&out), wire: w})

	if err := run(ctx, []string{"env", "set", "--file", "-", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("wire env set --file -: %v", err)
	}

	var questions []terminal.Question
	dec := json.NewDecoder(&asked)
	for dec.More() {
		var q terminal.Question
		if err := dec.Decode(&q); err != nil {
			t.Fatalf("decode question: %v", err)
		}
		questions = append(questions, q)
	}
	if len(questions) != 2 {
		t.Fatalf("asked %d wire questions, want 2: %+v", len(questions), questions)
	}
	if questions[0].Input == nil || !questions[0].Input.Hidden || !questions[0].Input.Multiline || questions[0].Input.Question != "Paste .env lines:" {
		t.Fatalf("first question = %+v, want hidden multiline Paste .env lines:", questions[0].Input)
	}
	if questions[1].Confirm == nil || questions[1].Confirm.Question != "Set them?" {
		t.Fatalf("second question = %+v, want Confirm Set them?", questions[1].Confirm)
	}

	shown := out.String()
	if !strings.Contains(shown, "API_KEY") || !strings.Contains(shown, "PORT") {
		t.Errorf("output missing variable names: %q", shown)
	}
	if strings.Contains(shown, "hunter22") || strings.Contains(shown, "3000") {
		t.Errorf("output leaked secret values: %q", shown)
	}
	if got := readFile(t, stdin); got != payload {
		t.Errorf("server stdin = %q, want %q", got, payload)
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "on-server env set-file shop") || strings.Contains(ran, "hunter22") {
		t.Errorf("ssh ran %q", ran)
	}

	runsDeclined, _ := fakeServer(t, `{"added":["API_KEY"],"live":false}`)
	var declineAnswers bytes.Buffer
	decEnc := json.NewEncoder(&declineAnswers)
	_ = decEnc.Encode(terminal.Answer{Text: payload})
	_ = decEnc.Encode(terminal.Answer{Yes: false})
	var declineOut bytes.Buffer
	var declineAsked bytes.Buffer
	dw := &wire{questions: json.NewEncoder(&declineAsked), answers: json.NewDecoder(&declineAnswers)}
	dctx := context.WithValue(context.Background(), terminalKey{}, tty{out: colors(&declineOut), wire: dw})
	if err := run(dctx, []string{"env", "set", "--file", "-", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &declineOut); err == nil {
		t.Fatal("expected declined wire confirmation to fail")
	}
	if readFile(t, runsDeclined) != "" {
		t.Fatal("ssh must not run when confirmation is declined")
	}
	if strings.Contains(declineOut.String(), "hunter22") || strings.Contains(declineOut.String(), "3000") {
		t.Errorf("declined output leaked secret values: %q", declineOut.String())
	}
}

func TestEnvSetFileDashErrorsAndTTYRefusal(t *testing.T) {
	runs, _ := fakeServer(t, `{"added":["API_KEY"],"live":false}`)

	err := run(context.Background(), []string{"env", "set", "--file", "-", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader("# only comment\n"), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "the pasted .env has no env vars") || strings.Contains(err.Error(), "- has no env vars") {
		t.Fatalf("empty stdin err = %v, want friendly pasted .env wording", err)
	}

	err = run(context.Background(), []string{"env", "set", "--file", "-", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader("NOT_A_PAIR\n"), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "the pasted .env:") || strings.HasPrefix(err.Error(), "-:") {
		t.Fatalf("bad stdin err = %v, want friendly pasted .env wording", err)
	}

	huge := "BIG=" + strings.Repeat("v", 1<<20+1)
	err = run(context.Background(), []string{"env", "set", "--file", "-", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader(huge), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "the pasted .env is more than 1 MB") {
		t.Fatalf("oversized stdin err = %v, want friendly pasted .env size wording", err)
	}

	prev := isTerminal
	isTerminal = func(io.Reader) bool { return true }
	t.Cleanup(func() { isTerminal = prev })

	err = run(context.Background(), []string{"env", "set", "--file", "-", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader("API_KEY=hunter22\n"), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "only prompts for secrets in an interactive terminal") || strings.Contains(err.Error(), "hunter22") {
		t.Fatalf("TTY without terminal prompt err = %v, want interactive terminal refusal without secret", err)
	}
	if readFile(t, runs) != "" {
		t.Fatal("ssh must not run on error or TTY refusal")
	}
}

func TestRemoveAppAsksFirst(t *testing.T) {
	runs, _ := fakeServer(t, "")
	err := run(context.Background(), []string{"app", "rm", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--yes") || strings.Contains(readFile(t, runs), "on-server rm") {
		t.Fatalf("err = %v, ran %q: want a question first", err, readFile(t, runs))
	}
	if err := run(context.Background(), []string{"app", "rm", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader(""), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readFile(t, runs), "on-server rm shop") {
		t.Errorf("ssh ran %q", readFile(t, runs))
	}
}

func TestEnvSetLiveDoesNotAutoRestart(t *testing.T) {
	runs, stdin := fakeServer(t, `{"added":["API_KEY"],"replaced":[],"removed":[],"live":true}`)
	var out bytes.Buffer
	if err := run(context.Background(), []string{"env", "set", "API_KEY", "--app", "shop", "--server", "prod"}, strings.NewReader("hunter22\n"), &out); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, stdin); got != "hunter22" {
		t.Errorf("the server read %q, want hunter22", got)
	}
	ran := readFile(t, runs)
	if !strings.Contains(ran, "on-server env set shop API_KEY") {
		t.Errorf("ssh ran %q, want env set", ran)
	}
	if strings.Contains(ran, "on-server restart") {
		t.Errorf("ssh ran %q, must not auto-restart", ran)
	}
	shown := out.String()
	if !strings.Contains(shown, "Saved.") || !strings.Contains(shown, "app restart --app shop --server prod") {
		t.Errorf("out = %q, want saved message and restart hint", shown)
	}
}

func TestEnvRmLiveDoesNotAutoRestart(t *testing.T) {
	runs, _ := fakeServer(t, `{"added":[],"replaced":[],"removed":["API_KEY"],"live":true}`)
	var out bytes.Buffer
	if err := run(context.Background(), []string{"env", "rm", "API_KEY", "--app", "shop", "--server", "prod", "--yes"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	ran := readFile(t, runs)
	if !strings.Contains(ran, "on-server env rm shop API_KEY") {
		t.Errorf("ssh ran %q, want env rm", ran)
	}
	if strings.Contains(ran, "on-server restart") {
		t.Errorf("ssh ran %q, must not auto-restart", ran)
	}
	shown := out.String()
	if !strings.Contains(shown, "Saved.") || !strings.Contains(shown, "app restart --app shop --server prod") {
		t.Errorf("out = %q, want saved message and restart hint", shown)
	}
}

func TestCLIInputLimitsRejectOversizedStdin(t *testing.T) {
	t.Run("env value", func(t *testing.T) {
		runs, _ := fakeServer(t, `{"added":["BIG"],"live":false}`)
		huge := strings.Repeat("a", 1<<20+1)
		err := run(context.Background(), []string{"env", "set", "BIG", "--app", "shop", "--server", "prod"}, strings.NewReader(huge), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "more than 1 MB") {
			t.Fatalf("err = %v, want oversized error", err)
		}
		if readFile(t, runs) != "" {
			t.Fatal("ssh must not run when stdin value exceeds limit")
		}
	})

	t.Run("password client", func(t *testing.T) {
		huge := strings.Repeat("p", 4<<10+1)
		_, err := readPassword(context.Background(), strings.NewReader(huge), "shop")
		if err == nil || !strings.Contains(err.Error(), "4 KB") {
			t.Fatalf("err = %v, want oversized password error", err)
		}
	})

	t.Run("password on-server", func(t *testing.T) {
		huge := strings.Repeat("p", 4<<10+1)
		err := onServerPassword(t.TempDir(), []string{"set", "shop", "--user", "ada"}, strings.NewReader(huge), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "4 KB") {
			t.Fatalf("err = %v, want oversized password error", err)
		}
	})

	t.Run("sql on-server", func(t *testing.T) {
		huge := strings.Repeat("q", 1<<20+1)
		err := onServerSQL(context.Background(), t.TempDir(), []string{"shop"}, strings.NewReader(huge), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "1 MB") {
			t.Fatalf("err = %v, want oversized SQL error", err)
		}
	})

	t.Run("env set on-server", func(t *testing.T) {
		huge := strings.Repeat("v", 1<<20+1)
		err := onServerEnv(context.Background(), t.TempDir(), []string{"set", "shop", "BIG"}, strings.NewReader(huge), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "more than 1 MB") {
			t.Fatalf("err = %v, want oversized env set error", err)
		}
	})

	t.Run("env set-file on-server", func(t *testing.T) {
		huge := "BIG=" + strings.Repeat("v", 1<<20+1)
		err := onServerEnv(context.Background(), t.TempDir(), []string{"set-file", "shop"}, strings.NewReader(huge), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "more than 1 MB") {
			t.Fatalf("err = %v, want oversized env set-file error", err)
		}
	})
}

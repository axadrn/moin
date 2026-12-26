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

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/ui/terminal"
)

func TestAddEmailAlert(t *testing.T) {
	testComputer(t)
	dir := t.TempDir()
	sent, runs := filepath.Join(dir, "sent"), filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\nread -r line\nprintf '%s' \"$line\" > " + sent + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	args := []string{"email", "--server", "prod", "--to", "ada@example.com", "--smtp", "smtp.example.com:587", "--user", "alerts@example.com"}

	if err := run(context.Background(), append([]string{"alert", "add"}, args...), strings.NewReader("secret-password\n"), io.Discard); err != nil {
		t.Fatal(err)
	}
	var got alert.Destination
	data, _ := os.ReadFile(sent)
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("the server got %q: %v", data, err)
	}
	want := alert.Destination{Kind: "email", To: "ada@example.com", SMTP: "smtp.example.com:587", User: "alerts@example.com", Password: "secret-password"}
	if got != want {
		t.Errorf("the server got %+v, want %+v", got, want)
	}
	if ran, _ := os.ReadFile(runs); strings.Contains(string(ran), "secret-password") || !strings.Contains(string(ran), "'alerts' 'add'") {
		t.Errorf("ssh ran with %q", ran)
	}

	if err := run(context.Background(), append([]string{"alert", "add"}, args...), strings.NewReader(""), io.Discard); err == nil {
		t.Error("an email alert without a password: want an error")
	}
	if err := run(context.Background(), append([]string{"alert", "add"}, append(args, "--password", "secret-password")...), strings.NewReader(""), io.Discard); err == nil {
		t.Error("--password is a flag: want an error")
	}
}

func TestAddWebhookAlertSecret(t *testing.T) {
	testComputer(t)
	dir := t.TempDir()
	sent, runs := filepath.Join(dir, "sent"), filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\nread -r line\nprintf '%s' \"$line\" > " + sent + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	var out strings.Builder
	if err := run(context.Background(), []string{"alert", "add", "webhook", "--server", "prod", "--url", "https://hooks.example.com/moin"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	var got alert.Destination
	data, _ := os.ReadFile(sent)
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("the server got %q: %v", data, err)
	}
	if got.Kind != "webhook" || len(got.Secret) < 20 || !strings.Contains(out.String(), got.Secret) {
		t.Errorf("the server got %+v, the CLI said %q", got, out.String())
	}
	if ran, _ := os.ReadFile(runs); strings.Contains(string(ran), got.Secret) {
		t.Errorf("ssh ran with the secret: %q", ran)
	}
}

func TestAddWebhookAlertHidesTypedURL(t *testing.T) {
	testComputer(t)
	dir := t.TempDir()
	sent, runs := filepath.Join(dir, "sent"), filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\nread -r line\nprintf '%s' \"$line\" > " + sent + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	const secretURL = "https://hooks.slack.com/services/T000/B000/SUPER_SECRET_TOKEN"
	var asked bytes.Buffer
	answers, _ := json.Marshal(terminal.Answer{Text: secretURL})
	var out strings.Builder
	w := &wire{questions: json.NewEncoder(&asked), answers: json.NewDecoder(bytes.NewReader(answers))}
	ctx := context.WithValue(context.Background(), terminalKey{}, tty{out: colors(&out), wire: w})

	if err := run(ctx, []string{"alert", "add", "slack", "--server", "prod"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("alert add slack: %v\n%s", err, out.String())
	}
	var q terminal.Question
	if err := json.Unmarshal(asked.Bytes(), &q); err != nil {
		t.Fatalf("question json %q: %v", asked.String(), err)
	}
	if q.Input == nil || !q.Input.Hidden {
		t.Fatalf("expected hidden input prompt for webhook URL, got %+v", q.Input)
	}
	if strings.Contains(out.String(), secretURL) || strings.Contains(out.String(), "SUPER_SECRET_TOKEN") {
		t.Errorf("typed webhook URL leaked into output: %q", out.String())
	}
	if ran, _ := os.ReadFile(runs); strings.Contains(string(ran), "SUPER_SECRET_TOKEN") {
		t.Errorf("webhook URL leaked into ssh args: %q", ran)
	}
	var got alert.Destination
	data, _ := os.ReadFile(sent)
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("the server got %q: %v", data, err)
	}
	if got.Kind != "slack" || got.URL != secretURL {
		t.Errorf("the server got %+v, want slack with typed URL", got)
	}
}

func TestRemoveAlertValidatesIndexAndShowsName(t *testing.T) {
	runs, _ := fakeServer(t, `["telegram chat 42","email ada@example.com"]`)

	for _, bad := range [][]string{{"abc"}, {"0"}, {"--", "-1"}} {
		args := append([]string{"alert", "rm", "--server", "prod"}, bad...)
		err := run(context.Background(), args, strings.NewReader(""), io.Discard)
		if err == nil || !strings.Contains(err.Error(), "not an alert number") {
			t.Errorf("alert rm %v: err = %v, want invalid number error", bad, err)
		}
	}
	if ran := readFile(t, runs); ran != "" {
		t.Errorf("invalid index should fail before ssh, ran %q", ran)
	}

	err := run(context.Background(), []string{"alert", "rm", "3", "--server", "prod"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "no alert 3") {
		t.Errorf("out-of-range alert rm 3: err = %v", err)
	}
	if ran := readFile(t, runs); strings.Contains(ran, "alerts rm") {
		t.Errorf("out-of-range index should not run alerts rm: %q", ran)
	}

	err = run(context.Background(), []string{"alert", "rm", "2", "--server", "prod"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "Remove alert 2 (email ada@example.com) from prod?") {
		t.Errorf("confirm error = %v, want alert name in question", err)
	}
	if ran := readFile(t, runs); strings.Contains(ran, "alerts rm") {
		t.Errorf("unconfirmed alert rm should not remove: %q", ran)
	}

	var out strings.Builder
	if err := run(context.Background(), []string{"alert", "rm", "2", "--server", "prod", "--yes"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("alert rm 2 --yes: %v", err)
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "alerts rm 2") {
		t.Errorf("ssh ran %q, want alerts rm 2", ran)
	}
	if !strings.Contains(out.String(), "email ada@example.com") {
		t.Errorf("output = %q, want removed alert name", out.String())
	}
}

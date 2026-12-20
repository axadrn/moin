package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/alert"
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

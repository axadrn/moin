package cli

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/daemon"
)

func encryptedCopy(t *testing.T, body string, zipped bool, key *age.HybridIdentity) []byte {
	t.Helper()
	var copy bytes.Buffer
	encrypted, err := age.Encrypt(&copy, key.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	if zipped {
		zip := gzip.NewWriter(encrypted)
		zip.Write([]byte(body))
		zip.Close()
	} else {
		encrypted.Write([]byte(body))
	}
	encrypted.Close()
	return copy.Bytes()
}

func TestOpenCopy(t *testing.T) {
	yours, _ := age.GenerateHybridIdentity()
	other, _ := age.GenerateHybridIdentity()
	rows := strings.Repeat("rows ", 20000)
	sqlite := encryptedCopy(t, sqliteStart+rows, true, yours)
	postgres := encryptedCopy(t, postgresStart+rows, false, yours)
	if err := openCopy(bytes.NewReader(sqlite), "", yours); err != nil {
		t.Errorf("a SQLite copy: %v", err)
	}
	if err := openCopy(bytes.NewReader(postgres), "postgres", yours); err != nil {
		t.Errorf("a Postgres copy: %v", err)
	}
	for _, start := range []string{"-- MySQL dump 10.13\n", "/*M!999999\\- enable the sandbox mode */\n"} {
		if err := openCopy(bytes.NewReader(encryptedCopy(t, start+rows, true, yours)), "mysql", yours); err != nil {
			t.Errorf("a MySQL copy that starts %q: %v", start, err)
		}
	}
	if err := openCopy(bytes.NewReader(encryptedCopy(t, "\x6d\xe2\x99\x81"+rows, true, yours)), "mongo", yours); err != nil {
		t.Errorf("a MongoDB copy: %v", err)
	}
	if err := openCopy(bytes.NewReader(encryptedCopy(t, "PK\x03\x04"+rows, false, yours)), "clickhouse", yours); err != nil {
		t.Errorf("a ClickHouse copy: %v", err)
	}
	if err := openCopy(bytes.NewReader(encryptedCopy(t, "REDIS0012"+rows, true, yours)), "redis", yours); err != nil {
		t.Errorf("a Redis copy: %v", err)
	}
	if err := openCopy(bytes.NewReader(encryptedCopy(t, "short", true, yours)), "mongo", yours); err == nil {
		t.Error("a few bytes that are no database passed")
	}
	if err := openCopy(bytes.NewReader(encryptedCopy(t, "an error page that is long enough", true, yours)), "mysql", yours); err == nil {
		t.Error("gzipped text that is no database passed")
	}
	if err := openCopy(bytes.NewReader(sqlite), "", other); err == nil || !strings.Contains(err.Error(), "this key does not open the copy") {
		t.Errorf("another key: %v", err)
	}
	if err := openCopy(bytes.NewReader(sqlite[:len(sqlite)/2]), "", yours); err == nil {
		t.Error("half a copy passed")
	}
	if err := openCopy(bytes.NewReader(postgres[:len(postgres)-1]), "postgres", yours); err == nil {
		t.Error("a copy cut short by one byte passed")
	}
	if err := openCopy(bytes.NewReader(encryptedCopy(t, "an error page", false, yours)), "postgres", yours); err == nil {
		t.Error("something that is no database passed")
	}
}

func TestAddEmailAlert(t *testing.T) {
	testLaptop(t)
	dir := t.TempDir()
	sent, runs := filepath.Join(dir, "sent"), filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\nread -r line\nprintf '%s' \"$line\" > " + sent + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	args := []string{"email", "--server", "prod", "--to", "ada@example.com", "--smtp", "smtp.example.com:587", "--user", "alerts@example.com"}

	if err := addAlert(context.Background(), args, strings.NewReader("secret-password\n"), io.Discard); err != nil {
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

	if err := addAlert(context.Background(), args, strings.NewReader(""), io.Discard); err == nil {
		t.Error("an email alert without a password: want an error")
	}
	if err := addAlert(context.Background(), append(args, "--password", "secret-password"), strings.NewReader(""), io.Discard); err == nil {
		t.Error("--password is a flag: want an error")
	}
}

func TestAddWebhookAlertSecret(t *testing.T) {
	testLaptop(t)
	dir := t.TempDir()
	sent, runs := filepath.Join(dir, "sent"), filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\nread -r line\nprintf '%s' \"$line\" > " + sent + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	var out strings.Builder
	if err := addAlert(context.Background(), []string{"webhook", "--server", "prod", "--url", "https://hooks.example.com/moin"}, strings.NewReader(""), &out); err != nil {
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

func TestRestoreWithKeyFile(t *testing.T) {
	key, _ := age.GenerateHybridIdentity()
	dir := t.TempDir()
	sent, runs := filepath.Join(dir, "sent"), filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\nread -r line\nprintf '%s' \"$line\" > " + sent + "\necho '{\"database\": \"data/app.db\", \"to\": \"c1\", \"undo\": \"undo-u1\"}'\n"
	os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755)
	t.Setenv("PATH", dir)
	testLaptop(t)
	file := filepath.Join(dir, "key.txt")
	os.WriteFile(file, []byte("# created: 2026-12-01\n# public key: "+key.Recipient().String()+"\n"+key.String()+"\n"), 0o600)
	for _, c := range []struct {
		keyFile string
		stdin   string
	}{{file, ""}, {"-", key.String() + "\n"}} {
		var out strings.Builder
		args := []string{"restore", "--app", "shop", "--server", "web-1", "--from", "prod", "--to", "c1", "--key-file", c.keyFile, "--yes"}
		if err := backups(t.Context(), args, strings.NewReader(c.stdin), &out); err != nil {
			t.Fatalf("--key-file %s: %v", c.keyFile, err)
		}
		if got, _ := os.ReadFile(sent); strings.TrimSpace(string(got)) != key.String() {
			t.Errorf("--key-file %s: the server got %q", c.keyFile, got)
		}
		if ran, _ := os.ReadFile(runs); strings.Contains(string(ran), key.String()) || !strings.Contains(string(ran), "'--key-stdin'") {
			t.Errorf("--key-file %s: ssh ran with %q", c.keyFile, ran)
		}
		if !strings.Contains(out.String(), "moin backups restore --app shop --server web-1 --to undo-u1") {
			t.Errorf("--key-file %s: said %q", c.keyFile, out.String())
		}
	}
}

func TestSetBucketWithoutATerminal(t *testing.T) {
	dir := t.TempDir()
	sent, runs := filepath.Join(dir, "sent"), filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\ncase \"$*\" in\n" +
		"*\\'set\\'*) read -r line; printf '%s' \"$line\" > " + sent + "; echo '{\"bucket\": \"b\", \"locked\": true}' ;;\n" +
		"*) echo 'null' ;;\nesac\n"
	os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755)
	t.Setenv("PATH", dir)
	testLaptop(t)
	var out strings.Builder
	args := []string{"set", "--server", "web-1", "--bucket", "b", "--access-key", "k", "--endpoint", "https://s3.example.com"}
	if err := backups(t.Context(), args, strings.NewReader("the-secret\n"), &out); err != nil {
		t.Fatal(err)
	}
	var got daemon.Bucket
	data, _ := os.ReadFile(sent)
	if err := json.Unmarshal(data, &got); err != nil || got.SecretKey != "the-secret" || got.Bucket != "b" || got.Endpoint != "https://s3.example.com" {
		t.Errorf("the server got %q: %v", data, err)
	}
	if ran, _ := os.ReadFile(runs); strings.Contains(string(ran), "the-secret") {
		t.Errorf("ssh ran with %q", ran)
	}
	said := out.String()
	if !strings.Contains(said, "web-1 backs up to b") || !strings.Contains(said, "moin backups set --server web-1 --new-key") || strings.Contains(said, "AGE-SECRET-KEY") {
		t.Errorf("said %q", said)
	}
	key, _ := age.GenerateHybridIdentity()
	out.Reset()
	if err := backups(t.Context(), append(args, "--public-key", key.Recipient().String()), strings.NewReader("the-secret\n"), &out); err != nil {
		t.Fatal(err)
	}
	if ran, _ := os.ReadFile(runs); !strings.Contains(string(ran), "'bucket' 'key' 'set'") {
		t.Errorf("no key was sent: ssh ran %q", ran)
	}
	if said := out.String(); !strings.Contains(said, "web-1 backs up to b") || !strings.Contains(said, "moin backups confirm --server web-1") || strings.Contains(said, "--new-key") {
		t.Errorf("with --public-key said %q", said)
	}
}

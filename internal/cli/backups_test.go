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
	"time"

	"filippo.io/age"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/protocol"
)

// encryptedCopy is body as a copy lies in the bucket: gzipped for SQLite,
// and encrypted for key.
func encryptedCopy(t *testing.T, body string, zipped bool, key *age.X25519Identity) []byte {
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

// Confirming your key opens a copy on your laptop: it passes only with
// the key the copy was made for, on a copy that is whole and a database.
func TestOpenCopy(t *testing.T) {
	yours, _ := age.GenerateX25519Identity()
	other, _ := age.GenerateX25519Identity()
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
	if err := openCopy(bytes.NewReader(sqlite), "", other); err == nil || !strings.Contains(err.Error(), "the key does not open this copy") {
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

// A check that failed still names the last copy that restored.
func TestCheckLineNamesTheProvenCopy(t *testing.T) {
	now := time.Now()
	checked := now.Add(-time.Hour)
	line := checkLine(protocol.DatabaseBackup{CheckedAt: &checked, CheckError: "the copy B did not restore: broken", CheckedCopy: "A"}, now)
	if !strings.Contains(line, "the copy B did not restore") || !strings.Contains(line, "The last copy that restored fine: A") {
		t.Errorf("line = %q", line)
	}
	line = checkLine(protocol.DatabaseBackup{CheckedAt: &checked, CheckError: "could not read the copy B"}, now)
	if !strings.Contains(line, "No copy restored fine yet") {
		t.Errorf("line = %q", line)
	}
}

// TestAddEmailAlert: the password of an email alert comes from stdin and
// goes to the server on ssh's stdin. It is never a flag, and never an
// argument of ssh, which other users of a machine can see.
func TestAddEmailAlert(t *testing.T) {
	dir := t.TempDir()
	sent, runs := filepath.Join(dir, "sent"), filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\nread -r line\nprintf '%s' \"$line\" > " + sent + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	args := []string{"prod", "email", "--to", "ada@example.com", "--smtp", "smtp.example.com:587", "--user", "alerts@example.com"}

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

// A webhook gets a secret that signs its posts. The server gets it on
// stdin, never in ssh's arguments, and the CLI shows it once.
func TestAddWebhookAlertSecret(t *testing.T) {
	dir := t.TempDir()
	sent, runs := filepath.Join(dir, "sent"), filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\nread -r line\nprintf '%s' \"$line\" > " + sent + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	var out strings.Builder
	if err := addAlert(context.Background(), []string{"prod", "webhook", "--url", "https://hooks.example.com/moin"}, strings.NewReader(""), &out); err != nil {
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

// A Redis that is only a cache is listed with its note and nothing else,
// and is no database to pick for a restore.
func TestCacheIsListedNotPicked(t *testing.T) {
	cache := databaseBackups{DatabaseBackup: protocol.DatabaseBackup{Database: "redis-cache", Kind: "redis", Note: "cache, not backed up"}}
	var out strings.Builder
	printBackup(&out, cache, time.Now())
	if got := out.String(); !strings.Contains(got, "redis-cache") || !strings.Contains(got, "cache, not backed up") || strings.Contains(got, "check") {
		t.Errorf("the cache prints as\n%s", got)
	}
	database := databaseBackups{DatabaseBackup: protocol.DatabaseBackup{Database: "postgres-db"}}
	picked, err := pickDatabase("shop", "", []databaseBackups{database, cache}, strings.NewReader(""), &out)
	if err != nil || picked.Database != "postgres-db" {
		t.Errorf("picked %q, %v", picked.Database, err)
	}
}

// TestKeyCopyFromAnOlderServer: a server before the kinds of databases
// answers "postgres", not "kind". The CLI says to update it, and does not
// read a Postgres copy as a SQLite file.
func TestKeyCopyFromAnOlderServer(t *testing.T) {
	fakeSSH(t, `{"app": "shop", "database": "postgres-db", "postgres": true, "copy": ""}`)
	_, err := keyCopy(context.Background(), "prod")
	if err == nil || !strings.Contains(err.Error(), "update prod") {
		t.Fatalf("err = %v, want one that says to update prod", err)
	}
	fakeSSH(t, `{"app": "shop", "database": "postgres-db", "kind": "postgres", "copy": ""}`)
	copy, err := keyCopy(context.Background(), "prod")
	if err != nil || copy == nil || copy.Kind != protocol.DatabasePostgres {
		t.Fatalf("copy = %+v, err = %v, want the Postgres copy", copy, err)
	}
	fakeSSH(t, `null`)
	if copy, err := keyCopy(context.Background(), "prod"); err != nil || copy != nil {
		t.Fatalf("copy = %+v, err = %v, want none", copy, err)
	}
}

// moin bucket says where the copies go: a server whose copies go only to
// moin cloud is backed up, without a bucket.
func TestPrintCopiesGo(t *testing.T) {
	checked := time.Now().Add(-3 * time.Hour)
	for _, c := range []struct {
		check     daemon.BucketCheck
		want, not string
	}{
		{daemon.BucketCheck{}, "Nothing is backed up", "go to"},
		{daemon.BucketCheck{CopiesTo: []string{cloudURL()}, Checked: &checked}, "The copies of prod go to moin cloud. It has no bucket of its own.", "Nothing is backed up"},
		{daemon.BucketCheck{Bucket: &daemon.Bucket{Bucket: "b"}, CopiesTo: []string{cloudURL()}}, "The copies also go to moin cloud.", "Nothing is backed up"},
	} {
		var out bytes.Buffer
		printCopiesGo(&out, "prod", c.check)
		if !strings.Contains(out.String(), c.want) || strings.Contains(out.String(), c.not) {
			t.Errorf("%+v:\n%s", c.check, out.String())
		}
		if c.check.Checked != nil && !strings.Contains(out.String(), "3h ago") {
			t.Errorf("no last check:\n%s", out.String())
		}
	}
}

// Outside the folder of an app, moin backups is every app; in it, that
// app, without a question to every server first.
func TestBackupsOfEveryApp(t *testing.T) {
	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\ncase \"$*\" in\n" +
		"*plain*) exit 98 ;;\n" +
		"*\\'apps\\'*) echo '{\"version\": \"v1.0.0\", \"apps\": [{\"name\": \"blog\", \"release\": 1}]}' ;;\n" +
		"*schedule*) echo '{\"every\": \"1h\", \"keep\": \"30d\"}' ;;\n" +
		"*) echo '[]' ;;\nesac\n"
	os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755)
	t.Setenv("PATH", dir)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, folder := range []string{"blog", "plain"} {
		os.Mkdir(filepath.Join(dir, folder), 0o755)
	}
	t.Chdir(filepath.Join(dir, "plain"))
	var out strings.Builder
	if err := backups(t.Context(), []string{"--server", "prod"}, &out); err != nil || !strings.Contains(out.String(), " on prod") {
		t.Errorf("outside an app: %v\n%s", err, out.String())
	}
	t.Chdir(filepath.Join(dir, "blog"))
	os.Remove(runs)
	out.Reset()
	if err := backups(t.Context(), []string{"--server", "prod"}, &out); err != nil || strings.Contains(out.String(), " on prod") || strings.Contains(readFile(t, runs), "'apps'") {
		t.Errorf("in the folder of blog: %v\n%s\nran %s", err, out.String(), readFile(t, runs))
	}
}

// A hint names where the app is the way the command ran: --server, and --from
// with --key.
func TestWhereFlags(t *testing.T) {
	flags := newFlags("backups", "backups").withServer()
	if err := flags.parse([]string{"--server", "new"}); err != nil {
		t.Fatal(err)
	}
	if got := whereFlags(flags, "prod"); got != " --server new --from prod --key" {
		t.Errorf("got %q", got)
	}
	if got := whereFlags(newFlags("backups", "backups").withServer(), ""); got != "" {
		t.Errorf("without flags: %q", got)
	}
}

// A copy another server made, restored without your key, gives the very
// command that opens it.
func TestRestoreNeedsYourKey(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	failingSSH(t, needsKeyCode)
	err := restore(t.Context(), []string{"shop", "--server", "second", "--from", "prod", "--to", "20261127T140000Z-482913", "--yes"}, strings.NewReader(""), io.Discard)
	want := "Open it with your backup key: `moin restore shop --server second --from prod --to 20261127T140000Z-482913 --key`"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v", err)
	}
}

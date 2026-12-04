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

// Confirming your key opens a copy on your laptop: it passes only with
// the key the copy was made for, on a copy that is whole and a database.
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

// A webhook gets a secret that signs its posts. The server gets it on
// stdin, never in ssh's arguments, and the CLI shows it once.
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

// A Redis that is only a cache is listed with its note and nothing else.
func TestCacheIsListedNotPicked(t *testing.T) {
	cache := databaseBackups{DatabaseBackup: protocol.DatabaseBackup{Database: "redis-cache", Kind: "redis", Note: "cache, not backed up"}}
	var out strings.Builder
	printBackup(&out, cache, time.Now())
	if got := out.String(); !strings.Contains(got, "redis-cache") || !strings.Contains(got, "cache, not backed up") || strings.Contains(got, "check") {
		t.Errorf("the cache prints as\n%s", got)
	}
}

// TestKeyCopyFromAnOlderServer: a server before the kinds of databases
// answers "postgres", not "kind". The CLI says to update it, and does not
// read a Postgres copy as a SQLite file.
func TestKeyCopyFromAnOlderServer(t *testing.T) {
	fakeSSH(t, `{"app": "shop", "database": "postgres-db", "postgres": true, "copy": ""}`)
	_, err := keyCopy(context.Background(), "prod")
	if err == nil || !strings.Contains(err.Error(), "update --server prod") {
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

// moin backups says where the copies go: a server whose copies go only to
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

// moin backups is every app on every server. --app and --server narrow
// it, and the folder you are in never does.
func TestBackupsOfEveryApp(t *testing.T) {
	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\ncase \"$*\" in\n" +
		"*\\'apps\\'*) echo '{\"version\": \"v1.0.0\", \"apps\": [{\"name\": \"blog\", \"release\": 1}, {\"name\": \"shop\", \"release\": 1}]}' ;;\n" +
		"*schedule*) echo '{\"every\": \"1h\", \"keep\": \"30d\"}' ;;\n" +
		"*\\'check\\'*) echo '{\"copies_to\": []}' ;;\n" +
		"*\\'key\\'*) echo 'null' ;;\n" +
		"*) echo '[]' ;;\nesac\n"
	os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755)
	t.Setenv("PATH", dir)
	testLaptop(t)
	os.Mkdir(filepath.Join(dir, "blog"), 0o755)
	t.Chdir(filepath.Join(dir, "blog"))
	var out strings.Builder
	if err := backups(t.Context(), []string{"--server", "prod"}, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), "blog") || !strings.Contains(out.String(), "shop") {
		t.Errorf("every app, in the folder of blog: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := backups(t.Context(), []string{"--app", "shop", "--server", "prod"}, strings.NewReader(""), &out); err != nil || strings.Contains(out.String(), "blog") || !strings.Contains(out.String(), "shop") {
		t.Errorf("--app shop: %v\n%s", err, out.String())
	}
}

// A hint names the restore as it works when it is printed: --from for
// the copies of another server.
func TestRestoreLine(t *testing.T) {
	if got := restoreLine("shop", "web-1", "prod", "<copy>"); got != "moin backups restore --app shop --server web-1 --from prod --to <copy>" {
		t.Errorf("got %q", got)
	}
	if got := restoreLine("shop", "web-1", "", "before-sql"); got != "moin backups restore --app shop --server web-1 --to before-sql" {
		t.Errorf("got %q", got)
	}
}

// A copy another server made, restored without your key and off a
// terminal, gives the very command that opens it.
func TestRestoreNeedsYourKey(t *testing.T) {
	failingSSH(t, needsKeyCode)
	err := backups(t.Context(), []string{"restore", "--app", "shop", "--server", "web-1", "--from", "prod", "--to", "20261127T140000Z-482913", "--yes"}, strings.NewReader(""), io.Discard)
	want := "Open it with your backup key: `moin backups restore --app shop --server web-1 --from prod --to 20261127T140000Z-482913 --key-file <file|->`"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v", err)
	}
}

// --key-file sends your key to the server on ssh's stdin, never as an
// argument. - reads it from stdin, and a file may hold comments.
func TestRestoreWithKeyFile(t *testing.T) {
	key, _ := age.GenerateHybridIdentity()
	dir := t.TempDir()
	sent, runs := filepath.Join(dir, "sent"), filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\nwhile IFS= read -r line; do printf '%s\\n' \"$line\" >> " + sent + "; done\necho '{\"database\": \"data/app.db\", \"to\": \"c1\", \"undo\": \"undo-u1\"}'\n"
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
		if got, _ := os.ReadFile(sent); !strings.Contains(string(got), key.String()) {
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

// moin backups restore without --to lists the newest copies and stops
// with the command to type. It never goes back to one by itself.
func TestRestoreNeedsTo(t *testing.T) {
	fakeSSH(t, `[{"database": "data/app.db", "copies": [{"id": "20261126T140000Z-1", "at": "2026-11-26T14:00:00Z"}, {"id": "20261127T140000Z-2", "at": "2026-11-27T14:00:00Z"}]}]`)
	err := backups(t.Context(), []string{"restore", "--app", "shop", "--server", "web-1", "--yes"}, strings.NewReader(""), io.Discard)
	want := "moin backups restore needs --to. Type: `moin backups restore --app shop --server web-1 --yes --to <copy>`. The newest copies of shop on web-1:\n  20261127T140000Z-2  bucket  data/app.db"
	if err == nil || !strings.Contains(err.Error(), want) || strings.Index(err.Error(), "20261127T140000Z-2") > strings.Index(err.Error(), "20261126T140000Z-1") {
		t.Errorf("err = %v", err)
	}
	// An empty --to, like --to "$COPY" with nothing in it, is named once.
	err = backups(t.Context(), []string{"restore", "--app", "shop", "--server", "web-1", "--to", ""}, strings.NewReader(""), io.Discard)
	if err == nil || strings.Count(err.Error(), "--to") != 2 {
		t.Errorf("an empty --to: %v", err)
	}
	// --db lists the copies of that database only. --from names the
	// server that made them.
	fakeSSH(t, `[{"database": "data/app.db", "copies": [{"id": "20261127T140000Z-2", "at": "2026-11-27T14:00:00Z"}]}, {"database": "data/jobs.db", "copies": [{"id": "20261126T140000Z-3", "at": "2026-11-26T14:00:00Z"}]}]`)
	err = backups(t.Context(), []string{"restore", "--app", "shop", "--server", "web-1", "--db", "data/jobs.db", "--from", "prod"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "The newest copies of shop that prod made:") || !strings.Contains(err.Error(), "20261126T140000Z-3") || strings.Contains(err.Error(), "20261127T140000Z-2") {
		t.Errorf("--db and --from: %v", err)
	}
	err = backups(t.Context(), []string{"restore", "--app", "shop", "--server", "web-1", "--db", "data/typo.db"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "shop has no database data/typo.db") {
		t.Errorf("a --db the app does not have: %v", err)
	}
	fakeSSH(t, `[{"database": "data/app.db", "copies": []}]`)
	err = backups(t.Context(), []string{"restore", "--app", "shop", "--server", "web-1"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "has no copy yet. Take one: `moin backups add --app shop --server web-1`") {
		t.Errorf("no copy yet: %v", err)
	}
}

// The old words stop and print the new form, with placeholders only.
// They never act: no server is asked.
func TestOldBackupWordsStop(t *testing.T) {
	runs := fakeSSH(t, `[]`)
	for args, want := range map[string]string{
		"backup --app shop --server web-1":                        "moin backup does not exist. A copy now: `moin backups add --app <app> --server <server>`",
		"backup download --app shop --server web-1 --to c1":       "moin backup download does not exist. Download a copy: `moin backups download --app <app> --server <server> --copy <copy>`",
		"backup --app shop download":                              "moin backup download does not exist",
		"restore --app shop --server web-1 --to c1 --key":         "moin restore does not exist. Go back to a copy: `moin backups restore --app <app> --server <server> --to <copy>`",
		"backups --app shop --server web-1 --every 1h":            "moin backups only shows now. Set the schedule: `moin backups set --app <app> --server <server> --every <1h> --keep <7d>`",
		"backups --server web-1 --every 1d":                       "a server has no schedule of its own any more: each app has its own. Set one: `moin backups set --app <app> --server <server> --every <1h> --keep <7d>`",
		"backups --keep=30d --app shop":                           "moin backups only shows now",
		"backups download --app shop --server web-1 --to c1":      "--to does not exist for moin backups download",
		"backups restore --app shop --server web-1 --to c1 --key": "--key does not exist for moin backups restore",
	} {
		err := run(t.Context(), strings.Fields(args), strings.NewReader(""), io.Discard)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("moin %s: %v, want %q", args, err, want)
		}
	}
	if ran, _ := os.ReadFile(runs); len(ran) > 0 {
		t.Errorf("an old word reached a server: %q", ran)
	}
}

// The old bucket words stop and print the new form, with placeholders
// only. They never act: no server is asked.
func TestOldBucketWordsStop(t *testing.T) {
	runs := fakeSSH(t, `{}`)
	for args, want := range map[string]string{
		"bucket --server web-1":                                "moin bucket does not exist. Where the copies go: `moin backups --server <server>`",
		"bucket set --server web-1 --bucket b --access-key k":  "moin bucket set does not exist. Set the bucket: `moin backups set --server <server> --bucket <name>`",
		"bucket key --server web-1":                            "moin bucket key does not exist. A new backup key: `moin backups set --server <server> --new-key`",
		"bucket --server web-1 key --public age1x":             "Or one you have: `moin backups set --server <server> --public-key <age1pq1…>`",
		"bucket confirm --server web-1":                        "moin bucket confirm does not exist. Confirm your backup key: `moin backups confirm --server <server>`",
		"backups set --server web-1 --bucket b --every 1h":     "changes one thing at a time",
		"backups set --server web-1 --new-key --public-key a":  "changes one thing at a time",
		"backups set --server web-1 --bucket b --new-key":      "Only --public-key may come with --bucket",
		"backups set --server web-1 --bucket b --public-key x": "--public-key is not the public half of a post-quantum backup key",
		"backups set --app shop --server web-1 --bucket b":     "the bucket and the backup key are the server's, not an app's",
		"backups set --server web-1":                           "moin backups set needs what to set",
		"backups set --server web-1 --public-key not-a-key":    "--public-key is not the public half of a post-quantum backup key",
		"backups set --server web-1 --new-key":                 "a new backup key is shown only on a terminal. Or give one you have: `moin backups set --server web-1 --public-key <age1pq1…>`",
		"backups confirm web-1":                                "moin backups confirm takes no word. The server is --server web-1",
	} {
		err := run(t.Context(), strings.Fields(args), strings.NewReader(""), io.Discard)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("moin %s: %v, want %q", args, err, want)
		}
		if strings.Contains(err.Error(), "not-a-key") {
			t.Errorf("moin %s printed what was typed: %v", args, err)
		}
	}
	if ran, _ := os.ReadFile(runs); len(ran) > 0 {
		t.Errorf("a stop reached a server: %q", ran)
	}
}

// moin backups set --server --bucket off a terminal reads the secret key
// from stdin and sends it to the server on ssh's stdin, never as an
// argument. A server without a backup key of yours gets none printed:
// moin says how to make one.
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
	// With --public-key, a script sets the bucket and your key at once.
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

// --public-key gives the server a key you have. Off a terminal it says
// to confirm it, and a server that has a key needs --yes first.
func TestSetPublicKey(t *testing.T) {
	key, _ := age.GenerateHybridIdentity()
	public := key.Recipient().String()
	runs := fakeSSH(t, `null`)
	var out strings.Builder
	if err := backups(t.Context(), []string{"set", "--server", "web-1", "--public-key", public}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if ran, _ := os.ReadFile(runs); !strings.Contains(string(ran), "'bucket' 'key' 'set'") {
		t.Errorf("ssh ran %q", ran)
	}
	if !strings.Contains(out.String(), "moin backups confirm --server web-1") {
		t.Errorf("said %q", out.String())
	}
	fakeSSH(t, `{"public": "`+public+`"}`)
	err := backups(t.Context(), []string{"set", "--server", "web-1", "--public-key", public}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "add --yes") {
		t.Errorf("a server with a key, without --yes: %v", err)
	}
}

// moin backups shows on top where the copies of each server go, and
// whether your backup key is confirmed. --json has both, never a secret.
func TestBackupsShowsWhereCopiesGo(t *testing.T) {
	dir := t.TempDir()
	fake := "#!/bin/sh\ncase \"$*\" in\n" +
		"*\\'apps\\'*) echo '{\"version\": \"v1.0.0\", \"apps\": [{\"name\": \"shop\", \"release\": 1}]}' ;;\n" +
		"*\\'check\\'*) echo '{\"bucket\": \"b\", \"access_key\": \"k\", \"locked\": true, \"copies_to\": []}' ;;\n" +
		"*\\'key\\'*) echo '{\"public\": \"age1pq1abc\", \"confirmed\": false}' ;;\n" +
		"*schedule*) echo '{\"app\": \"shop\", \"every\": \"1h\", \"keep\": \"7d\"}' ;;\n" +
		"*\\'backups\\'*) echo '[{\"database\": \"data/app.db\"}]' ;;\n" +
		"*) echo '[]' ;;\nesac\n"
	os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755)
	t.Setenv("PATH", dir)
	testLaptop(t)
	var out strings.Builder
	if err := backups(t.Context(), []string{"--server", "prod"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	said := out.String()
	for _, want := range []string{"prod", "Locked", "You did not confirm your backup key yet: age1pq1abc", "moin backups confirm --server prod", "shop", "A copy every 1h, each kept 7d."} {
		if !strings.Contains(said, want) {
			t.Errorf("no %q in\n%s", want, said)
		}
	}
	out.Reset()
	if err := backups(t.Context(), []string{"--server", "prod", "--json"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	var list struct {
		Servers []serverBackups `json:"servers"`
		Apps    []appBackup     `json:"apps"`
	}
	if err := json.Unmarshal([]byte(out.String()), &list); err != nil || len(list.Servers) != 1 || list.Servers[0].Bucket == nil || !list.Servers[0].Bucket.Locked || list.Servers[0].BackupKey.Public != "age1pq1abc" || len(list.Apps) != 1 {
		t.Errorf("--json = %s, %v", out.String(), err)
	}
}

// A server that cannot say where its copies go, like one with a typo in
// its config, still shows the copies of its apps, and the error on
// stderr. With nothing at all to show, moin backups fails.
func TestBackupsShowsCopiesWithoutWhereCopiesGo(t *testing.T) {
	dir := t.TempDir()
	apps := filepath.Join(dir, "apps")
	os.WriteFile(apps, []byte(`{"version": "v1.0.0", "apps": [{"name": "shop", "release": 1}]}`), 0o600)
	fake := "#!/bin/sh\ncase \"$*\" in\n" +
		"*\\'apps\\'*) cat " + apps + " ;;\n" +
		"*schedule*) echo 'the config has a mistake' >&2; exit 1 ;;\n" +
		"*\\'check\\'*) echo 'the config has a mistake' >&2; exit 1 ;;\n" +
		"*\\'backups\\'*) echo '[{\"database\": \"data/app.db\", \"copies\": [{\"id\": \"20261127T140000Z-2\", \"at\": \"2026-11-27T14:00:00Z\"}]}]' ;;\n" +
		"*) echo '[]' ;;\nesac\n"
	os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755)
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	testLaptop(t)
	var out strings.Builder
	if err := backups(t.Context(), []string{"--app", "shop", "--server", "prod"}, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), "20261127T140000Z-2") {
		t.Errorf("the copies with a typo in the config: %v\n%s", err, out.String())
	}
	os.WriteFile(apps, []byte(`{"version": "v1.0.0", "apps": []}`), 0o600)
	out.Reset()
	if err := backups(t.Context(), []string{"--server", "prod", "--json"}, strings.NewReader(""), &out); err == nil || out.Len() > 0 {
		t.Errorf("nothing to show: err = %v, printed %q", err, out.String())
	}
}

// --bucket with --public-key on a server that has a key asks first, before
// anything changes: without --yes and a terminal, the bucket stays too.
func TestSetBucketAsksBeforeAnotherKey(t *testing.T) {
	key, _ := age.GenerateHybridIdentity()
	runs := fakeSSH(t, `{"public": "`+key.Recipient().String()+`"}`)
	other, _ := age.GenerateHybridIdentity()
	args := []string{"set", "--server", "web-1", "--bucket", "b", "--access-key", "k", "--public-key", other.Recipient().String()}
	err := backups(t.Context(), args, strings.NewReader("the-secret\n"), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "add --yes") {
		t.Errorf("err = %v", err)
	}
	if ran, _ := os.ReadFile(runs); strings.Contains(string(ran), "'bucket' 'set'") {
		t.Errorf("the bucket changed before the question: %q", ran)
	}
}

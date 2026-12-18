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

func TestCacheIsListedNotPicked(t *testing.T) {
	cache := databaseBackups{DatabaseBackup: protocol.DatabaseBackup{Database: "redis-cache", Kind: "redis", Note: "cache, not backed up"}}
	var out strings.Builder
	printBackup(&out, cache, time.Now())
	if got := out.String(); !strings.Contains(got, "redis-cache") || !strings.Contains(got, "cache, not backed up") || strings.Contains(got, "check") {
		t.Errorf("the cache prints as\n%s", got)
	}
}

func TestPrintBackupShowsChecks(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	checked := now.Add(-3 * time.Hour)
	db := databaseBackups{
		DatabaseBackup: protocol.DatabaseBackup{
			Database:    "/data/app.db",
			CheckedAt:   &checked,
			CheckedCopy: "20261214T060000Z-730551",
			Checks: []protocol.Check{
				{At: checked, Copy: "20261214T060000Z-730551"},
				{At: now.Add(-24 * time.Hour), Copy: "20261213T060000Z-118204", Error: "did not restore: corrupt"},
			},
		},
		Copies: []storedCopy{
			{ID: "20261214T060000Z-730551", Where: inBucket, At: checked, Size: 1024},
		},
	}
	var out strings.Builder
	printBackup(&out, db, now)
	got := out.String()
	for _, want := range []string{"CHECKED", "COPY", "RESULT", "3h ago", "20261214T060000Z-730551", "restored", "24h ago", "20261213T060000Z-118204", "did not restore: corrupt"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}

	db.Checks = nil
	out.Reset()
	printBackup(&out, db, now)
	if strings.Contains(out.String(), "CHECKED") {
		t.Errorf("empty checks still printed table:\n%s", out.String())
	}
}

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

func TestAskBackupKey(t *testing.T) {
	old, _ := age.GenerateX25519Identity()
	if _, err := askBackupKey(t.Context(), strings.NewReader(old.String()+"\n"), ""); err == nil || err.Error() != "that is your old key. moin needs the new one, it starts with AGE-SECRET-KEY-PQ-1" {
		t.Errorf("an old key: %v", err)
	}
	if _, err := askBackupKey(t.Context(), strings.NewReader("hunter2\n"), ""); err == nil || err.Error() != "that is not a backup key: one starts with AGE-SECRET-KEY-PQ-1" {
		t.Errorf("no key: %v", err)
	}
	key, _ := age.GenerateHybridIdentity()
	if got, err := askBackupKey(t.Context(), strings.NewReader(key.String()+"\n"), ""); err != nil || got.String() != key.String() {
		t.Errorf("your key: %v", err)
	}
}

func TestConfirmBackupKeySaysEveryCopy(t *testing.T) {
	testLaptop(t)
	key, _ := age.GenerateHybridIdentity()
	dir := t.TempDir()
	copy := filepath.Join(dir, "copy")
	if err := os.WriteFile(copy, encryptedCopy(t, sqliteStart+"rows", true, key), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := "#!/bin/sh\ncase \"$*\" in\n" +
		"*send*) /bin/cat " + copy + " ;;\n" +
		"*\\'copy\\'*) echo '{\"app\": \"shop\", \"database\": \"/app/data/shop.db\", \"kind\": \"\", \"copy\": \"\"}' ;;\n" +
		"*\\'confirm\\'*) ;;\n" +
		"*) echo '{\"public\": \"" + key.Recipient().String() + "\"}' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	var out strings.Builder
	if err := confirmBackupKey(t.Context(), "web-1", "", strings.NewReader(key.String()+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	if said := out.String(); !strings.Contains(said, "Your key opens every copy of web-1") || strings.Contains(said, "shop.db") {
		t.Errorf("said %q", said)
	}
}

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

func TestRestoreLine(t *testing.T) {
	if got := restoreLine("shop", "web-1", "prod", "<copy>"); got != "moin backups restore --app shop --server web-1 --from prod --to <copy>" {
		t.Errorf("got %q", got)
	}
	if got := restoreLine("shop", "web-1", "", "before-sql"); got != "moin backups restore --app shop --server web-1 --to before-sql" {
		t.Errorf("got %q", got)
	}
}

func TestRestoreNeedsYourKey(t *testing.T) {
	failingSSH(t, needsKeyCode)
	err := backups(t.Context(), []string{"restore", "--app", "shop", "--server", "web-1", "--from", "prod", "--to", "20261127T140000Z-482913", "--yes"}, strings.NewReader(""), io.Discard)
	want := "Open it with your backup key: `moin backups restore --app shop --server web-1 --from prod --to 20261127T140000Z-482913 --key-file <file|->`"
	if err == nil || !strings.HasPrefix(err.Error(), "the server's key does not open this copy. ") || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "`age -d -i <old key file> <copy>`") {
		t.Errorf("err = %v", err)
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

func TestRestoreNeedsTo(t *testing.T) {
	fakeSSH(t, `[{"database": "data/app.db", "copies": [{"id": "20261126T140000Z-1", "at": "2026-11-26T14:00:00Z"}, {"id": "20261127T140000Z-2", "at": "2026-11-27T14:00:00Z"}]}]`)
	err := backups(t.Context(), []string{"restore", "--app", "shop", "--server", "web-1", "--yes"}, strings.NewReader(""), io.Discard)
	want := "moin backups restore needs --to. Type: `moin backups restore --app shop --server web-1 --yes --to <copy>`. The newest copies of shop on web-1:\n  20261127T140000Z-2  bucket  data/app.db"
	if err == nil || !strings.Contains(err.Error(), want) || strings.Index(err.Error(), "20261127T140000Z-2") > strings.Index(err.Error(), "20261126T140000Z-1") {
		t.Errorf("err = %v", err)
	}
	err = backups(t.Context(), []string{"restore", "--app", "shop", "--server", "web-1", "--to", ""}, strings.NewReader(""), io.Discard)
	if err == nil || strings.Count(err.Error(), "--to") != 2 {
		t.Errorf("an empty --to: %v", err)
	}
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

func TestBackupsSetStops(t *testing.T) {
	runs := fakeSSH(t, `{}`)
	for args, want := range map[string]string{
		"backups set --server web-1 --bucket b --every 1h":     "changes one thing at a time",
		"backups set --server web-1 --new-key --public-key a":  "changes one thing at a time",
		"backups set --server web-1 --bucket b --new-key":      "Only --public-key may come with --bucket",
		"backups set --server web-1 --bucket b --public-key x": "--public-key is not the public half of a post-quantum backup key",
		"backups set --app shop --server web-1 --bucket b":     "the bucket and the backup key are the server's, not an app's",
		"backups set --server web-1":                           "moin backups set needs what to set",
		"backups set --server web-1 --public-key not-a-key":    "--public-key is not the public half of a post-quantum backup key",
		"backups set --server web-1 --new-key":                 "a new backup key is shown only on a terminal. Or give one you have: `moin backups set --server web-1 --public-key <age1pq1…>`",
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

func TestBackupsShowsWhereCopiesGo(t *testing.T) {
	dir := t.TempDir()
	fake := "#!/bin/sh\ncase \"$*\" in\n" +
		"*\\'apps\\'*) echo '{\"version\": \"v1.0.0\", \"apps\": [{\"name\": \"shop\", \"release\": 1}]}' ;;\n" +
		"*\\'check\\'*) echo '{\"bucket\": \"b\", \"access_key\": \"k\", \"locked\": true, \"copies_to\": []}' ;;\n" +
		"*\\'key\\'*) echo '{\"public\": \"age1abc\", \"confirmed\": false}' ;;\n" +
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
	for _, want := range []string{"prod", "Locked", "You did not confirm your backup key yet: age1abc", "moin backups confirm --server prod", "shop", "A copy every 1h, each kept 7d."} {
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
	if err := json.Unmarshal([]byte(out.String()), &list); err != nil || len(list.Servers) != 1 || list.Servers[0].Bucket == nil || !list.Servers[0].Bucket.Locked || list.Servers[0].BackupKey.Public != "age1abc" || len(list.Apps) != 1 {
		t.Errorf("--json = %s, %v", out.String(), err)
	}
}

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

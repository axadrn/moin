package cli

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/axadrn/moin/internal/daemon"
)

func encryptedBackup(t *testing.T, body string, zipped bool, key *age.HybridIdentity) []byte {
	t.Helper()
	var backup bytes.Buffer
	encrypted, err := age.Encrypt(&backup, key.Recipient())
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
	return backup.Bytes()
}

func TestOpenBackup(t *testing.T) {
	yours, _ := age.GenerateHybridIdentity()
	other, _ := age.GenerateHybridIdentity()
	rows := strings.Repeat("rows ", 20000)
	sqlite := encryptedBackup(t, sqliteStart+rows, true, yours)
	postgres := encryptedBackup(t, postgresStart+rows, false, yours)
	if err := openBackup(bytes.NewReader(sqlite), "", yours); err != nil {
		t.Errorf("a SQLite backup: %v", err)
	}
	if err := openBackup(bytes.NewReader(postgres), "postgres", yours); err != nil {
		t.Errorf("a Postgres backup: %v", err)
	}
	for _, start := range []string{"-- MySQL dump 10.13\n", "/*M!999999\\- enable the sandbox mode */\n"} {
		if err := openBackup(bytes.NewReader(encryptedBackup(t, start+rows, true, yours)), "mysql", yours); err != nil {
			t.Errorf("a MySQL backup that starts %q: %v", start, err)
		}
	}
	if err := openBackup(bytes.NewReader(encryptedBackup(t, "\x6d\xe2\x99\x81"+rows, true, yours)), "mongo", yours); err != nil {
		t.Errorf("a MongoDB backup: %v", err)
	}
	if err := openBackup(bytes.NewReader(encryptedBackup(t, "PK\x03\x04"+rows, false, yours)), "clickhouse", yours); err != nil {
		t.Errorf("a ClickHouse backup: %v", err)
	}
	if err := openBackup(bytes.NewReader(encryptedBackup(t, "short", true, yours)), "mongo", yours); err == nil {
		t.Error("a few bytes that are no database passed")
	}
	if err := openBackup(bytes.NewReader(encryptedBackup(t, "an error page that is long enough", true, yours)), "mysql", yours); err == nil {
		t.Error("gzipped text that is no database passed")
	}
	if err := openBackup(bytes.NewReader(sqlite), "", other); err == nil || !strings.Contains(err.Error(), "this key does not open the backup") {
		t.Errorf("another key: %v", err)
	}
	if err := openBackup(bytes.NewReader(sqlite[:len(sqlite)/2]), "", yours); err == nil {
		t.Error("half a backup passed")
	}
	if err := openBackup(bytes.NewReader(postgres[:len(postgres)-1]), "postgres", yours); err == nil {
		t.Error("a backup cut short by one byte passed")
	}
	if err := openBackup(bytes.NewReader(encryptedBackup(t, "an error page", false, yours)), "postgres", yours); err == nil {
		t.Error("something that is no database passed")
	}
}

func TestRestoreWithKeyFile(t *testing.T) {
	key, _ := age.GenerateHybridIdentity()
	dir := t.TempDir()
	sent, runs := filepath.Join(dir, "sent"), filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\nread -r line\nprintf '%s' \"$line\" > " + sent + "\necho '{\"database\": \"data/app.db\", \"to\": \"c1\", \"undo\": \"undo-u1\"}'\n"
	os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755)
	t.Setenv("PATH", dir)
	testComputer(t)
	file := filepath.Join(dir, "key.txt")
	os.WriteFile(file, []byte("# created: 2026-12-01\n# public key: "+key.Recipient().String()+"\n"+key.String()+"\n"), 0o600)
	for _, c := range []struct {
		keyFile string
		stdin   string
	}{{file, ""}, {"-", key.String() + "\n"}} {
		args := []string{"restore", "--app", "shop", "--server", "web-1", "--from", "prod", "--to", "c1", "--key-file", c.keyFile, "--yes"}
		if err := run(t.Context(), append([]string{"backup"}, args...), strings.NewReader(c.stdin), io.Discard); err != nil {
			t.Fatalf("--key-file %s: %v", c.keyFile, err)
		}
		if got, _ := os.ReadFile(sent); strings.TrimSpace(string(got)) != key.String() {
			t.Errorf("--key-file %s: the server got %q", c.keyFile, got)
		}
		if ran, _ := os.ReadFile(runs); strings.Contains(string(ran), key.String()) || !strings.Contains(string(ran), "'--key-stdin'") {
			t.Errorf("--key-file %s: ssh ran with %q", c.keyFile, ran)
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
	testComputer(t)
	var out strings.Builder
	args := []string{"set", "--server", "web-1", "--bucket", "b", "--access-key", "k", "--endpoint", "https://s3.example.com"}
	if err := run(t.Context(), append([]string{"backup"}, args...), strings.NewReader("the-secret\n"), &out); err != nil {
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
	if strings.Contains(out.String(), "AGE-SECRET-KEY") {
		t.Errorf("said %q", out.String())
	}
	key, _ := age.GenerateHybridIdentity()
	out.Reset()
	if err := run(t.Context(), append([]string{"backup"}, append(args, "--public-key", key.Recipient().String())...), strings.NewReader("the-secret\n"), &out); err != nil {
		t.Fatal(err)
	}
	if ran, _ := os.ReadFile(runs); !strings.Contains(string(ran), "'bucket' 'key' 'set'") {
		t.Errorf("no key was sent: ssh ran %q", ran)
	}
}

func TestShortKeyAndDownloadName(t *testing.T) {
	for _, s := range []string{"", "short", strings.Repeat("a", 35)} {
		if got := shortKey(s); got != s {
			t.Errorf("shortKey(%q) = %q, want unchanged", s, got)
		}
	}
	long := strings.Repeat("a", 20) + "XXXX" + strings.Repeat("z", 12)
	if got := shortKey(long); got != strings.Repeat("a", 20)+"…"+strings.Repeat("z", 12) {
		t.Errorf("shortKey(long) = %q", got)
	}

	if _, err := downloadName("shop", "data/app.db", false, "../../evil", ""); err == nil {
		t.Error("expected traversal backup ID to be rejected")
	}
	got, err := downloadName("shop", "data/app.db", true, "20261223T120000Z-123456", "")
	if err != nil {
		t.Fatalf("valid downloadName failed: %v", err)
	}
	if got != "shop-app-20261223T120000Z-123456.db" {
		t.Errorf("downloadName = %q", got)
	}
}

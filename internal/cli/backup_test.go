package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/protocol"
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
	files := encryptedTarBackup(t, yours, true)
	if err := openBackup(bytes.NewReader(files), protocol.DatabaseFiles, yours); err != nil {
		t.Errorf("a files backup: %v", err)
	}
	if err := openBackup(bytes.NewReader(files), protocol.DatabaseFiles, other); err == nil || !strings.Contains(err.Error(), "this key does not open the backup") {
		t.Errorf("files backup with another key: %v", err)
	}
	if err := openBackup(bytes.NewReader(files[:len(files)-1]), protocol.DatabaseFiles, yours); err == nil {
		t.Error("truncated files backup passed")
	}
	if err := openBackup(bytes.NewReader(encryptedBackup(t, "not a tar archive at all", true, yours)), protocol.DatabaseFiles, yours); err == nil {
		t.Error("non-tar gzipped files backup passed")
	}
	if err := openBackup(bytes.NewReader(encryptedTarBackup(t, yours, false)), protocol.DatabaseFiles, yours); err == nil {
		t.Error("empty tar files backup passed")
	}
}

func encryptedTarBackup(t *testing.T, key *age.HybridIdentity, withEntry bool) []byte {
	t.Helper()
	var backup bytes.Buffer
	encrypted, err := age.Encrypt(&backup, key.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(encrypted)
	tw := tar.NewWriter(gz)
	if withEntry {
		body := strings.Repeat("file-data ", 500)
		hdr := &tar.Header{Name: "bind/data/a.txt", Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := encrypted.Close(); err != nil {
		t.Fatal(err)
	}
	return backup.Bytes()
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
	gotFiles, err := downloadName("shop", protocol.DatabaseFiles, true, "20261223T120000Z-123456", protocol.DatabaseFiles)
	if err != nil || gotFiles != "shop-files-20261223T120000Z-123456.tar.gz" {
		t.Errorf("downloadName(files) = %q, %v", gotFiles, err)
	}
}

func TestBackupsFilesAndPrintAppBackups(t *testing.T) {
	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\ncase \"$*\" in\n" +
		"*\\'on\\'*) echo '{\"app\": \"shop\", \"every\": \"1h\", \"keep\": \"7d\", \"files\": true}' ;;\n" +
		"*\\'off\\'*) echo '{\"app\": \"shop\", \"every\": \"1h\", \"keep\": \"7d\", \"files\": false}' ;;\n" +
		"esac\n"
	os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755)
	t.Setenv("PATH", dir)
	testComputer(t)

	var out strings.Builder
	if err := run(t.Context(), []string{"backup", "files", "on", "--app", "shop", "--server", "web-1"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("backup files on: %v", err)
	}
	if !strings.Contains(out.String(), "backed up every 1h") {
		t.Errorf("on output = %q", out.String())
	}
	out.Reset()
	if err := run(t.Context(), []string{"backup", "files", "off", "--app", "shop", "--server", "web-1"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("backup files off: %v", err)
	}
	if !strings.Contains(out.String(), "no longer backed up") {
		t.Errorf("off output = %q", out.String())
	}
	ran, _ := os.ReadFile(runs)
	if !strings.Contains(string(ran), "'schedule' '--files' 'on' 'shop'") || !strings.Contains(string(ran), "'schedule' '--files' 'off' 'shop'") {
		t.Errorf("ssh ran with %q", ran)
	}
	if err := run(t.Context(), []string{"backup", "files", "maybe", "--app", "shop", "--server", "web-1"}, strings.NewReader(""), io.Discard); err == nil {
		t.Error("expected invalid argument to fail")
	}

	out.Reset()
	printAppBackups(&out, appBackup{
		App:       "shop",
		Schedule:  daemon.BackupSchedule{Every: "1h", Keep: "7d", Files: true},
		Databases: []databaseBackups{{DatabaseBackup: protocol.DatabaseBackup{Database: protocol.DatabaseFiles, Kind: protocol.DatabaseFiles}}},
	})
	if !strings.Contains(out.String(), "App files and volumes: on.") {
		t.Errorf("printAppBackups(on) = %q", out.String())
	}
	out.Reset()
	printAppBackups(&out, appBackup{
		App:      "shop",
		Schedule: daemon.BackupSchedule{Every: "1h", Keep: "7d", Files: false},
	})
	if !strings.Contains(out.String(), "App files and volumes: off.") {
		t.Errorf("printAppBackups(off) = %q", out.String())
	}
}

func TestCheckLine(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	checkedAt := now.Add(-3 * time.Hour)

	if got := checkLine(protocol.DatabaseBackup{}, now); !strings.Contains(got, "No check yet.") {
		t.Errorf("unchecked = %q", got)
	}
	if got := checkLine(protocol.DatabaseBackup{CheckedAt: &checkedAt}, now); !strings.Contains(got, "Checked 3h ago. It restored and read fine.") {
		t.Errorf("checked ok = %q", got)
	}
	if got := checkLine(protocol.DatabaseBackup{CheckedAt: &checkedAt, CheckError: "bad hash"}, now); !strings.Contains(got, "Checked 3h ago: bad hash. No backup restored fine yet") {
		t.Errorf("checked error = %q", got)
	}
	if got := checkLine(protocol.DatabaseBackup{CheckedAt: &checkedAt, CheckError: "bad hash", CheckedBackup: "b1"}, now); !strings.Contains(got, "Checked 3h ago: bad hash. The last backup that restored fine: b1") {
		t.Errorf("checked error with prior ok = %q", got)
	}
}

func TestRotateBucketKeysPreservesSavedSettings(t *testing.T) {
	dir := t.TempDir()
	sent, runs := filepath.Join(dir, "sent"), filepath.Join(dir, "runs")
	existing := `{"bucket":"my-backups","endpoint":"https://s3.eu.example.com","region":"eu-central-1","path":"prod","access_key":"old-key","locked":true}`
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\ncase \"$*\" in\n" +
		"*\\'bucket\\'\\ \\'set\\'*) read -r line; printf '%s' \"$line\" > " + sent + "; echo '{\"bucket\": \"my-backups\", \"locked\": true}' ;;\n" +
		"*\\'bucket\\'\\ \\'key\\'*) echo '{\"public\":\"age1pq1test\",\"confirmed\":true}' ;;\n" +
		"*\\'bucket\\'*) printf '%s\\n' '" + existing + "' ;;\n" +
		"*) echo 'null' ;;\nesac\n"
	os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755)
	t.Setenv("PATH", dir)
	testComputer(t)

	var out strings.Builder
	args := []string{"backup", "set", "--server", "web-1", "--bucket", "my-backups", "--access-key", "new-key"}
	if err := run(t.Context(), args, strings.NewReader("new-secret\n"), &out); err != nil {
		t.Fatal(err)
	}
	var got daemon.Bucket
	data, _ := os.ReadFile(sent)
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal sent bucket %q: %v", data, err)
	}
	if got.Bucket != "my-backups" || got.Endpoint != "https://s3.eu.example.com" || got.Region != "eu-central-1" || got.Path != "prod" || got.AccessKey != "new-key" || got.SecretKey != "new-secret" {
		t.Fatalf("rotated bucket = %+v, want saved endpoint/region/path preserved", got)
	}

	args = []string{"backup", "set", "--server", "web-1", "--bucket", "my-backups", "--access-key", "new-key", "--path", "", "--endpoint", ""}
	if err := run(t.Context(), args, strings.NewReader("new-secret\n"), &out); err != nil {
		t.Fatal(err)
	}
	got = daemon.Bucket{}
	data, _ = os.ReadFile(sent)
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal cleared bucket %q: %v", data, err)
	}
	if got.Bucket != "my-backups" || got.Endpoint != "" || got.Path != "" || got.Region != "eu-central-1" {
		t.Fatalf("explicitly cleared bucket = %+v, want empty endpoint/path and preserved region", got)
	}

	args = []string{"backup", "set", "--server", "web-1", "--bucket", "my-backups", "--access-key", "new-key", "--region", ""}
	if err := run(t.Context(), args, strings.NewReader("new-secret\n"), &out); err != nil {
		t.Fatal(err)
	}
	got = daemon.Bucket{}
	data, _ = os.ReadFile(sent)
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal cleared region bucket %q: %v", data, err)
	}
	if got.Bucket != "my-backups" || got.Endpoint != "https://s3.eu.example.com" || got.Path != "prod" || got.Region != "" {
		t.Fatalf("explicitly cleared region = %+v, want empty region and preserved endpoint/path", got)
	}

	args = []string{"backup", "set", "--server", "web-1", "--bucket", "other-bucket", "--access-key", "other-key"}
	if err := run(t.Context(), args, strings.NewReader("other-secret\n"), &out); err != nil {
		t.Fatal(err)
	}
	got = daemon.Bucket{}
	data, _ = os.ReadFile(sent)
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal sent other bucket %q: %v", data, err)
	}
	if got.Bucket != "other-bucket" || got.Endpoint != "" || got.Region != "" || got.Path != "" {
		t.Fatalf("different bucket inherited old settings: %+v", got)
	}
}

func TestReadLineRejectsOversizedInput(t *testing.T) {
	got, err := readLine(strings.NewReader("  my-secret \nsecond-line\n"))
	if err != nil || got != "my-secret" {
		t.Fatalf("readLine(short) = (%q, %v), want (my-secret, nil)", got, err)
	}
	exact := strings.Repeat("a", 64<<10-1)
	got, err = readLine(strings.NewReader(exact + "\n"))
	if err != nil || got != exact {
		t.Fatalf("readLine(64KB) len=%d err=%v, want len=%d", len(got), err, len(exact))
	}
	oversized := strings.Repeat("a", 64<<10+1) + "\n"
	if got, err := readLine(strings.NewReader(oversized)); err == nil {
		t.Fatalf("readLine(oversized) returned len=%d, want error", len(got))
	}
}

func TestDownloadBackupIgnoresPredictablePartSymlink(t *testing.T) {
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	payload := sqliteStart + "safe-backup-content"
	cipher := encryptedBackup(t, payload, true, key)

	catPath, err := exec.LookPath("cat")
	if err != nil {
		t.Skip("no cat")
	}
	dir := t.TempDir()
	cipherFile := filepath.Join(dir, "cipher.age")
	if err := os.WriteFile(cipherFile, cipher, 0o600); err != nil {
		t.Fatal(err)
	}
	fake := "#!/bin/sh\n" + catPath + " " + cipherFile + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	testComputer(t)

	dest := filepath.Join(dir, "shop.db")
	decoy := filepath.Join(dir, "decoy.txt")
	if err := os.WriteFile(decoy, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(decoy, dest+".part"); err != nil {
		t.Fatal(err)
	}

	size, err := downloadBackup(t.Context(), "web-1", "shop", "data/app.db", "20261225T120000Z-123456", "", key, dest, io.Discard)
	if err != nil {
		t.Fatalf("downloadBackup: %v", err)
	}
	if size != int64(len(payload)) {
		t.Fatalf("size = %d, want %d", size, len(payload))
	}
	gotDest, err := os.ReadFile(dest)
	if err != nil || string(gotDest) != payload {
		t.Fatalf("dest = %q, %v", gotDest, err)
	}
	gotDecoy, err := os.ReadFile(decoy)
	if err != nil || string(gotDecoy) != "untouched" {
		t.Fatalf("decoy was modified via .part symlink: %q, %v", gotDecoy, err)
	}
}

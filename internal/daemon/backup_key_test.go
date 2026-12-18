package daemon

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/axadrn/moin/protocol"
)

func TestEncryptForTheServerAndForYou(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	yours, _ := age.GenerateHybridIdentity()
	stranger, _ := age.GenerateHybridIdentity()
	b := newBackups(newApps(t.TempDir()))
	b.configure(Config{Name: "prod", BackupKey: &BackupKey{Public: yours.Recipient().String()}})
	secret := []byte("SQLite format 3, and the names of every customer")
	var inBucket bytes.Buffer
	encrypted, err := b.encrypt(&inBucket)
	if err != nil {
		t.Fatal(err)
	}
	encrypted.Write(secret)
	if err := encrypted.Close(); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(inBucket.Bytes(), []byte("customer")) || !bytes.HasPrefix(inBucket.Bytes(), []byte("age-encryption.org/v1")) {
		t.Fatalf("in the bucket: %q", inBucket.Bytes())
	}
	open := func(b *backups) (string, error) {
		plain, err := b.decrypt(protocol.Copy{ID: "x"}, bytes.NewReader(inBucket.Bytes()))
		if err != nil {
			return "", err
		}
		body, err := io.ReadAll(plain)
		return string(body), err
	}
	if got, err := open(b); err != nil || got != string(secret) {
		t.Fatalf("the server's key: %q %v", got, err)
	}
	os.Remove(serverKeyFile())
	if _, err := open(b); !errors.Is(err, errNoServerKey) {
		t.Fatalf("a server without a key: %v", err)
	}
	b.key = yours
	if got, err := open(b); err != nil || got != string(secret) {
		t.Fatalf("your key: %q %v", got, err)
	}
	b.key = stranger
	if _, err := open(b); !errors.Is(err, errWrongKey) {
		t.Fatalf("a stranger's key: %v", err)
	}
	plain, err := DecryptCopy(bytes.NewReader(inBucket.Bytes()[:inBucket.Len()-5]), yours)
	if err == nil {
		_, err = io.ReadAll(plain)
	}
	if err == nil {
		t.Fatal("a copy that was cut short read fine")
	}
	old, err := b.decrypt(protocol.Copy{ID: "x", Plain: true}, strings.NewReader("plain"))
	if body, _ := io.ReadAll(old); err != nil || string(body) != "plain" {
		t.Fatalf("a plain copy: %q %v", body, err)
	}
}

func TestEncryptWithoutYourKey(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	b := newBackups(newApps(t.TempDir()))
	b.configure(Config{Name: "prod"})
	var inBucket bytes.Buffer
	encrypted, err := b.encrypt(&inBucket)
	if err != nil {
		t.Fatal(err)
	}
	encrypted.Write([]byte("rows"))
	encrypted.Close()
	plain, err := b.decrypt(protocol.Copy{}, &inBucket)
	if body, _ := io.ReadAll(plain); err != nil || string(body) != "rows" {
		t.Fatalf("%q %v", body, err)
	}
}

func TestServerKey(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	if key, err := serverKey(); key != nil || err != nil {
		t.Fatalf("a key before the first copy: %v %v", key, err)
	}
	first, err := makeServerKey()
	if err != nil {
		t.Fatal(err)
	}
	second, err := makeServerKey()
	if err != nil || first.String() != second.String() {
		t.Fatalf("a second key: %v", err)
	}
	info, err := os.Stat(serverKeyFile())
	if err != nil || info.Mode().Perm() != 0o600 || filepath.Base(serverKeyFile()) != "backup.key" {
		t.Fatalf("%s: %v %v", serverKeyFile(), info, err)
	}
	if left, _ := filepath.Glob(serverKeyFile() + ".new-*"); len(left) != 0 {
		t.Fatalf("left over: %v", left)
	}
	old, _ := age.GenerateX25519Identity()
	os.WriteFile(serverKeyFile(), []byte(old.String()+"\n"), 0o600)
	third, err := makeServerKey()
	if body, _ := os.ReadFile(serverKeyFile()); err != nil || third.String() == first.String() || string(body) != third.String()+"\n" {
		t.Fatalf("the key of the old kind: %q %v", body, err)
	}
	os.WriteFile(serverKeyFile(), []byte("not a key"), 0o600)
	if _, err := makeServerKey(); err == nil {
		t.Fatal("a broken key file was replaced without a word")
	}
}

func TestOldBackupKeyInTheConfig(t *testing.T) {
	old, _ := age.GenerateX25519Identity()
	useConfig(t, "name: prod\nbucket:\n  bucket: b\n  access_key: k\n  secret_key: s\nbackup_key:\n  public: "+old.Recipient().String()+"\n  confirmed: true\n")
	config, err := LoadConfig()
	if err != nil || config.BackupKey != nil {
		t.Fatalf("%+v %v", config.BackupKey, err)
	}
	if needs := backupKeyNeeds(config, nil); len(needs) != 1 || needs[0].Command != "moin backups set --new-key --server prod" {
		t.Fatalf("needs: %v", needs)
	}
	if err := SetBackupKeyHere(old.Recipient().String()); err == nil {
		t.Fatal("took a new key of the old kind")
	}
}

func TestBackupKeyHere(t *testing.T) {
	useConfig(t, "name: prod\nbucket:\n  bucket: b\n  access_key: k\n  secret_key: s\n")
	needs := func() string {
		config, _ := LoadConfig()
		said := ""
		for _, need := range backupKeyNeeds(config, nil) {
			said += need.Text + " " + need.Command
		}
		return said
	}
	if !strings.Contains(needs(), "backups set --new-key --server prod") {
		t.Fatalf("without a key: %q", needs())
	}
	yours, _ := age.GenerateHybridIdentity()
	public := yours.Recipient().String()
	if err := SetBackupKeyHere("age1nope"); err == nil {
		t.Fatal("kept a key that is none")
	}
	if err := SetBackupKeyHere(public); err != nil {
		t.Fatal(err)
	}
	if key, err := BackupKeyHere(); err != nil || key.Public != public || key.Confirmed || !strings.Contains(needs(), "backups confirm --server prod") {
		t.Fatalf("a new key: %+v %v %q", key, err, needs())
	}
	other, _ := age.GenerateHybridIdentity()
	if err := ConfirmBackupKeyHere(other.Recipient().String()); err == nil {
		t.Fatal("confirmed another key")
	}
	if err := ConfirmBackupKeyHere(public); err != nil {
		t.Fatal(err)
	}
	SetBackupKeyHere(public)
	if key, _ := BackupKeyHere(); !key.Confirmed || needs() != "" {
		t.Fatalf("confirmed: %+v %q", key, needs())
	}
	SetBackupKeyHere(other.Recipient().String())
	if key, _ := BackupKeyHere(); key.Confirmed {
		t.Fatal("a new key is confirmed")
	}
	if got := backupKeyNeeds(Config{Name: "prod"}, nil); got != nil {
		t.Fatalf("without a bucket: %v", got)
	}
	at := time.Now()
	copied := map[string][]protocol.DatabaseBackup{"shop": {{Database: "/data/app.db", CopiedAt: &at}}}
	if got := backupKeyNeeds(Config{Name: "prod"}, copied); len(got) != 1 || got[0].Command != "moin backups set --new-key --server prod" {
		t.Fatalf("without a bucket, with a copy at a watcher: %v", got)
	}
}

func TestSendCopyWithoutABucket(t *testing.T) {
	journal(t)
	b, database := shopWithSQLite(t)
	yours, _ := age.GenerateHybridIdentity()
	if err := SetBackupKeyHere(yours.Recipient().String()); err != nil {
		t.Fatal(err)
	}
	var sent bytes.Buffer
	if err := SendCopyHere(context.Background(), filepath.Dir(b.apps.dir), KeyCopy{App: "shop", Database: database.Path}, &sent); err != nil {
		t.Fatal(err)
	}
	plain, err := DecryptCopy(&sent, yours)
	if err != nil {
		t.Fatal(err)
	}
	unzipped, err := gzip.NewReader(plain)
	if err != nil {
		t.Fatal(err)
	}
	file, err := io.ReadAll(unzipped)
	if err != nil || !bytes.HasPrefix(file, []byte("SQLite format 3\x00")) {
		t.Fatalf("what your key opened is no database: %v", err)
	}
}

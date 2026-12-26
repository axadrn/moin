package daemon

import (
	"bytes"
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
		plain, err := b.decrypt(bytes.NewReader(inBucket.Bytes()))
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
	plain, err := DecryptBackup(bytes.NewReader(inBucket.Bytes()[:inBucket.Len()-5]), yours)
	if err == nil {
		_, err = io.ReadAll(plain)
	}
	if err == nil {
		t.Fatal("a backup that was cut short read fine")
	}
	if _, err := b.decrypt(strings.NewReader("plain")); err == nil {
		t.Fatal("a backup that is not encrypted opened")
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
	plain, err := b.decrypt(&inBucket)
	if body, _ := io.ReadAll(plain); err != nil || string(body) != "rows" {
		t.Fatalf("%q %v", body, err)
	}
}

func TestServerKey(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	if key, err := serverKey(); key != nil || err != nil {
		t.Fatalf("a key before the first backup: %v %v", key, err)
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
	os.WriteFile(serverKeyFile(), []byte("not a key"), 0o600)
	if _, err := makeServerKey(); err == nil {
		t.Fatal("a broken key file was replaced without a word")
	}
}

func TestBackupKeyOnServer(t *testing.T) {
	useConfig(t, "name: prod\nbucket:\n  bucket: b\n  access_key: k\n  secret_key: s\n")
	needs := func() string {
		config, _ := LoadConfig()
		said := ""
		for _, need := range backupKeyNeeds(config, nil) {
			said += need.Text + " " + need.Command
		}
		return said
	}
	if !strings.Contains(needs(), "backup set --new-key --server prod") {
		t.Fatalf("without a key: %q", needs())
	}
	yours, _ := age.GenerateHybridIdentity()
	public := yours.Recipient().String()
	if err := SetBackupKeyOnServer("age1nope"); err == nil {
		t.Fatal("kept a key that is none")
	}
	if err := SetBackupKeyOnServer(public); err != nil {
		t.Fatal(err)
	}
	if key, err := BackupKeyOnServer(); err != nil || key.Public != public || key.Confirmed || !strings.Contains(needs(), "backup confirm --server prod") {
		t.Fatalf("a new key: %+v %v %q", key, err, needs())
	}
	other, _ := age.GenerateHybridIdentity()
	if err := ConfirmBackupKeyOnServer(other.Recipient().String()); err == nil {
		t.Fatal("confirmed another key")
	}
	if err := ConfirmBackupKeyOnServer(public); err != nil {
		t.Fatal(err)
	}
	SetBackupKeyOnServer(public)
	if key, _ := BackupKeyOnServer(); !key.Confirmed || needs() != "" {
		t.Fatalf("confirmed: %+v %q", key, needs())
	}
	SetBackupKeyOnServer(other.Recipient().String())
	if key, _ := BackupKeyOnServer(); key.Confirmed {
		t.Fatal("a new key is confirmed")
	}
	if got := backupKeyNeeds(Config{Name: "prod"}, nil); got != nil {
		t.Fatalf("without a bucket: %v", got)
	}
	at := time.Now()
	backedUp := map[string][]protocol.DatabaseBackup{"shop": {{Database: "/data/app.db", BackedUpAt: &at}}}
	if got := backupKeyNeeds(Config{Name: "prod"}, backedUp); len(got) != 1 || got[0].Command != "moin backup set --new-key --server prod" {
		t.Fatalf("without a bucket, with a backup at moin cloud: %v", got)
	}
}

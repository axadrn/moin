package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/axadrn/moin/cloud/internal/db"
)

func TestDBBackupRejectsWrongKeyAndCorruptArchive(t *testing.T) {
	ctx := context.Background()
	s3 := newFakeS3(t)
	bucket := s3.bucket("cloud-db-bucket")

	dbPath := filepath.Join(t.TempDir(), "cloud.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })

	if _, err := NewStore(database).SignIn("ada@example.com"); err != nil {
		t.Fatal(err)
	}

	goodKey, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	wrongKey, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}

	backup, err := NewDBBackup(dbPath, bucket, goodKey.Recipient().String(), 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().UTC().Add(-5 * time.Minute)
	keyName, err := backup.BackupAt(ctx, t0)
	if err != nil {
		t.Fatal(err)
	}
	validArchive, ok := s3.get("cloud-db-bucket", keyName)
	if !ok {
		t.Fatalf("uploaded archive %s missing", keyName)
	}

	check, err := RestoreCheckDBBackup(ctx, bucket, goodKey)
	if err != nil || check.Workspaces != 1 {
		t.Fatalf("baseline restore check = (%+v, %v), want 1 workspace", check, err)
	}

	wrongDest := filepath.Join(t.TempDir(), "wrong-key.db")
	if _, err := RestoreCheckDBBackup(ctx, bucket, wrongKey); err == nil {
		t.Fatal("restore check succeeded with wrong PQ key")
	}
	if _, err := RestoreDBBackup(ctx, bucket, wrongKey, wrongDest, true, true); err == nil {
		t.Fatal("restore succeeded with wrong PQ key")
	}
	assertNoFile(t, wrongDest)

	truncated := validArchive[:len(validArchive)/2]
	flipped := slices.Clone(validArchive)
	flipped[len(flipped)-10] ^= 0xff
	nonSQLite := encryptGzipPayload(t, goodKey.Recipient(), []byte("this is not a sqlite database"))

	corruptCases := []struct {
		name string
		data []byte
	}{
		{"truncated ciphertext", truncated},
		{"flipped ciphertext byte", flipped},
		{"non-sqlite payload", nonSQLite},
	}

	for _, tc := range corruptCases {
		s3.set("cloud-db-bucket", keyName, tc.data)

		dest := filepath.Join(t.TempDir(), "restored.db")
		if _, err := RestoreCheckDBBackup(ctx, bucket, goodKey); err == nil {
			t.Errorf("%s: restore check succeeded, want error", tc.name)
		}
		if _, err := RestoreDBBackup(ctx, bucket, goodKey, dest, true, true); err == nil {
			t.Errorf("%s: restore succeeded, want error", tc.name)
		}
		assertNoFile(t, dest)
	}
}

func encryptGzipPayload(t *testing.T, recipient age.Recipient, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc, err := age.Encrypt(&buf, recipient)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(enc)
	if _, err := gz.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func assertNoFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed restore left file behind at %s: %v", path, err)
	}
}

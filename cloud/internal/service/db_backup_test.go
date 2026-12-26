package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/axadrn/moin/cloud/internal/db"
)

type fakeS3 struct {
	mu       sync.Mutex
	objects  map[string][]byte
	uploaded chan struct{}
	server   *httptest.Server
}

func newFakeS3(t *testing.T) *fakeS3 {
	t.Helper()
	store := &fakeS3{
		objects:  map[string][]byte{},
		uploaded: make(chan struct{}, 1),
	}
	store.server = httptest.NewServer(http.HandlerFunc(store.handle))
	t.Cleanup(store.server.Close)
	return store
}

func (f *fakeS3) bucket(name string) *Bucket {
	return NewBucket(f.server.URL, name, "access", "secret")
}

func (f *fakeS3) get(bucket, key string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	data, ok := f.objects[bucket+"/"+key]
	if !ok {
		return nil, false
	}
	return slices.Clone(data), true
}

func (f *fakeS3) set(bucket, key string, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[bucket+"/"+key] = slices.Clone(data)
}

func (f *fakeS3) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.objects)
}

func (f *fakeS3) handle(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/")
	bucket, key, hasKey := strings.Cut(trimmed, "/")

	switch r.Method {
	case http.MethodPut:
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		full := bucket + "/" + key
		if r.Header.Get("If-None-Match") == "*" {
			if _, exists := f.objects[full]; exists {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
		}
		f.objects[full] = body
		select {
		case f.uploaded <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusOK)

	case http.MethodGet:
		if !hasKey || key == "" {
			prefix := r.URL.Query().Get("prefix")
			type item struct {
				Key  string `xml:"Key"`
				Size int    `xml:"Size"`
			}
			type result struct {
				XMLName     xml.Name `xml:"ListBucketResult"`
				IsTruncated bool     `xml:"IsTruncated"`
				Contents    []item   `xml:"Contents"`
			}
			f.mu.Lock()
			var items []item
			bucketPrefix := bucket + "/"
			for full, data := range f.objects {
				if !strings.HasPrefix(full, bucketPrefix) {
					continue
				}
				k := strings.TrimPrefix(full, bucketPrefix)
				if strings.HasPrefix(k, prefix) {
					items = append(items, item{Key: k, Size: len(data)})
				}
			}
			f.mu.Unlock()
			slices.SortFunc(items, func(a, b item) int { return strings.Compare(a.Key, b.Key) })
			out, _ := xml.Marshal(result{Contents: items})
			w.Header().Set("Content-Type", "application/xml")
			w.Write(out)
			return
		}
		f.mu.Lock()
		data, ok := f.objects[bucket+"/"+key]
		f.mu.Unlock()
		if !ok {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`<Error><Code>NoSuchKey</Code><Message>not found</Message></Error>`))
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write(data)

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func TestDBBackupEncryptRestoreAndCheck(t *testing.T) {
	ctx := context.Background()
	s3 := newFakeS3(t)
	bucket := s3.bucket("cloud-db-bucket")

	dbPath := filepath.Join(t.TempDir(), "cloud.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	store := NewStore(database)
	ada, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SignIn("grace@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConnectServer(ada.ID, "prod"); err != nil {
		t.Fatal(err)
	}

	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	wrongKey, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}

	backup, err := NewDBBackup(dbPath, bucket, key.Recipient().String(), 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	t1 := time.Now().UTC().Truncate(time.Millisecond).Add(-10 * time.Minute)
	key1, err := backup.BackupAt(ctx, t1)
	if err != nil {
		t.Fatal(err)
	}
	wantKey1 := DBBackupPrefix + t1.Format(dbBackupLayout) + dbBackupSuffix
	if key1 != wantKey1 {
		t.Fatalf("key1 = %q, want %q", key1, wantKey1)
	}

	ciphertext, ok := s3.get("cloud-db-bucket", key1)
	if !ok {
		t.Fatalf("backup %s not found in bucket", key1)
	}
	if !bytes.HasPrefix(ciphertext, []byte("age-encryption.org/v1")) {
		t.Fatalf("backup does not start with age header: %q", ciphertext[:min(len(ciphertext), 32)])
	}
	if bytes.Contains(ciphertext, []byte("SQLite format 3")) || bytes.Contains(ciphertext, []byte("ada@example.com")) {
		t.Fatal("backup ciphertext leaks plaintext database contents")
	}

	if _, err := store.SignIn("linus@example.com"); err != nil {
		t.Fatal(err)
	}
	t2 := t1.Add(5 * time.Minute)
	key2, err := backup.BackupAt(ctx, t2)
	if err != nil {
		t.Fatal(err)
	}
	if key2 <= key1 {
		t.Fatalf("key2 %q should sort after key1 %q", key2, key1)
	}

	check, err := RestoreCheckDBBackup(ctx, bucket, key)
	if err != nil {
		t.Fatal(err)
	}
	if check.Key != key2 || check.Workspaces != 3 {
		t.Fatalf("check = %+v, want key=%s workspaces=3", check, key2)
	}

	if _, err := RestoreCheckDBBackup(ctx, bucket, wrongKey); err == nil {
		t.Fatal("expected error decrypting with wrong key")
	}

	restoredPath := filepath.Join(t.TempDir(), "nested", "cloud.db")
	restoredKey, err := RestoreDBBackup(ctx, bucket, key, restoredPath, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if restoredKey != key2 {
		t.Fatalf("restoredKey = %q, want %q", restoredKey, key2)
	}

	restoredDB, err := db.Open(restoredPath)
	if err != nil {
		t.Fatal(err)
	}
	defer restoredDB.Close()

	var workspaces int
	if err := restoredDB.QueryRow(`SELECT count(*) FROM workspaces`).Scan(&workspaces); err != nil {
		t.Fatal(err)
	}
	if workspaces != 3 {
		t.Fatalf("restored workspaces = %d, want 3", workspaces)
	}
	var servers int
	if err := restoredDB.QueryRow(`SELECT count(*) FROM servers WHERE name = 'prod'`).Scan(&servers); err != nil {
		t.Fatal(err)
	}
	if servers != 1 {
		t.Fatalf("restored servers = %d, want 1", servers)
	}

	if _, err := NewStore(restoredDB).SignIn("local-only@example.com"); err != nil {
		t.Fatal(err)
	}
	skippedKey, err := RestoreDBBackup(ctx, bucket, key, restoredPath, true, true)
	if err != nil || skippedKey != "" {
		t.Fatalf("ifMissing restore returned (%q, %v), want (\"\", nil)", skippedKey, err)
	}
	if err := restoredDB.QueryRow(`SELECT count(*) FROM workspaces`).Scan(&workspaces); err != nil {
		t.Fatal(err)
	}
	if workspaces != 4 {
		t.Fatalf("existing database was overwritten: workspaces = %d, want 4", workspaces)
	}
}

func TestDBBackupEmptyBucketAndZeroWorkspaces(t *testing.T) {
	ctx := context.Background()
	s3 := newFakeS3(t)
	bucket := s3.bucket("cloud-db-bucket")

	dest := filepath.Join(t.TempDir(), "cloud.db")
	restored, err := RestoreDBBackup(ctx, bucket, nil, dest, true, true)
	if err != nil || restored != "" {
		t.Fatalf("empty bucket with ifBackupExists: got (%q, %v), want (\"\", nil)", restored, err)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dest should not exist after skipped restore, stat err = %v", err)
	}
	if _, err := RestoreDBBackup(ctx, bucket, nil, dest, true, false); !errors.Is(err, ErrNoDBBackup) {
		t.Fatalf("empty bucket without ifBackupExists: got %v, want ErrNoDBBackup", err)
	}

	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreCheckDBBackup(ctx, bucket, key); !errors.Is(err, ErrNoDBBackup) {
		t.Fatalf("empty bucket restore check: got %v, want ErrNoDBBackup", err)
	}

	emptyPath := filepath.Join(t.TempDir(), "empty.db")
	database, err := db.Open(emptyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	backup, err := NewDBBackup(emptyPath, bucket, key.Recipient().String(), 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.BackupOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreCheckDBBackup(ctx, bucket, key); err == nil {
		t.Fatal("expected restore check to fail when workspaces table is empty")
	}
	if got, err := RestoreDBBackup(ctx, bucket, key, dest, true, true); err != nil || got == "" {
		t.Fatalf("restore of valid empty database failed: (%q, %v)", got, err)
	}
}

func TestDBBackupCorruptAndNonSQLiteFail(t *testing.T) {
	ctx := context.Background()
	s3 := newFakeS3(t)
	bucket := s3.bucket("cloud-db-bucket")

	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	s3.set("cloud-db-bucket", DBBackupPrefix+now.Add(-10*time.Minute).Format(dbBackupLayout)+dbBackupSuffix, []byte("corrupted ciphertext"))
	dest := filepath.Join(t.TempDir(), "cloud.db")
	if _, err := RestoreCheckDBBackup(ctx, bucket, key); err == nil {
		t.Fatal("expected error on corrupted ciphertext")
	}
	if _, err := RestoreDBBackup(ctx, bucket, key, dest, true, true); err == nil {
		t.Fatal("expected restore error on corrupted ciphertext")
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed restore left file behind: %v", err)
	}

	var buf bytes.Buffer
	enc, err := age.Encrypt(&buf, key.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(enc)
	gz.Write([]byte("not a sqlite file"))
	gz.Close()
	enc.Close()
	s3.set("cloud-db-bucket", DBBackupPrefix+now.Add(-5*time.Minute).Format(dbBackupLayout)+dbBackupSuffix, buf.Bytes())

	if _, err := RestoreCheckDBBackup(ctx, bucket, key); err == nil {
		t.Fatal("expected error on non-sqlite payload")
	}
	if _, err := RestoreDBBackup(ctx, bucket, key, dest, true, true); err == nil {
		t.Fatal("expected restore error on non-sqlite payload")
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed restore left file behind: %v", err)
	}
}

func TestParseDBBackupKey(t *testing.T) {
	pqKey, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	x25519Key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}

	parsed, err := ParseDBBackupKey(pqKey.String())
	if err != nil || parsed.String() != pqKey.String() {
		t.Fatalf("ParseDBBackupKey(raw) = (%v, %v)", parsed, err)
	}

	keygenOutput := "# created: 2026-04-12T10:00:00Z\n# public key: " + pqKey.Recipient().String() + "\n" + pqKey.String() + "\n"
	parsed, err = ParseDBBackupKey(keygenOutput)
	if err != nil || parsed.String() != pqKey.String() {
		t.Fatalf("ParseDBBackupKey(file) = (%v, %v)", parsed, err)
	}

	if _, err := ParseDBBackupKey(x25519Key.String()); err == nil {
		t.Fatal("expected classical X25519 key to be rejected")
	}
	if _, err := ParseDBBackupKey("not a key"); err == nil {
		t.Fatal("expected garbage key to be rejected")
	}
}

func TestDBBackupRunStopsOnCancel(t *testing.T) {
	s3 := newFakeS3(t)
	bucket := s3.bucket("cloud-db-bucket")

	dbPath := filepath.Join(t.TempDir(), "cloud.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	backup, err := NewDBBackup(dbPath, bucket, key.Recipient().String(), 20*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		backup.Run(ctx)
	}()

	select {
	case <-s3.uploaded:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for backup upload")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("DBBackup.Run did not exit after cancel")
	}
	if s3.count() == 0 {
		t.Fatal("expected at least one backup to be uploaded")
	}
}

func TestLatestDBBackupFiltersNonTimestampKeys(t *testing.T) {
	ctx := context.Background()
	s3 := newFakeS3(t)
	bucket := s3.bucket("cloud-db-bucket")

	s3.set("cloud-db-bucket", "cloud-db/zzz-invalid.sqlite.gz.age", []byte("x"))
	s3.set("cloud-db-bucket", "cloud-db/nested/20260412T120000.000Z.sqlite.gz.age", []byte("x"))
	s3.set("cloud-db-bucket", "cloud-db/99999999T999999.999Z.sqlite.gz.age", []byte("x"))
	s3.set("cloud-db-bucket", "cloud-db/20260412T100000.000Z.sqlite.gz.age", []byte("x"))
	s3.set("cloud-db-bucket", "cloud-db/20260412T110500.500Z.sqlite.gz.age", []byte("x"))

	got, err := LatestDBBackup(ctx, bucket)
	if err != nil {
		t.Fatal(err)
	}
	want := "cloud-db/20260412T110500.500Z.sqlite.gz.age"
	if got != want {
		t.Fatalf("LatestDBBackup = %q, want %q", got, want)
	}

	s3OnlyBad := newFakeS3(t)
	badBucket := s3OnlyBad.bucket("cloud-db-bucket")
	s3OnlyBad.set("cloud-db-bucket", "cloud-db/latest.sqlite.gz.age", []byte("x"))
	s3OnlyBad.set("cloud-db-bucket", "cloud-db/sub/20260412T110500.500Z.sqlite.gz.age", []byte("x"))
	if _, err := LatestDBBackup(ctx, badBucket); !errors.Is(err, ErrNoDBBackup) {
		t.Fatalf("LatestDBBackup with only invalid keys = %v, want ErrNoDBBackup", err)
	}
}

func TestDBBackupRejectsTrailingBytesAfterGzipTrailer(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "cloud.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := NewStore(database).SignIn("ada@example.com"); err != nil {
		t.Fatal(err)
	}
	snapshotPath := filepath.Join(t.TempDir(), "snapshot.db")
	if err := snapshotSQLite(ctx, dbPath, snapshotPath); err != nil {
		t.Fatal(err)
	}
	rawSQLite, err := os.ReadFile(snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}

	var trailingPlain bytes.Buffer
	enc, err := age.Encrypt(&trailingPlain, key.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(enc)
	if _, err := gz.Write(rawSQLite); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := enc.Write([]byte("trailing corrupted bytes")); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	s3 := newFakeS3(t)
	bucket := s3.bucket("cloud-db-bucket")
	s3.set("cloud-db-bucket", DBBackupPrefix+now.Add(-10*time.Minute).Format(dbBackupLayout)+dbBackupSuffix, trailingPlain.Bytes())
	if _, err := RestoreCheckDBBackup(ctx, bucket, key); err == nil {
		t.Fatal("expected error for trailing plaintext bytes after gzip trailer")
	}

	var validEnc bytes.Buffer
	enc2, err := age.Encrypt(&validEnc, key.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	gz2 := gzip.NewWriter(enc2)
	if _, err := gz2.Write(rawSQLite); err != nil {
		t.Fatal(err)
	}
	if err := gz2.Close(); err != nil {
		t.Fatal(err)
	}
	if err := enc2.Close(); err != nil {
		t.Fatal(err)
	}
	corruptedTail := append(slices.Clone(validEnc.Bytes()), []byte("corrupted age tail")...)
	s3.set("cloud-db-bucket", DBBackupPrefix+now.Add(-5*time.Minute).Format(dbBackupLayout)+dbBackupSuffix, corruptedTail)
	if _, err := RestoreCheckDBBackup(ctx, bucket, key); err == nil {
		t.Fatal("expected error for trailing corrupted ciphertext bytes after age stream")
	}
}

func TestDBBackupRestoreRemovesStaleSidecarsBeforeRename(t *testing.T) {
	ctx := context.Background()
	s3 := newFakeS3(t)
	bucket := s3.bucket("cloud-db-bucket")

	srcPath := filepath.Join(t.TempDir(), "src.db")
	srcDB, err := db.Open(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	defer srcDB.Close()
	if _, err := NewStore(srcDB).SignIn("ada@example.com"); err != nil {
		t.Fatal(err)
	}

	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	backup, err := NewDBBackup(srcPath, bucket, key.Recipient().String(), 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.BackupOnce(ctx); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(t.TempDir(), "cloud.db")
	if err := os.WriteFile(dest, []byte("old-db"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err := os.WriteFile(dest+suffix, []byte("stale-sidecar"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := RestoreDBBackup(ctx, bucket, key, dest, false, false); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Stat(dest + suffix); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("stale %s still exists: err = %v", suffix, err)
		}
	}
	restoredDB, err := db.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer restoredDB.Close()
	var workspaces int
	if err := restoredDB.QueryRow(`SELECT count(*) FROM workspaces`).Scan(&workspaces); err != nil || workspaces != 1 {
		t.Fatalf("restored workspaces = %d, err = %v, want 1", workspaces, err)
	}

	blockedDest := filepath.Join(t.TempDir(), "blocked.db")
	if err := os.WriteFile(blockedDest, []byte("keep-original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(blockedDest+"-wal", "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreDBBackup(ctx, bucket, key, blockedDest, false, false); err == nil {
		t.Fatal("expected error when stale -wal cannot be removed")
	}
	raw, err := os.ReadFile(blockedDest)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "keep-original" {
		t.Fatalf("blocked restore overwrote dest before removing -wal: got %q", string(raw))
	}
}

func TestDBBackupRestoreCheckRejectsStaleBackup(t *testing.T) {
	ctx := context.Background()
	s3 := newFakeS3(t)
	bucket := s3.bucket("cloud-db-bucket")

	dbPath := filepath.Join(t.TempDir(), "cloud.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	if _, err := NewStore(database).SignIn("ada@example.com"); err != nil {
		t.Fatal(err)
	}

	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	backup, err := NewDBBackup(dbPath, bucket, key.Recipient().String(), 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	staleAt := time.Now().UTC().Add(-2 * time.Hour)
	if _, err := backup.BackupAt(ctx, staleAt); err != nil {
		t.Fatal(err)
	}
	_, err = RestoreCheckDBBackup(ctx, bucket, key)
	if err == nil {
		t.Fatal("expected restore check to fail on a stale backup")
	}
	if !strings.Contains(err.Error(), "older than 1 hour") {
		t.Fatalf("stale restore check error = %q, want it to mention older than 1 hour", err.Error())
	}

	freshAt := time.Now().UTC().Add(-5 * time.Minute)
	freshKey, err := backup.BackupAt(ctx, freshAt)
	if err != nil {
		t.Fatal(err)
	}
	check, err := RestoreCheckDBBackup(ctx, bucket, key)
	if err != nil {
		t.Fatalf("fresh restore check failed: %v", err)
	}
	if check.Key != freshKey || check.Workspaces != 1 {
		t.Fatalf("check = %+v, want key=%s workspaces=1", check, freshKey)
	}
}

func TestDBBackupRelativePath(t *testing.T) {
	t.Chdir(t.TempDir())
	ctx := context.Background()
	s3 := newFakeS3(t)
	bucket := s3.bucket("cloud-db-bucket")

	relPath := filepath.Join("data", "cloud.db")
	database, err := db.Open(relPath)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	if _, err := NewStore(database).SignIn("ada@example.com"); err != nil {
		t.Fatal(err)
	}

	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	backup, err := NewDBBackup(relPath, bucket, key.Recipient().String(), 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	uploadedKey, err := backup.BackupOnce(ctx)
	if err != nil {
		t.Fatalf("BackupOnce(%q): %v", relPath, err)
	}

	check, err := RestoreCheckDBBackup(ctx, bucket, key)
	if err != nil {
		t.Fatalf("RestoreCheckDBBackup: %v", err)
	}
	if check.Key != uploadedKey || check.Workspaces != 1 {
		t.Fatalf("check = %+v, want key=%s workspaces=1", check, uploadedKey)
	}

	relRestore := filepath.Join("restored", "cloud.db")
	restoredKey, err := RestoreDBBackup(ctx, bucket, key, relRestore, true, true)
	if err != nil {
		t.Fatalf("RestoreDBBackup(%q): %v", relRestore, err)
	}
	if restoredKey != uploadedKey {
		t.Fatalf("restoredKey = %q, want %q", restoredKey, uploadedKey)
	}
	workspaces, err := verifySQLite(ctx, relRestore)
	if err != nil || workspaces != 1 {
		t.Fatalf("verifySQLite(%q) = %d, %v; want 1, nil", relRestore, workspaces, err)
	}
}

func TestDBBackupFailedRestorePreservesExistingDBAndSidecars(t *testing.T) {
	ctx := context.Background()
	s3 := newFakeS3(t)
	bucket := s3.bucket("cloud-db-bucket")

	srcPath := filepath.Join(t.TempDir(), "src.db")
	srcDB, err := db.Open(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	defer srcDB.Close()
	if _, err := NewStore(srcDB).SignIn("ada@example.com"); err != nil {
		t.Fatal(err)
	}

	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	wrongKey, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	backup, err := NewDBBackup(srcPath, bucket, key.Recipient().String(), 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	t1 := time.Now().UTC().Truncate(time.Millisecond).Add(-10 * time.Minute)
	if _, err := backup.BackupAt(ctx, t1); err != nil {
		t.Fatal(err)
	}

	destDir := t.TempDir()
	dest := filepath.Join(destDir, "cloud.db")
	wantFiles := map[string][]byte{
		dest:          []byte("existing-cloud-db-bytes"),
		dest + "-wal": []byte("existing-wal-sidecar-bytes"),
		dest + "-shm": []byte("existing-shm-sidecar-bytes"),
	}
	for path, content := range wantFiles {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	assertUnchanged := func(label string) {
		t.Helper()
		for path, want := range wantFiles {
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%s: reading %s: %v", label, filepath.Base(path), err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("%s: %s changed from %q to %q", label, filepath.Base(path), want, got)
			}
		}
		entries, err := os.ReadDir(destDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != len(wantFiles) {
			t.Fatalf("%s: unexpected leftover files in %s: %d", label, destDir, len(entries))
		}
	}

	if _, err := RestoreDBBackup(ctx, bucket, wrongKey, dest, false, false); err == nil {
		t.Fatal("expected error restoring with wrong key")
	}
	assertUnchanged("wrong key")

	corruptKey := DBBackupPrefix + t1.Add(5*time.Minute).Format(dbBackupLayout) + dbBackupSuffix
	s3.set("cloud-db-bucket", corruptKey, []byte("corrupt-archive-bytes"))
	if _, err := RestoreDBBackup(ctx, bucket, key, dest, false, false); err == nil {
		t.Fatal("expected error restoring corrupt archive")
	}
	assertUnchanged("corrupt ciphertext")

	var nonSQLite bytes.Buffer
	enc, err := age.Encrypt(&nonSQLite, key.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(enc)
	if _, err := gz.Write([]byte("corrupt non-sqlite payload")); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	badPayloadKey := DBBackupPrefix + t1.Add(8*time.Minute).Format(dbBackupLayout) + dbBackupSuffix
	s3.set("cloud-db-bucket", badPayloadKey, nonSQLite.Bytes())
	if _, err := RestoreDBBackup(ctx, bucket, key, dest, false, false); err == nil {
		t.Fatal("expected error restoring non-sqlite archive")
	}
	assertUnchanged("corrupt sqlite payload")
}

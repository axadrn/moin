package daemon

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/axadrn/moin/protocol"
)

func TestStateBackupTick(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	yours, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	RecordHistory(dir, "ada", "shop", "deploy", "v1", nil)
	RecordHistory(dir, "bob", "shop", "env set", "PUBLIC_URL", nil)

	b := newBackups(newApps(dir))
	bucket := withFakeBucket(t, b, Config{
		BackupKey: &BackupKey{Public: yours.Recipient().String()},
	})
	cfg := b.config()
	cfg.Bucket.Path = "prefix"
	b.configure(cfg)

	b.tick(context.Background())

	bucket.mu.Lock()
	var keys []string
	var rawBody []byte
	for k, v := range bucket.objects {
		keys = append(keys, k)
		rawBody = v
	}
	bucket.mu.Unlock()

	if len(keys) != 1 {
		t.Fatalf("bucket objects = %v, want 1", keys)
	}
	wantPrefix := "prefix/prod/_state/backups/"
	if !strings.HasPrefix(keys[0], wantPrefix) || !strings.HasSuffix(keys[0], stateBackupSuffix) {
		t.Fatalf("key = %q, want %s*%s", keys[0], wantPrefix, stateBackupSuffix)
	}
	if !bytes.HasPrefix(rawBody, []byte("age-encryption.org/v1")) {
		t.Fatalf("state backup is not age encrypted")
	}
	if bytes.Contains(rawBody, []byte("PUBLIC_URL")) || bytes.Contains(rawBody, []byte("SQLite format 3")) {
		t.Fatalf("state backup leaked plaintext")
	}

	states, err := readStates(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := states[stateBackupKey]
	if s == nil || s.LastBackup.IsZero() || s.BackupError != "" {
		t.Fatalf("_state backup status = %+v", s)
	}

	b.backupStateIfDue(context.Background())
	bucket.mu.Lock()
	count := len(bucket.objects)
	bucket.mu.Unlock()
	if count != 1 {
		t.Fatalf("second backupStateIfDue uploaded again, count = %d", count)
	}
}

func TestStateBackupPrunesOldKeepingNewest(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	dir := t.TempDir()
	b := newBackups(newApps(dir))
	bucket := withFakeBucket(t, b, Config{})
	_, folder, err := b.stateWhere()
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	ages := map[string]time.Duration{
		"one hour":  time.Hour,
		"two hours": 2 * time.Hour,
		"ten days":  10 * day,
		"twelve":    12 * day,
		"fifteen":   15 * day,
	}
	ids := map[string]string{}
	for name, age := range ages {
		ids[name] = protocol.NewBackupID(now.Add(-age))
		bucket.objects[*stateObjectKey(folder, ids[name])] = []byte("x")
	}

	list, err := b.listStateBackups(context.Background())
	if err != nil || len(list) != 5 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if err := b.pruneStateBackups(context.Background(), list); err != nil {
		t.Fatal(err)
	}
	slices.Sort(bucket.deleted)
	want := []string{ids["twelve"] + stateBackupSuffix, ids["fifteen"] + stateBackupSuffix}
	slices.Sort(want)
	if !slices.Equal(bucket.deleted, want) {
		t.Fatalf("deleted = %v, want %v", bucket.deleted, want)
	}
	if _, err := os.Stat(filepath.Join(dir, stateFile)); err != nil {
		t.Fatalf("state.db missing: %v", err)
	}
}

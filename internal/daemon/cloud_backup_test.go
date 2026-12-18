package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/axadrn/moin/protocol"
)

func TestBackupAddresses(t *testing.T) {
	for _, bad := range []string{"http://backups.example.com/x", "ftp://backups.example.com/x", "https://user:pw@backups.example.com/x", "https:///x", "not a url"} {
		if err := checkBackupURL(bad); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
	if err := checkBackupURL("https://account.r2.cloudflarestorage.com/bucket/key?X-Amz-Signature=1"); err != nil {
		t.Error(err)
	}
	for _, private := range []string{"127.0.0.1:443", "10.0.0.7:443", "192.168.1.2:443", "100.101.102.103:443", "169.254.169.254:80", "[::1]:443", "[fd00::1]:443", "0.0.0.0:443"} {
		if err := refusePrivate("tcp", private, nil); err == nil {
			t.Errorf("%s was dialed", private)
		}
	}
	if err := refusePrivate("tcp", "203.0.113.7:443", nil); err != nil {
		t.Error(err)
	}
}

type fakeCloud struct {
	mu       sync.Mutex
	taking   bool
	tooSoon  bool
	asked    int
	started  []backupStart
	uploaded [][]byte
	signed   []string
	done     int
	watcher  Watcher
}

func newFakeCloud(t *testing.T) *fakeCloud {
	t.Helper()
	cloud := &fakeCloud{taking: true}
	bucket := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cloud.mu.Lock()
		defer cloud.mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		cloud.uploaded = append(cloud.uploaded, body)
		cloud.signed = append(cloud.signed, fmt.Sprintf("%d %s", r.ContentLength, r.Header.Get("If-None-Match")))
	}))
	t.Cleanup(bucket.Close)
	before := backupClient
	backupClient = bucket.Client()
	t.Cleanup(func() { backupClient = before })
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cloud.mu.Lock()
		defer cloud.mu.Unlock()
		switch {
		case r.Header.Get("Authorization") != "Bearer cloud-token":
			http.Error(w, "unknown token", http.StatusUnauthorized)
		case r.URL.Path == "/api/backups" && !cloud.taking:
			http.Error(w, "the workspace does not pay", http.StatusPaymentRequired)
		case r.URL.Path == "/api/backups":
			var start backupStart
			json.NewDecoder(r.Body).Decode(&start)
			if start.App == "" {
				cloud.asked++
				http.Error(w, "not a backup", http.StatusBadRequest)
				return
			}
			if cloud.tooSoon {
				http.Error(w, "a backup of this database came less than 50 minutes ago", http.StatusTooManyRequests)
				return
			}
			cloud.started = append(cloud.started, start)
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(backupUpload{ID: "C1", URL: bucket.URL + "/backups/C1.age"})
		case r.URL.Path == "/api/backups/C1/done":
			cloud.done++
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(site.Close)
	cloud.watcher = Watcher{URL: site.URL, Token: "cloud-token"}
	t.Setenv("MOIN_CLOUD_URL", site.URL)
	return cloud
}

func noTempLeft(t *testing.T, b *backups) {
	t.Helper()
	left, _ := filepath.Glob(filepath.Join(b.apps.tempDir(), "*"))
	if len(left) > 0 {
		t.Errorf("left on the disk: %v", left)
	}
}

func TestABackupThatDoesNotRestoreIsNotUploaded(t *testing.T) {
	journal(t)
	b, database := shopWithSQLite(t)
	cloud := newFakeCloud(t)
	bucket := withFakeBucket(t, b, Config{Watchers: []Watcher{cloud.watcher}})
	ctx := context.Background()
	b.key, _ = age.GenerateHybridIdentity()
	b.backupIfDue(ctx, "shop", database)
	if len(bucket.objects) != 0 || len(cloud.started) != 0 || len(cloud.uploaded) != 0 {
		t.Fatalf("a backup that did not restore: the bucket has %d, moin cloud %d", len(bucket.objects), len(cloud.uploaded))
	}
	status := b.status(ctx, "shop", database, false)
	if !strings.Contains(status.CheckError, " did not restore: ") || status.CheckedBackup != "" || status.BackedUpAt != nil || status.Error != "" {
		t.Fatalf("status: %+v", status)
	}
	needs := backupNeeds(b.config(), map[string][]protocol.DatabaseBackup{"shop": {status}})
	if len(needs) != 1 || needs[0].Text != "shop: today's backup is not proven. Last proven backup: none yet." {
		t.Errorf("needs: %+v", needs)
	}
	problems := newWatch(b.apps, b).problems(b.config(), nil, map[string][]protocol.DatabaseBackup{"shop": {status}})
	if _, ok := problems["check/shop/"+database.Path]; !ok {
		t.Errorf("no alert: %+v", problems)
	}
	b.key = nil
	b.backupIfDue(ctx, "shop", database)
	if len(bucket.objects) != 0 {
		t.Fatal("the next backup at once")
	}
	b.mu.Lock()
	b.state("shop", database).CheckedAt = time.Now().Add(-2 * time.Hour)
	b.mu.Unlock()
	b.backupIfDue(ctx, "shop", database)
	status = b.status(ctx, "shop", database, true)
	if len(status.Backups) != 1 || len(cloud.uploaded) != 1 || status.CheckError != "" || status.CheckedBackup != status.Backups[0].ID {
		t.Fatalf("the backup after: %+v", status)
	}
	b.key, _ = age.GenerateHybridIdentity()
	b.mu.Lock()
	b.state("shop", database).LastBackup = time.Time{}
	b.mu.Unlock()
	bucket.objects = map[string][]byte{}
	b.backupIfDue(ctx, "shop", database)
	if after := b.status(ctx, "shop", database, false); len(bucket.objects) != 1 || after.CheckError != "" || after.CheckedBackup != status.CheckedBackup {
		t.Errorf("the second backup of the day: %d in the bucket, %+v", len(bucket.objects), after)
	}
	noTempLeft(t, b)
}

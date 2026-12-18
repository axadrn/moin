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

func TestCopyAddresses(t *testing.T) {
	for _, bad := range []string{"http://copies.example.com/x", "ftp://copies.example.com/x", "https://user:pw@copies.example.com/x", "https:///x", "not a url"} {
		if err := checkCopyURL(bad); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
	if err := checkCopyURL("https://account.r2.cloudflarestorage.com/bucket/key?X-Amz-Signature=1"); err != nil {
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
	started  []copyStart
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
	before := copyClient
	copyClient = bucket.Client()
	t.Cleanup(func() { copyClient = before })
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cloud.mu.Lock()
		defer cloud.mu.Unlock()
		switch {
		case r.Header.Get("Authorization") != "Bearer cloud-token":
			http.Error(w, "unknown token", http.StatusUnauthorized)
		case r.URL.Path == "/api/copies" && !cloud.taking:
			http.Error(w, "the workspace does not pay", http.StatusPaymentRequired)
		case r.URL.Path == "/api/copies":
			var start copyStart
			json.NewDecoder(r.Body).Decode(&start)
			if start.App == "" {
				cloud.asked++
				http.Error(w, "not a copy", http.StatusBadRequest)
				return
			}
			if cloud.tooSoon {
				http.Error(w, "a copy of this database came less than 50 minutes ago", http.StatusTooManyRequests)
				return
			}
			cloud.started = append(cloud.started, start)
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(copyUpload{ID: "C1", URL: bucket.URL + "/copies/C1.age"})
		case r.URL.Path == "/api/copies/C1/done":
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

func TestACopyThatDoesNotRestoreIsNotUploaded(t *testing.T) {
	journal(t)
	b, database := shopWithSQLite(t)
	cloud := newFakeCloud(t)
	bucket := withFakeBucket(t, b, Config{Watchers: []Watcher{cloud.watcher}})
	ctx := context.Background()
	b.key, _ = age.GenerateHybridIdentity()
	b.copyIfDue(ctx, "shop", database)
	if len(bucket.objects) != 0 || len(cloud.started) != 0 || len(cloud.uploaded) != 0 {
		t.Fatalf("a copy that did not restore: the bucket has %d, moin cloud %d", len(bucket.objects), len(cloud.uploaded))
	}
	status := b.status(ctx, "shop", database, false)
	if !strings.Contains(status.CheckError, " did not restore: ") || status.CheckedCopy != "" || status.CopiedAt != nil || status.Error != "" {
		t.Fatalf("status: %+v", status)
	}
	needs := backupNeeds(b.config(), map[string][]protocol.DatabaseBackup{"shop": {status}})
	if len(needs) != 1 || needs[0].Text != "shop: today's backup is not proven. Last proven copy: none yet." {
		t.Errorf("needs: %+v", needs)
	}
	problems := newWatch(b.apps, b).problems(b.config(), nil, map[string][]protocol.DatabaseBackup{"shop": {status}})
	if _, ok := problems["check/shop/"+database.Path]; !ok {
		t.Errorf("no problem: %+v", problems)
	}
	b.key = nil
	b.copyIfDue(ctx, "shop", database)
	if len(bucket.objects) != 0 {
		t.Fatal("the next copy at once")
	}
	b.mu.Lock()
	b.state("shop", database).CheckedAt = time.Now().Add(-2 * time.Hour)
	b.mu.Unlock()
	b.copyIfDue(ctx, "shop", database)
	status = b.status(ctx, "shop", database, true)
	if len(status.Copies) != 1 || len(cloud.uploaded) != 1 || status.CheckError != "" || status.CheckedCopy != status.Copies[0].ID {
		t.Fatalf("the copy after: %+v", status)
	}
	b.key, _ = age.GenerateHybridIdentity()
	b.mu.Lock()
	b.state("shop", database).LastCopy = time.Time{}
	b.mu.Unlock()
	bucket.objects = map[string][]byte{}
	b.copyIfDue(ctx, "shop", database)
	if after := b.status(ctx, "shop", database, false); len(bucket.objects) != 1 || after.CheckError != "" || after.CheckedCopy != status.CheckedCopy {
		t.Errorf("the second copy of the day: %d in the bucket, %+v", len(bucket.objects), after)
	}
	noTempLeft(t, b)
}

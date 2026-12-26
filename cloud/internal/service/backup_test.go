package service

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/axadrn/moin/cloud/internal/db"
	"github.com/axadrn/moin/cloud/internal/model"
)

type backupsTest struct {
	t       *testing.T
	ctx     context.Context
	db      *sql.DB
	store   *Store
	backups *Backups
	mails   *outbox
	space   model.Workspace
	token   string
}

func newBackupsTest(t *testing.T) *backupsTest {
	t.Helper()
	endpoint := os.Getenv("MOIN_TEST_S3")
	if endpoint == "" {
		t.Skip("set MOIN_TEST_S3 to an S3 endpoint")
	}
	database, err := db.Open(filepath.Join(t.TempDir(), "cloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	test := &backupsTest{t: t, ctx: context.Background(), db: database, store: NewStore(database), mails: &outbox{}}
	bucket := NewBucket(endpoint, "backups-test", "test", "test")
	_, err = bucket.client.CreateBucket(test.ctx, &s3.CreateBucketInput{Bucket: aws.String("backups-test")})
	if err != nil && s3ErrorCode(err) != "BucketAlreadyOwnedByYou" && s3ErrorCode(err) != "BucketAlreadyExists" {
		t.Fatal(err)
	}
	test.backups = NewBackups(test.store, bucket, test.mails)
	if test.space, err = test.store.SignIn("ada@example.com"); err != nil {
		t.Fatal(err)
	}
	if test.token, err = test.store.ConnectServer(test.space.ID, "prod"); err != nil {
		t.Fatal(err)
	}
	return test
}

func (test *backupsTest) pay(status string) {
	test.t.Helper()
	if _, err := test.store.SetBilling(test.space.ID, Billing{Status: status, Customer: "cus_1", Subscription: "sub_1"}); err != nil {
		test.t.Fatal(err)
	}
}

func put(t *testing.T, address string, body []byte) int {
	t.Helper()
	request, _ := http.NewRequest(http.MethodPut, address, bytes.NewReader(body))
	request.Header.Set("If-None-Match", "*")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	answer, _ := io.ReadAll(response.Body)
	t.Logf("PUT %d bytes: HTTP %d %s", len(body), response.StatusCode, answer)
	return response.StatusCode
}

func TestBackupUploadAndDownload(t *testing.T) {
	test := newBackupsTest(t)
	body := []byte("age-encryption.org/v1 and then the backup")
	request := BackupRequest{App: "shop", Database: "/data/app.db", MadeAt: time.Now().UTC().Truncate(time.Second), Size: int64(len(body))}

	if err := test.store.StartTrial(test.space.ID, time.Now().Add(-31*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := test.backups.Start(test.ctx, test.token, request); !errors.Is(err, ErrNotPaid) {
		t.Fatalf("a trial that is over: %v", err)
	}
	if _, err := test.backups.Start(test.ctx, test.token, BackupRequest{}); !errors.Is(err, ErrNotPaid) {
		t.Fatalf("an empty request after the trial: %v", err)
	}
	if _, err := test.backups.Start(test.ctx, "wrong", request); !errors.Is(err, ErrUnknownToken) {
		t.Fatalf("a wrong token: %v", err)
	}
	test.pay("paid")
	for _, bad := range []BackupRequest{{App: "Shop!", Database: "x", MadeAt: request.MadeAt, Size: 1}, {App: "shop", MadeAt: request.MadeAt, Size: 1}, {App: "shop", Database: "x", Size: 1}, {App: "shop", Database: "x", MadeAt: request.MadeAt}, {App: "shop", Database: "x", MadeAt: time.Now().Add(2 * time.Hour), Size: 1}} {
		if _, err := test.backups.Start(test.ctx, test.token, bad); !errors.Is(err, ErrNotABackup) {
			t.Errorf("%+v: %v", bad, err)
		}
	}

	upload, err := test.backups.Start(test.ctx, test.token, request)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := url.Parse(upload.URL)
	if signed := parsed.Query().Get("X-Amz-SignedHeaders"); !strings.Contains(signed, "content-length") || !strings.Contains(signed, "if-none-match") {
		t.Errorf("signed headers %q", signed)
	}
	if parsed.Query().Get("X-Amz-Expires") != "900" {
		t.Errorf("expires %q", parsed.Query().Get("X-Amz-Expires"))
	}
	if err := test.backups.Done(test.ctx, test.token, upload.ID); !errors.Is(err, ErrNotUploaded) {
		t.Fatalf("done before the upload: %v", err)
	}
	if status := put(t, upload.URL, append(body, "more"...)); status/100 == 2 {
		t.Logf("more bytes than signed went in: HTTP %d", status)
		if _, err := test.backups.bucket.client.DeleteObject(test.ctx, &s3.DeleteObjectInput{Bucket: aws.String("backups-test"), Key: aws.String(test.space.ID + "/" + upload.ID + ".age")}); err != nil {
			t.Fatal(err)
		}
	}
	if status := put(t, upload.URL, body); status != http.StatusOK {
		t.Fatalf("upload: HTTP %d", status)
	}
	if status := put(t, upload.URL, body); status != http.StatusPreconditionFailed {
		t.Errorf("a second upload to the same address: HTTP %d", status)
	}

	other, _ := test.store.ConnectServer(test.space.ID, "web-1")
	if err := test.backups.Done(test.ctx, other, upload.ID); !errors.Is(err, ErrBackupNotFound) {
		t.Errorf("done by another server: %v", err)
	}
	if err := test.backups.Done(test.ctx, test.token, upload.ID); err != nil {
		t.Fatal(err)
	}
	list, err := test.backups.List(test.space.ID, "prod", "shop")
	if err != nil || len(list) != 1 || list[0].ID != upload.ID || list[0].Size != int64(len(body)) || !list[0].MadeAt.Equal(request.MadeAt) {
		t.Fatalf("list = %+v, %v", list, err)
	}

	for _, at := range []time.Duration{0, -49 * time.Minute, 49 * time.Minute} {
		again := request
		again.MadeAt = request.MadeAt.Add(at)
		if _, err := test.backups.Start(test.ctx, test.token, again); !errors.Is(err, ErrTooOften) {
			t.Errorf("a backup made %s after the last: %v", at, err)
		}
	}
	next := request
	next.MadeAt = request.MadeAt.Add(51 * time.Minute)
	if _, err := test.backups.Start(test.ctx, test.token, next); err != nil {
		t.Errorf("a backup made 51 minutes after the last: %v", err)
	}
	big := BackupRequest{App: "shop", Database: "postgres-db", MadeAt: request.MadeAt, Size: BackupStorage}
	for range 2 {
		if _, err := test.backups.Start(test.ctx, test.token, big); !errors.Is(err, ErrFull) {
			t.Errorf("too big: %v", err)
		}
	}
	if len(*test.mails) != 1 || !strings.Contains((*test.mails)[0].Subject, "full") {
		t.Errorf("mails %+v", *test.mails)
	}

	address, err := test.backups.DownloadURL(test.ctx, test.space.ID, upload.ID)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if !bytes.Equal(got, body) {
		t.Errorf("downloaded %q", got)
	}
	if _, err := test.backups.DownloadURL(test.ctx, "another-workspace", upload.ID); !errors.Is(err, ErrBackupNotFound) {
		t.Errorf("a backup of another workspace: %v", err)
	}
}

func TestPrune(t *testing.T) {
	test := newBackupsTest(t)
	test.pay("paid")
	now := time.Now()
	made := func(database string, at time.Time, done bool) model.Backup {
		backup, err := test.store.NewBackup(model.Backup{WorkspaceID: test.space.ID, Server: "prod", App: "shop", Database: database, MadeAt: at, Size: 10})
		if err != nil {
			t.Fatal(err)
		}
		if done {
			if err := test.store.BackupDone(backup.ID, 10); err != nil {
				t.Fatal(err)
			}
		}
		return backup
	}
	older := made("/data/app.db", now.Add(-time.Hour), true)
	newest := made("/data/app.db", now, true)
	stuck := made("/data/app.db", now, false)
	alone := made("postgres-db", now.Add(-time.Hour), true)
	left := func() map[string]bool {
		rows, err := test.db.Query(`SELECT id FROM backups`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		found := map[string]bool{}
		for rows.Next() {
			var id string
			rows.Scan(&id)
			found[id] = true
		}
		return found
	}

	if err := test.backups.Prune(test.ctx, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := left(); len(got) != 4 {
		t.Fatalf("after an hour %v", got)
	}
	if err := test.backups.Prune(test.ctx, now.Add(KeepBackups+time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := left(); got[older.ID] || got[stuck.ID] || !got[newest.ID] || !got[alone.ID] {
		t.Fatalf("after 14 days %v: older %s, stuck %s", got, older.ID, stuck.ID)
	}

	test.pay("ended")
	if err := test.backups.Prune(test.ctx, now.Add(BackupGrace-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := left(); len(got) != 2 {
		t.Fatalf("before the grace ended %v", got)
	}
	if err := test.backups.Prune(test.ctx, now.Add(BackupGrace+time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := left(); len(got) != 0 {
		t.Fatalf("after the grace %v", got)
	}
}

func TestR2(t *testing.T) {
	endpoint := os.Getenv("BACKUPS_ENDPOINT")
	if endpoint == "" {
		t.Skip("set BACKUPS_ENDPOINT and the rest to an R2 bucket with a lock")
	}
	ctx := context.Background()
	bucket := NewBucket(endpoint, os.Getenv("BACKUPS_BUCKET"), os.Getenv("BACKUPS_ACCESS_KEY"), os.Getenv("BACKUPS_SECRET_KEY"))
	key := "test/" + time.Now().UTC().Format("20060102T150405.000000000") + ".age"
	body := []byte("age-encryption.org/v1 and the backup")
	address, err := bucket.UploadURL(ctx, key, int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	if status := put(t, address, append(body, "more"...)); status/100 == 2 {
		t.Errorf("more bytes than signed went in: HTTP %d", status)
	}
	request, _ := http.NewRequest(http.MethodPut, address, bytes.NewReader(body))
	putResp, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("an upload without If-None-Match failed: %v", err)
	}
	defer putResp.Body.Close()
	if putResp.StatusCode/100 == 2 {
		t.Errorf("an upload without If-None-Match went in: %s", putResp.Status)
	}
	if status := put(t, address, body); status != http.StatusOK {
		t.Fatalf("upload: HTTP %d", status)
	}
	if status := put(t, address, body); status != http.StatusConflict && status != http.StatusPreconditionFailed {
		t.Errorf("an overwrite: HTTP %d", status)
	}
	if size, err := bucket.Size(ctx, key); err != nil || size != int64(len(body)) {
		t.Errorf("size %d, %v", size, err)
	}
	if err := bucket.Delete(ctx, key); !errors.Is(err, errLocked) {
		t.Errorf("a delete inside the lock: %v", err)
	}
	download, err := bucket.DownloadURL(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.Get(download)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if !bytes.Equal(got, body) {
		t.Errorf("downloaded %q", got)
	}
	if _, err := bucket.Size(ctx, "test/nothing.age"); !errors.Is(err, errMissing) {
		t.Errorf("a missing object: %v", err)
	}
}

func TestStartDeletesRowOnUploadURLError(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	token, err := store.ConnectServer(space.ID, "prod")
	if err != nil {
		t.Fatal(err)
	}
	backups := NewBackups(store, NewBucket("://bad", "backups-test", "test", "test"), &outbox{})
	req := BackupRequest{App: "shop", Database: "/data/app.db", MadeAt: time.Now().UTC(), Size: 128}
	if _, err := backups.Start(t.Context(), token, req); err == nil {
		t.Fatal("expected UploadURL error with invalid endpoint")
	}
	if used, err := store.Storage(space.ID); err != nil || used != 0 {
		t.Errorf("storage after failed Start = %d, %v; want 0", used, err)
	}
	if count, err := store.BackupsSince(space.ID, time.Now().Add(-time.Hour)); err != nil || count != 0 {
		t.Errorf("backups count after failed Start = %d, %v; want 0", count, err)
	}
}

func TestPruneContinuesPastDeleteError(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetBilling(space.ID, Billing{Status: "paid", Customer: "cus_1", Subscription: "sub_1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetBilling(space.ID, Billing{Status: "ended", Customer: "cus_1", Subscription: "sub_1"}); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	bad, err := store.NewBackup(model.Backup{WorkspaceID: space.ID, Server: "prod", App: "shop", Database: "a.db", MadeAt: now.Add(-2 * time.Hour), Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	good, err := store.NewBackup(model.Backup{WorkspaceID: space.ID, Server: "prod", App: "shop", Database: "b.db", MadeAt: now.Add(-time.Hour), Size: 10})
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	deleted := map[string]bool{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/"+bad.Key()) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		mu.Lock()
		deleted[r.URL.Path] = true
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	backups := NewBackups(store, NewBucket(server.URL, "backups-test", "test", "test"), &outbox{})
	err = backups.Prune(t.Context(), now.Add(BackupGrace+time.Hour))
	if err == nil || !strings.Contains(err.Error(), bad.ID) {
		t.Fatalf("Prune err = %v, want error mentioning %s", err, bad.ID)
	}
	if _, err := store.BackupOf(space.ID, good.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("good backup after prune: err = %v, want ErrNotFound", err)
	}
	if _, err := store.BackupOf(space.ID, bad.ID); err != nil {
		t.Errorf("bad backup should remain after failed S3 delete: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !deleted["/backups-test/"+good.Key()] {
		t.Errorf("good backup was not deleted from S3: %v", deleted)
	}
}

type blockingMailer struct {
	sending chan struct{}
	release chan struct{}
}

func (b *blockingMailer) Send(_ context.Context, _ Mail) error {
	b.sending <- struct{}{}
	<-b.release
	return nil
}

func TestStartMailFullDoesNotHoldBackupLock(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)

	space1, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	token1, err := store.ConnectServer(space1.ID, "prod")
	if err != nil {
		t.Fatal(err)
	}
	space2, err := store.SignIn("bob@example.com")
	if err != nil {
		t.Fatal(err)
	}
	token2, err := store.ConnectServer(space2.ID, "prod")
	if err != nil {
		t.Fatal(err)
	}

	mailer := &blockingMailer{sending: make(chan struct{}, 1), release: make(chan struct{})}
	backups := NewBackups(store, NewBucket("http://127.0.0.1:9", "backups-test", "test", "test"), mailer)

	fullDone := make(chan error, 1)
	go func() {
		_, err := backups.Start(t.Context(), token1, BackupRequest{
			App: "shop", Database: "app.db", MadeAt: time.Now().UTC(), Size: TrialBackupStorage + 1,
		})
		fullDone <- err
	}()

	select {
	case <-mailer.sending:
	case <-time.After(2 * time.Second):
		t.Fatal("mailFull did not start")
	}

	otherDone := make(chan error, 1)
	go func() {
		_, err := backups.Start(t.Context(), token2, BackupRequest{
			App: "shop", Database: "app.db", MadeAt: time.Now().UTC(), Size: 128,
		})
		otherDone <- err
	}()

	select {
	case err := <-otherDone:
		if err != nil {
			t.Fatalf("second tenant Start failed while first tenant mailed: %v", err)
		}
	case <-time.After(2 * time.Second):
		close(mailer.release)
		t.Fatal("second tenant Start blocked on first tenant's mailFull")
	}

	close(mailer.release)
	if err := <-fullDone; !errors.Is(err, ErrFull) {
		t.Fatalf("first tenant Start err = %v, want ErrFull", err)
	}
}

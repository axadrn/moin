package daemon

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/axadrn/moin/protocol"
)

func TestTwoDeploysTakeTwoNumbers(t *testing.T) {
	journal(t)
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	a := newApps(t.TempDir())
	fromLaptop, fromBranch := a.newStart("shop"), a.newStart("shop")
	if fromLaptop.Number != 0 || fromBranch.Number != 0 {
		t.Fatalf("a number before the lock: %d %d", fromLaptop.Number, fromBranch.Number)
	}
	fromLaptop.SourceFile, fromBranch.SourceFile = filepath.Join(t.TempDir(), "none.tar.gz"), filepath.Join(t.TempDir(), "none.tar.gz")
	unlock := a.lock("shop")
	var wait sync.WaitGroup
	for _, start := range []protocol.DeployStart{fromLaptop, fromBranch} {
		wait.Go(func() {
			if _, err := a.deployHere(context.Background(), start, io.Discard); err == nil {
				t.Error("a deploy without a source worked")
			}
		})
	}
	time.Sleep(100 * time.Millisecond)
	unlock()
	wait.Wait()
	if got := a.releases("shop"); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("releases %v, want 1 and 2", got)
	}
}

func shopWithSQLite(t *testing.T) (*backups, protocol.Database) {
	t.Helper()
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	a := newApps(t.TempDir())
	file, _ := sqliteDatabase(t)
	database := protocol.Database{Path: "/data/app.db", HostPath: file}
	release := a.releaseDir("shop", 1)
	os.MkdirAll(release, 0o700)
	writeRelease(t, release, releaseJSON{Detected: protocol.Detected{Databases: []protocol.Database{database}}})
	writeState(a.appFile("shop"), App{Current: 1})
	return a.backups, database
}

type fakeBucket struct {
	mu      sync.Mutex
	objects map[string][]byte
	deleted []string
	cut     int
}

func (f *fakeBucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := strings.TrimPrefix(r.URL.Path, "/b/")
	switch {
	case r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2":
		fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><Name>b</Name><IsTruncated>false</IsTruncated>`)
		for name, body := range f.objects {
			if strings.HasPrefix(name, r.URL.Query().Get("prefix")) {
				fmt.Fprintf(w, `<Contents><Key>%s</Key><Size>%d</Size></Contents>`, name, len(body))
			}
		}
		fmt.Fprint(w, `</ListBucketResult>`)
	case r.Method == http.MethodGet && f.objects[key] == nil:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>NoSuchKey</Code><Message>The specified key does not exist.</Message></Error>`)
	case r.Method == http.MethodGet && f.cut > 0:
		f.cut--
		w.Header().Set("Content-Length", strconv.Itoa(len(f.objects[key])))
		w.Write(f.objects[key][:len(f.objects[key])/2])
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	case r.Method == http.MethodGet:
		w.Write(f.objects[key])
	case r.Method == http.MethodPut:
		f.objects[key], _ = io.ReadAll(r.Body)
	case r.Method == http.MethodDelete:
		f.deleted = append(f.deleted, path.Base(key))
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	}
}

func withFakeBucket(t *testing.T, b *backups, config Config) *fakeBucket {
	t.Helper()
	bucket := &fakeBucket{objects: map[string][]byte{}}
	server := httptest.NewServer(bucket)
	t.Cleanup(server.Close)
	config.Name, config.Bucket = "prod", &Bucket{Bucket: "b", Endpoint: server.URL, AccessKey: "k", SecretKey: "s"}
	b.configure(config)
	return bucket
}

func (f *fakeBucket) put(b *backups, database protocol.Database, id string, body []byte) {
	_, folder, _ := b.where("shop", database, b.folders()[0])
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[*copyKey(folder, protocol.Copy{ID: id}, database)] = body
}

func TestPruneKeepsTheNewestAndTheProven(t *testing.T) {
	b, database := shopWithSQLite(t)
	bucket := withFakeBucket(t, b, Config{Backups: Backups{Apps: map[string]Schedule{"shop": {Keep: "1d"}}}})
	now := time.Now().UTC()
	ages := map[string]time.Duration{"jumped": -30 * day, "hour": time.Hour, "two hours": 2 * time.Hour, "three days": 3 * day, "proven": 4 * day, "five days": 5 * day}
	ids := map[string]string{}
	for name, age := range ages {
		ids[name] = protocol.NewCopyID(now.Add(-age))
		bucket.put(b, database, ids[name], []byte("x"))
	}
	b.mu.Lock()
	b.state("shop", database).CheckedCopy = ids["proven"]
	b.mu.Unlock()
	copies, err := b.copies(context.Background(), "shop", database)
	if err != nil || len(copies) != 6 || copies[0].ID != ids["jumped"] {
		t.Fatalf("copies %+v, %v", copies, err)
	}
	if err := b.prune(context.Background(), "shop", database, copies); err != nil {
		t.Fatal(err)
	}
	slices.Sort(bucket.deleted)
	want := []string{ids["five days"] + ".db.gz.age", ids["three days"] + ".db.gz.age"}
	slices.Sort(want)
	if !slices.Equal(bucket.deleted, want) {
		t.Fatalf("deleted %v, want %v", bucket.deleted, want)
	}
}

func TestCopiesAndRestoresWaitForEachOther(t *testing.T) {
	b, database := shopWithSQLite(t)
	withFakeBucket(t, b, Config{})
	restoring, _ := tryLock(b.restoreLock("shop"), syscall.LOCK_EX)
	if _, err := b.copyNow(context.Background(), "shop", database); err == nil || !strings.Contains(err.Error(), "a restore of shop runs") {
		t.Fatalf("a copy during a restore: %v", err)
	}
	restoring()
	mark := restoreMark{ID: "r1", App: "shop", Database: database.Path, State: protocol.RestoreRunning}
	if err := b.writeRestore(mark); err != nil {
		t.Fatal(err)
	}
	if _, err := b.copyNow(context.Background(), "shop", database); err == nil {
		t.Fatal("a copy after a restore that was cut off, before it was tidied")
	}
	mark.State = protocol.RestoreDone
	if err := b.writeRestore(mark); err != nil {
		t.Fatal(err)
	}

	copying, ok := tryLock(b.restoreLock("shop"), syscall.LOCK_SH)
	alsoCopying, ok2 := tryLock(b.restoreLock("shop"), syscall.LOCK_SH)
	if !ok || !ok2 {
		t.Fatal("two copies do not share the lock")
	}
	alsoCopying()
	var said bytes.Buffer
	locked := make(chan func(), 1)
	go func() {
		unlock, _ := b.lockRestore(context.Background(), "shop", &said)
		locked <- unlock
	}()
	select {
	case <-locked:
		t.Fatal("the restore did not wait for the copy")
	case <-time.After(300 * time.Millisecond):
	}
	copying()
	(<-locked)()
	if !strings.Contains(said.String(), "waiting for a copy") {
		t.Fatalf("the restore said %q", said.String())
	}
	copying, _ = tryLock(b.restoreLock("shop"), syscall.LOCK_SH)
	defer copying()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := b.lockRestore(ctx, "shop", io.Discard); err == nil {
		t.Fatal("a cancelled restore got the lock")
	}
}

func sqliteDatabase(t *testing.T) (string, *sql.DB) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "app.db")
	db, err := sql.Open("sqlite", "file:"+file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.Exec(`CREATE TABLE notes (id INTEGER PRIMARY KEY)`)
	return file, db
}

func TestMirrorArgs(t *testing.T) {
	for _, test := range []struct {
		inspect string
		env     []string
		args    []string
		want    string
	}{
		{
			inspect: `{"Image": "sha256:aa", "Config": {"Image": "postgres:17", "Entrypoint": ["docker-entrypoint.sh"], "Cmd": ["postgres", "-c", "shared_preload_libraries=pgaudit"]}}`,
			env:     []string{"POSTGRES_PASSWORD=s3cret", "POSTGRES_USER=app"},
			want:    "run -d --name check --network none -e POSTGRES_PASSWORD -e POSTGRES_USER --entrypoint docker-entrypoint.sh sha256:aa postgres -c shared_preload_libraries=pgaudit",
		},
		{
			inspect: `{"Image": "sha256:bb", "Config": {"Entrypoint": ["sh", "-c", "exec redis-server \"$@\"", "sh"], "Cmd": ["--port", "6380"]}}`,
			args:    []string{"--appendonly", "no"},
			want:    "run -d --name check --network none --entrypoint sh sha256:bb -c exec redis-server \"$@\" sh --port 6380 --appendonly no",
		},
		{
			inspect: `{"Image": "sha256:cc", "Config": {"Entrypoint": null, "Cmd": ["mongod", "--replSet", "rs0"]}}`,
			want:    "run -d --name check --network none --entrypoint  sha256:cc mongod --replSet rs0",
		},
	} {
		var live inspected
		if err := json.Unmarshal([]byte(test.inspect), &live); err != nil {
			t.Fatal(err)
		}
		args := mirrorArgs("check", live, test.env, test.args)
		if got := strings.Join(args, " "); got != test.want {
			t.Errorf("%s\n got %s\nwant %s", test.inspect, got, test.want)
		}
		if slices.ContainsFunc(args, func(arg string) bool { return strings.Contains(arg, "s3cret") }) {
			t.Errorf("a password in the arguments: %q", args)
		}
	}
}

func writeRelease(t *testing.T, dir string, release releaseJSON) {
	t.Helper()
	if err := writeState(filepath.Join(dir, "release.json"), release); err != nil {
		t.Fatal(err)
	}
}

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
	"net/url"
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
	fromComputer, fromBranch := a.newStart("shop"), a.newStart("shop")
	if fromComputer.Number != 0 || fromBranch.Number != 0 {
		t.Fatalf("a number before the lock: %d %d", fromComputer.Number, fromBranch.Number)
	}
	fromComputer.SourceFile, fromBranch.SourceFile = filepath.Join(t.TempDir(), "none.tar.gz"), filepath.Join(t.TempDir(), "none.tar.gz")
	unlock := a.lock("shop")
	var wait sync.WaitGroup
	for _, start := range []protocol.DeployStart{fromComputer, fromBranch} {
		wait.Go(func() {
			if _, err := a.deployHere(context.Background(), newBackups(a), start, io.Discard); err == nil {
				t.Error("a deploy without a source worked")
			}
		})
	}
	time.Sleep(100 * time.Millisecond)
	unlock()
	wait.Wait()
	if got := a.deploys("shop"); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("deploys %v, want 1 and 2", got)
	}
}

func shopWithSQLite(t *testing.T) (*backups, protocol.Database) {
	t.Helper()
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	a := newApps(t.TempDir())
	file, _ := sqliteDatabase(t)
	database := protocol.Database{Path: "/data/app.db", HostPath: file, HostFolder: filepath.Dir(file)}
	deploy := a.deployDir("shop", 1)
	os.MkdirAll(deploy, 0o700)
	writeDeploy(t, deploy, deployJSON{Detected: protocol.Detected{Databases: []protocol.Database{database}}})
	writeState(a.appFile("shop"), App{Current: 1})
	return newBackups(a), database
}

type fakeBucket struct {
	mu         sync.Mutex
	objects    map[string][]byte
	copied     []string
	deleted    []string
	cut        int
	locked     bool
	failCopy   bool
	failDelete bool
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
		if source := r.Header.Get("X-Amz-Copy-Source"); source != "" {
			if f.failCopy {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			source, _ = url.PathUnescape(strings.TrimPrefix(source, "/"))
			source = strings.TrimPrefix(source, "b/")
			body, ok := f.objects[source]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>NoSuchKey</Code><Message>The specified key does not exist.</Message></Error>`)
				return
			}
			f.copied = append(f.copied, key)
			f.objects[key] = slices.Clone(body)
			fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><CopyObjectResult></CopyObjectResult>`)
			return
		}
		f.objects[key], _ = io.ReadAll(r.Body)
	case r.Method == http.MethodDelete:
		if f.locked {
			refuse(w)
			return
		}
		if f.failDelete {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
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
	_, folder, _ := b.where("shop", database)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[*backupKey(folder, id, database)] = body
}

func TestPruneKeepsTheNewestAndTheProven(t *testing.T) {
	b, database := shopWithSQLite(t)
	bucket := withFakeBucket(t, b, Config{Backups: Backups{Apps: map[string]Schedule{"shop": {Keep: "1d"}}}})
	now := time.Now().UTC()
	ages := map[string]time.Duration{"jumped": -30 * day, "hour": time.Hour, "two hours": 2 * time.Hour, "three days": 3 * day, "proven": 4 * day, "five days": 5 * day}
	ids := map[string]string{}
	for name, age := range ages {
		ids[name] = protocol.NewBackupID(now.Add(-age))
		bucket.put(b, database, ids[name], []byte("x"))
	}
	b.mu.Lock()
	b.state("shop", database).CheckedBackup = ids["proven"]
	b.mu.Unlock()
	list, err := b.list(context.Background(), "shop", database)
	if err != nil || len(list) != 6 || list[0].ID != ids["jumped"] {
		t.Fatalf("backups %+v, %v", list, err)
	}
	if err := b.prune(context.Background(), "shop", database, list); err != nil {
		t.Fatal(err)
	}
	slices.Sort(bucket.deleted)
	want := []string{ids["five days"] + ".db.gz.age", ids["three days"] + ".db.gz.age"}
	slices.Sort(want)
	if !slices.Equal(bucket.deleted, want) {
		t.Fatalf("deleted %v, want %v", bucket.deleted, want)
	}
}

func TestBackupsAndRestoresWaitForEachOther(t *testing.T) {
	b, database := shopWithSQLite(t)
	withFakeBucket(t, b, Config{})
	restoring, _ := tryLock(b.restoreLock("shop"), syscall.LOCK_EX)
	if _, err := b.backupNow(context.Background(), "shop", database); err == nil || !strings.Contains(err.Error(), "a restore of shop runs") {
		t.Fatalf("a backup during a restore: %v", err)
	}
	restoring()
	mark := restoreMark{ID: "r1", App: "shop", Database: database.Path, State: protocol.RestoreRunning}
	if err := b.writeRestore(mark); err != nil {
		t.Fatal(err)
	}
	if _, err := b.backupNow(context.Background(), "shop", database); err == nil {
		t.Fatal("a backup after a restore that was cut off, before it was tidied")
	}
	mark.State = protocol.RestoreDone
	if err := b.writeRestore(mark); err != nil {
		t.Fatal(err)
	}

	backingUp, ok := tryLock(b.restoreLock("shop"), syscall.LOCK_SH)
	alsoBackingUp, ok2 := tryLock(b.restoreLock("shop"), syscall.LOCK_SH)
	if !ok || !ok2 {
		t.Fatal("two backups do not share the lock")
	}
	alsoBackingUp()
	var said bytes.Buffer
	locked := make(chan func(), 1)
	go func() {
		unlock, _ := b.lockRestore(context.Background(), "shop", &said)
		locked <- unlock
	}()
	select {
	case <-locked:
		t.Fatal("the restore did not wait for the backup")
	case <-time.After(300 * time.Millisecond):
	}
	backingUp()
	(<-locked)()
	if !strings.Contains(said.String(), "waiting for a backup") {
		t.Fatalf("the restore said %q", said.String())
	}
	backingUp, _ = tryLock(b.restoreLock("shop"), syscall.LOCK_SH)
	defer backingUp()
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
		want    string
	}{
		{
			inspect: `{"Image": "sha256:aa", "Config": {"Image": "postgres:17", "Entrypoint": ["docker-entrypoint.sh"], "Cmd": ["postgres", "-c", "shared_preload_libraries=pgaudit"]}}`,
			env:     []string{"POSTGRES_PASSWORD=s3cret", "POSTGRES_USER=app"},
			want:    "run -d --name check --network none -e POSTGRES_PASSWORD -e POSTGRES_USER --entrypoint docker-entrypoint.sh sha256:aa postgres -c shared_preload_libraries=pgaudit",
		},
		{
			inspect: `{"Image": "sha256:bb", "Config": {"Entrypoint": ["sh", "-c", "exec mongod \"$@\"", "sh"], "Cmd": ["--port", "6380"]}}`,
			want:    "run -d --name check --network none --entrypoint sh sha256:bb -c exec mongod \"$@\" sh --port 6380",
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
		args := mirrorArgs("check", live, test.env)
		if got := strings.Join(args, " "); got != test.want {
			t.Errorf("%s\n got %s\nwant %s", test.inspect, got, test.want)
		}
		if slices.ContainsFunc(args, func(arg string) bool { return strings.Contains(arg, "s3cret") }) {
			t.Errorf("a password in the arguments: %q", args)
		}
	}
}

func writeDeploy(t *testing.T, dir string, deploy deployJSON) {
	t.Helper()
	if err := writeState(filepath.Join(dir, "deploy.json"), deploy); err != nil {
		t.Fatal(err)
	}
}

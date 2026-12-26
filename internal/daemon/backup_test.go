package daemon

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
	unlock, err := a.lockApp("shop")
	if err != nil {
		t.Fatal(err)
	}
	var ready, wait sync.WaitGroup
	nums := make(chan int, 2)
	for _, start := range []protocol.DeployStart{fromComputer, fromBranch} {
		ready.Add(1)
		wait.Go(func() {
			ready.Done()
			res, err := a.deployOnServer(context.Background(), newBackups(a), start, io.Discard)
			if err == nil {
				t.Error("a deploy without a source worked")
			}
			nums <- res.Deploy
		})
	}
	ready.Wait()
	unlock()
	wait.Wait()
	close(nums)
	var gotNums []int
	for n := range nums {
		gotNums = append(gotNums, n)
	}
	slices.Sort(gotNums)
	if !slices.Equal(gotNums, []int{1, 2}) {
		t.Fatalf("deploy numbers %v, want 1 and 2", gotNums)
	}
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
	pr, pw := io.Pipe()
	t.Cleanup(func() {
		pr.Close()
		pw.Close()
	})
	locked := make(chan func(), 1)
	go func() {
		defer pw.Close()
		unlock, _ := b.lockRestore(context.Background(), "shop", pw)
		locked <- unlock
	}()
	lineCh := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(pr).ReadString('\n')
		lineCh <- line
	}()
	var said string
	select {
	case said = <-lineCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for restore wait message")
	}
	if !strings.Contains(said, "waiting for a backup") {
		t.Fatalf("the restore said %q", said)
	}
	select {
	case <-locked:
		t.Fatal("the restore did not wait for the backup")
	default:
	}
	if check, ok := tryLock(b.restoreLock("shop"), syscall.LOCK_SH); !ok {
		t.Fatal("the restore held the lock while backup was running")
	} else {
		check()
	}
	backingUp()
	select {
	case unlock := <-locked:
		unlock()
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for restore to acquire lock")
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

func TestOtherServicesErrorsOnMissingOrCorruptCompose(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	b := newBackups(a)
	if _, err := b.otherServices("shop", "db"); err == nil {
		t.Fatal("otherServices succeeded with missing compose.json")
	}
	deployDir := a.deployDir("shop", 1)
	if err := os.MkdirAll(deployDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deployDir, "compose.json"), []byte("{bad-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.otherServices("shop", "db"); err == nil {
		t.Fatal("otherServices succeeded with corrupt compose.json")
	}

	stub := stubLoaded{}
	engine := overLive{b: b, app: "shop", database: protocol.Database{Service: "db"}, db: stub, ending: ".gz"}
	err := engine.Restore(t.Context(), source{backup: strings.NewReader("x")}, protocol.NewBackupID(time.Now()))
	if err == nil || !strings.Contains(err.Error(), "nothing changed") {
		t.Fatalf("overLive.Restore with corrupt compose.json = %v, want nothing changed", err)
	}
}

type stubLoaded struct{}

func (stubLoaded) dump(context.Context, io.Writer) error    { return errors.New("should not dump") }
func (stubLoaded) replace(context.Context, io.Reader) error { return errors.New("should not replace") }
func (stubLoaded) Size(context.Context) (int64, error)      { return 0, nil }

func TestFailedReadStatesDoesNotWipeCheckedBackup(t *testing.T) {
	dir := t.TempDir()
	key := "shop/db/app"
	want := "20260101-000000"
	if err := writeStates(dir, map[string]*state{
		key: {CheckedBackup: want, CheckedAt: time.Now().UTC().Truncate(time.Second)},
	}); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(dir, stateFile+".lock")
	if err := os.Remove(lockPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.MkdirAll(lockPath, 0o700); err != nil {
		t.Fatal(err)
	}
	b := newBackups(newApps(dir))
	if b.statesLoaded() {
		t.Fatal("backups marked loaded after failed readStates")
	}
	if err := os.RemoveAll(lockPath); err != nil {
		t.Fatal(err)
	}
	b.saveStates()

	got, err := readStates(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got[key] == nil || got[key].CheckedBackup != want {
		t.Fatalf("CheckedBackup = %+v, want %q preserved", got[key], want)
	}
}

type memoryLoaded struct {
	data         string
	replaceCalls int
}

func (m *memoryLoaded) dump(_ context.Context, w io.Writer) error {
	_, err := io.WriteString(w, m.data)
	return err
}

func (m *memoryLoaded) replace(_ context.Context, r io.Reader) error {
	m.replaceCalls++
	body, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	m.data = string(body)
	return nil
}

func (m *memoryLoaded) Size(context.Context) (int64, error) { return int64(len(m.data)), nil }

func TestOverLiveRecoverSkipsRollbackWhenSwitched(t *testing.T) {
	b, bindData, _, _ := setupFilesApp(t)
	ctx := t.Context()
	b.configure(Config{Backups: Backups{Apps: map[string]Schedule{"shop": {Files: true}}}})

	undoID := protocol.NewBackupID(time.Now().UTC())
	fromUndoID := protocol.NewBackupID(time.Now().UTC().Add(-time.Minute))
	mem := &memoryLoaded{data: "restored-v2"}
	engine := overLive{b: b, app: "shop", database: filesDatabase(), db: mem, ending: ".tar.gz"}
	if err := os.MkdirAll(filepath.Dir(engine.undoFile(undoID)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(engine.undoFile(undoID), []byte("old-v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(engine.undoFile(fromUndoID), []byte("older-v0"), 0o600); err != nil {
		t.Fatal(err)
	}

	mark := restoreMark{
		ID:       "r-switched",
		App:      "shop",
		Database: protocol.DatabaseFiles,
		Undo:     undoID,
		From:     fromUndoID,
		State:    restoreSwitched,
	}
	switched, err := engine.Recover(ctx, mark)
	if err != nil || !switched {
		t.Fatalf("Recover(switched) = (%v, %v), want (true, nil)", switched, err)
	}
	if mem.replaceCalls != 0 || mem.data != "restored-v2" {
		t.Fatalf("Recover overwrote restored data: calls=%d data=%q", mem.replaceCalls, mem.data)
	}
	if !exists(engine.undoFile(undoID)) {
		t.Fatal("Recover deleted new undo file")
	}
	if exists(engine.undoFile(fromUndoID)) {
		t.Fatal("Recover did not clean up fromUndo file")
	}

	notePath := filepath.Join(bindData, "note.txt")
	if err := os.WriteFile(notePath, []byte("old-before-restore"), 0o644); err != nil {
		t.Fatal(err)
	}
	filesEng := newFilesEngine(b, "shop", filesDatabase())
	var oldArchive bytes.Buffer
	if err := filesEng.Backup(ctx, &oldArchive); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notePath, []byte("restored-final"), 0o644); err != nil {
		t.Fatal(err)
	}
	undo2 := protocol.NewBackupID(time.Now().UTC().Add(time.Second))
	if err := os.WriteFile(filesEng.undoFile(undo2), oldArchive.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	mark2 := restoreMark{
		ID:       "r-switched-full",
		App:      "shop",
		Database: protocol.DatabaseFiles,
		Undo:     undo2,
		State:    restoreSwitched,
	}
	if err := b.writeRestore(mark2); err != nil {
		t.Fatal(err)
	}
	b.recover(ctx)

	gotBody, err := os.ReadFile(notePath)
	if err != nil || string(gotBody) != "restored-final" {
		t.Fatalf("after recover on switched mark: note.txt = %q, %v; want restored-final", gotBody, err)
	}
	gotMark, ok, err := b.readRestore(mark2.ID)
	if err != nil || !ok || gotMark.State != protocol.RestoreDone {
		t.Fatalf("mark after recover = %+v, ok=%v, err=%v; want done", gotMark, ok, err)
	}
}

func TestOverLiveRestoreMarksSwitchedBeforeDeletingFromUndo(t *testing.T) {
	b, _, _, _ := setupFilesApp(t)
	ctx := t.Context()

	fromID := protocol.NewBackupID(time.Now().UTC().Add(-time.Minute))
	keepID := protocol.NewBackupID(time.Now().UTC())
	mem := &memoryLoaded{data: "current"}
	engine := overLive{b: b, app: "shop", database: filesDatabase(), db: mem, ending: ".dat"}
	if err := os.MkdirAll(filepath.Dir(engine.undoFile(fromID)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(engine.undoFile(fromID), []byte("previous"), 0o600); err != nil {
		t.Fatal(err)
	}
	mark := restoreMark{
		ID:       "r-mark-switched",
		App:      "shop",
		Database: protocol.DatabaseFiles,
		Undo:     keepID,
		From:     fromID,
		State:    protocol.RestoreRunning,
	}
	if err := b.writeRestore(mark); err != nil {
		t.Fatal(err)
	}
	if err := engine.Restore(ctx, source{undo: fromID}, keepID); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	gotMark, ok, err := b.readRestore(mark.ID)
	if err != nil || !ok || gotMark.State != restoreSwitched {
		t.Fatalf("mark after Restore = %+v, ok=%v, err=%v; want switched", gotMark, ok, err)
	}
	if mem.data != "previous" {
		t.Fatalf("restored data = %q, want previous", mem.data)
	}
	if exists(engine.undoFile(fromID)) {
		t.Fatal("from.undo was not deleted after switched state was saved")
	}
}

func TestRecoverSkipsMarkFinishedBeforeLock(t *testing.T) {
	b, bindData, _, _ := setupFilesApp(t)
	ctx := t.Context()
	b.configure(Config{Backups: Backups{Apps: map[string]Schedule{"shop": {Files: true}}}})

	notePath := filepath.Join(bindData, "note.txt")
	if err := os.WriteFile(notePath, []byte("old-before-restore"), 0o644); err != nil {
		t.Fatal(err)
	}
	filesEng := newFilesEngine(b, "shop", filesDatabase())
	var oldArchive bytes.Buffer
	if err := filesEng.Backup(ctx, &oldArchive); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notePath, []byte("completed-restore"), 0o644); err != nil {
		t.Fatal(err)
	}
	undoID := protocol.NewBackupID(time.Now().UTC())
	if err := os.MkdirAll(filepath.Dir(filesEng.undoFile(undoID)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filesEng.undoFile(undoID), oldArchive.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	mark := restoreMark{
		ID:         "r-already-done",
		App:        "shop",
		Database:   protocol.DatabaseFiles,
		Undo:       undoID,
		State:      protocol.RestoreDone,
		FinishedAt: &now,
	}
	if err := b.writeRestore(mark); err != nil {
		t.Fatal(err)
	}

	b.recoverMark(ctx, mark.ID)

	gotBody, err := os.ReadFile(notePath)
	if err != nil || string(gotBody) != "completed-restore" {
		t.Fatalf("recoverMark rolled back a finished restore: note.txt = %q, %v", gotBody, err)
	}
	gotMark, ok, err := b.readRestore(mark.ID)
	if err != nil || !ok || gotMark.State != protocol.RestoreDone {
		t.Fatalf("mark = %+v, ok=%v, err=%v; want done", gotMark, ok, err)
	}
}

func TestRestoreAndRecoverKeepStoppedAppStopped(t *testing.T) {
	b, bindData, _, _ := setupFilesApp(t)
	ctx := t.Context()
	a := b.apps
	if err := a.change("shop", func(state *App) error {
		state.Stopped = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(t.TempDir(), "docker.log")
	fakeCommand(t, "docker", `printf '%s\n' "$*" >> "`+logFile+`"
exit 0`)

	start, err := a.stopServices(ctx, "shop", "web")
	if err != nil {
		t.Fatalf("stopServices: %v", err)
	}
	if err := start(); err != nil {
		t.Fatalf("start after stopServices: %v", err)
	}
	logged, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(logged), "stop web") {
		t.Fatalf("docker log = %q, want stop web", logged)
	}
	if strings.Contains(string(logged), " start") {
		t.Fatalf("stopServices started a stopped app: %q", logged)
	}

	if err := os.WriteFile(logFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	b.configure(Config{Backups: Backups{Apps: map[string]Schedule{"shop": {Files: true}}}})
	if err := os.WriteFile(filepath.Join(bindData, "note.txt"), []byte("restored"), 0o644); err != nil {
		t.Fatal(err)
	}
	undoID := protocol.NewBackupID(time.Now().UTC())
	filesEng := newFilesEngine(b, "shop", filesDatabase())
	if err := os.MkdirAll(filepath.Dir(filesEng.undoFile(undoID)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filesEng.undoFile(undoID), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	mark := restoreMark{
		ID:       "r-stopped-app",
		App:      "shop",
		Database: protocol.DatabaseFiles,
		Undo:     undoID,
		State:    restoreSwitched,
	}
	if err := b.writeRestore(mark); err != nil {
		t.Fatal(err)
	}
	b.recoverRestore(ctx, mark)

	logged, err = os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(logged), " start") {
		t.Fatalf("recoverRestore started a stopped app: %q", logged)
	}
	gotMark, ok, err := b.readRestore(mark.ID)
	if err != nil || !ok || gotMark.State != protocol.RestoreDone {
		t.Fatalf("mark = %+v, ok=%v, err=%v; want done", gotMark, ok, err)
	}
	if !a.stoppedOnPurpose("shop") {
		t.Fatal("shop lost Stopped flag after restore recovery")
	}
}

func TestDeployRefusedWhileRestoreInProgress(t *testing.T) {
	b, database := shopWithSQLite(t)
	mark := restoreMark{ID: "r-deploy-block", App: "shop", Database: database.Path, State: protocol.RestoreRunning}
	if err := b.writeRestore(mark); err != nil {
		t.Fatal(err)
	}
	deploy := protocol.DeployStart{App: "shop"}
	_, err := b.apps.runDeploy(context.Background(), b, &deploy, func(string, ...any) {})
	if err == nil || !strings.Contains(err.Error(), "restore") {
		t.Fatalf("runDeploy during running restore = %v, want restore error", err)
	}
	b.finish(mark, nil)
	if b.restoring("shop") {
		t.Fatal("shop still marked restoring after finish")
	}
}

func TestRemoveAppClearsCutOffRestoreMark(t *testing.T) {
	b, database := shopWithSQLite(t)
	fakeCommand(t, "docker", "exit 0")
	ctx := context.Background()

	running := restoreMark{ID: "r-rm-running", App: "shop", Database: database.Path, State: protocol.RestoreRunning}
	switched := restoreMark{ID: "r-rm-switched", App: "shop", Database: database.Path, State: restoreSwitched}
	for _, mark := range []restoreMark{running, switched} {
		if err := b.writeRestore(mark); err != nil {
			t.Fatal(err)
		}
	}
	if !b.restoring("shop") {
		t.Fatal("shop should be restoring before remove")
	}

	if _, err := b.apps.remove(ctx, "shop"); err != nil {
		t.Fatalf("remove shop = %v", err)
	}
	if b.restoring("shop") {
		t.Fatal("shop still marked restoring after remove")
	}
	for _, id := range []string{running.ID, switched.ID} {
		got, ok, err := b.readRestore(id)
		if err != nil || !ok || got.State != protocol.RestoreFailed || got.FinishedAt == nil {
			t.Fatalf("mark %s after remove = %+v, ok=%v, err=%v; want failed", id, got, ok, err)
		}
	}

	deploy := protocol.DeployStart{App: "shop", SourceFile: filepath.Join(t.TempDir(), "missing.tar.gz")}
	_, err := b.apps.runDeploy(ctx, b, &deploy, func(string, ...any) {})
	if deploy.Number != 1 {
		t.Fatalf("fresh deploy after remove did not pass restore guard: number=%d err=%v", deploy.Number, err)
	}
	if err != nil && strings.Contains(err.Error(), "restore") {
		t.Fatalf("fresh deploy after remove hit restore error: %v", err)
	}
}

func TestRecoverFinishesMarkWhenDatabaseRemoved(t *testing.T) {
	b, database := shopWithSQLite(t)
	fakeCommand(t, "docker", "exit 0")
	ctx := context.Background()

	mark := restoreMark{ID: "r-gone-db", App: "shop", Database: database.Path, State: protocol.RestoreRunning}
	if err := b.writeRestore(mark); err != nil {
		t.Fatal(err)
	}
	writeDeploy(t, b.apps.deployDir("shop", 1), deployJSON{})

	b.recover(ctx)

	if b.restoring("shop") {
		t.Fatal("shop still marked restoring after recover on removed database")
	}
	got, ok, err := b.readRestore(mark.ID)
	if err != nil || !ok || got.State != protocol.RestoreFailed || got.FinishedAt == nil {
		t.Fatalf("mark after recover = %+v, ok=%v, err=%v; want failed", got, ok, err)
	}

	filesMark := restoreMark{ID: "r-gone-files", App: "shop", Database: protocol.DatabaseFiles, State: restoreSwitched}
	if err := b.writeRestore(filesMark); err != nil {
		t.Fatal(err)
	}
	b.configure(Config{})
	b.recover(ctx)
	if b.restoring("shop") {
		t.Fatal("shop still marked restoring after recover with files backups disabled")
	}
	gotFiles, ok, err := b.readRestore(filesMark.ID)
	if err != nil || !ok || gotFiles.State != protocol.RestoreDone || gotFiles.FinishedAt == nil {
		t.Fatalf("files mark after recover = %+v, ok=%v, err=%v; want done", gotFiles, ok, err)
	}

	goneAppFiles := restoreMark{ID: "r-gone-app-files", App: "removed-app", Database: protocol.DatabaseFiles, State: protocol.RestoreRunning}
	if err := b.writeRestore(goneAppFiles); err != nil {
		t.Fatal(err)
	}
	b.recover(ctx)
	gotGoneApp, ok, err := b.readRestore(goneAppFiles.ID)
	if err != nil || !ok || gotGoneApp.State != protocol.RestoreFailed || gotGoneApp.FinishedAt == nil {
		t.Fatalf("removed app files mark after recover = %+v, ok=%v, err=%v; want failed", gotGoneApp, ok, err)
	}

	deploy := protocol.DeployStart{App: "shop", SourceFile: filepath.Join(t.TempDir(), "missing.tar.gz")}
	_, err = b.apps.runDeploy(ctx, b, &deploy, func(string, ...any) {})
	if deploy.Number != 2 {
		t.Fatalf("deploy after recover did not pass restore guard: number=%d err=%v", deploy.Number, err)
	}
	if err != nil && strings.Contains(err.Error(), "restore") {
		t.Fatalf("deploy after recover hit restore error: %v", err)
	}
}

func TestRecoverGivesUpWhenPostgresContainerCannotStart(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	fakeCommand(t, "docker", "exit 0")
	ctx := context.Background()

	a := newApps(t.TempDir())
	database := protocol.Database{Path: "/var/lib/postgresql/data", Kind: protocol.DatabasePostgres, Service: "db"}
	deployDir := a.deployDir("shop", 1)
	if err := os.MkdirAll(deployDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeDeploy(t, deployDir, deployJSON{Detected: protocol.Detected{Databases: []protocol.Database{database}}})
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	b := newBackups(a)

	mark := restoreMark{ID: "r-pg-dead", App: "shop", Database: database.Path, State: protocol.RestoreRunning}
	if err := b.writeRestore(mark); err != nil {
		t.Fatal(err)
	}
	for try := 1; try < maxRecoverTries; try++ {
		b.recover(ctx)
		if !b.restoring("shop") {
			t.Fatalf("recover gave up early on try %d", try)
		}
	}
	b.recover(ctx)
	if b.restoring("shop") {
		t.Fatal("shop still marked restoring after maxRecoverTries failed recoveries")
	}
	got, ok, err := b.readRestore(mark.ID)
	if err != nil || !ok || got.State != protocol.RestoreFailed || got.FinishedAt == nil || !strings.Contains(got.Error, "check the app's data") {
		t.Fatalf("mark after giving up = %+v, ok=%v, err=%v; want failed", got, ok, err)
	}

	deploy := protocol.DeployStart{App: "shop", SourceFile: filepath.Join(t.TempDir(), "missing.tar.gz")}
	_, err = a.runDeploy(ctx, b, &deploy, func(string, ...any) {})
	if deploy.Number != 2 {
		t.Fatalf("deploy after giving up did not pass restore guard: number=%d err=%v", deploy.Number, err)
	}
	if err != nil && strings.Contains(err.Error(), "restore") {
		t.Fatalf("deploy after giving up hit restore error: %v", err)
	}
}

func TestCloudOnlyPrunesAndListsUndos(t *testing.T) {
	journal(t)
	b, database := shopWithSQLite(t)
	cloud := newFakeCloud(t)
	b.configure(Config{
		Name:    "prod",
		Cloud:   &cloud.config,
		Backups: Backups{Apps: map[string]Schedule{"shop": {Keep: "1d"}}},
	})
	now := time.Now().UTC()
	oldUndo := protocol.NewBackupID(now.Add(-5 * day))
	recentUndo := protocol.NewBackupID(now.Add(-time.Hour))
	for _, id := range []string{oldUndo, recentUndo} {
		if err := os.WriteFile(undoFile(database.HostPath, id), []byte("undo"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	ctx := context.Background()
	before := b.status(ctx, "shop", database, true)
	if len(before.Undos) != 2 {
		t.Fatalf("status undos on cloud-only server = %+v, want 2", before.Undos)
	}
	if err := b.backupDue(ctx, "shop", database, time.Hour); err != nil {
		t.Fatalf("backupDue on cloud-only server = %v", err)
	}
	after := b.status(ctx, "shop", database, true)
	if len(after.Undos) != 1 || after.Undos[0].ID != recentUndo {
		t.Fatalf("status undos after cloud-only backupDue = %+v, want only %s", after.Undos, recentUndo)
	}
}

func TestRecoverRetriesUnreadableDeployState(t *testing.T) {
	b, database := shopWithSQLite(t)
	logFile := filepath.Join(t.TempDir(), "docker.log")
	fakeCommand(t, "docker", `printf '%s\n' "$*" >> "`+logFile+`"
exit 0`)
	ctx := context.Background()

	undoID := protocol.NewBackupID(time.Now().UTC())
	aside := undoFile(database.HostPath, undoID)
	if err := os.Link(database.HostPath, aside); err != nil {
		t.Fatal(err)
	}
	mark := restoreMark{ID: "r-unreadable-deploy", App: "shop", Database: database.Path, Undo: undoID, State: protocol.RestoreRunning}
	if err := b.writeRestore(mark); err != nil {
		t.Fatal(err)
	}

	deployFile := filepath.Join(b.apps.deployDir("shop", 1), "deploy.json")
	savedDeploy, err := os.ReadFile(deployFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(deployFile); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(deployFile, 0o700); err != nil {
		t.Fatal(err)
	}

	for try := 1; try < maxRecoverTries; try++ {
		b.recover(ctx)
		if !b.restoring("shop") {
			t.Fatalf("recover finished mark early on try %d with unreadable deploy.json", try)
		}
		got, ok, err := b.readRestore(mark.ID)
		if err != nil || !ok || got.State != protocol.RestoreRunning || got.FinishedAt != nil {
			t.Fatalf("mark on try %d = %+v, ok=%v, err=%v; want running", try, got, ok, err)
		}
	}
	if logged, _ := os.ReadFile(logFile); strings.Contains(string(logged), " start") {
		t.Fatalf("recover started app while deploy.json was unreadable: %q", logged)
	}
	if !exists(aside) {
		t.Fatal("aside removed before deploy.json became readable")
	}

	if err := os.Remove(deployFile); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(deployFile, savedDeploy, 0o600); err != nil {
		t.Fatal(err)
	}

	b.recover(ctx)
	if b.restoring("shop") {
		t.Fatal("shop still restoring after deploy.json became readable")
	}
	if exists(aside) {
		t.Fatal("aside not cleaned up after deploy.json became readable")
	}
	got, ok, err := b.readRestore(mark.ID)
	if err != nil || !ok || got.State != protocol.RestoreFailed || got.FinishedAt == nil || !strings.Contains(got.Error, "before the switch") {
		t.Fatalf("mark after recovery = %+v, ok=%v, err=%v; want cut off before the switch", got, ok, err)
	}
	if logged, _ := os.ReadFile(logFile); !strings.Contains(string(logged), " start") {
		t.Fatalf("recover did not start app after succeeding: %q", logged)
	}
}

func TestRecoverRollsBackRunningFilesWhenDisabled(t *testing.T) {
	b, bindData, _, _ := setupFilesApp(t)
	ctx := t.Context()

	notePath := filepath.Join(bindData, "note.txt")
	if err := os.WriteFile(notePath, []byte("before-restore"), 0o644); err != nil {
		t.Fatal(err)
	}
	filesEng := newFilesEngine(b, "shop", filesDatabase())
	var oldArchive bytes.Buffer
	if err := filesEng.Backup(ctx, &oldArchive); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(notePath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bindData, "partial.tmp"), []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}
	undoID := protocol.NewBackupID(time.Now().UTC())
	if err := os.MkdirAll(filepath.Dir(filesEng.undoFile(undoID)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filesEng.undoFile(undoID), oldArchive.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	b.configure(Config{})
	mark := restoreMark{ID: "r-files-disabled", App: "shop", Database: protocol.DatabaseFiles, Undo: undoID, State: protocol.RestoreRunning}
	if err := b.writeRestore(mark); err != nil {
		t.Fatal(err)
	}
	b.recover(ctx)

	if b.restoring("shop") {
		t.Fatal("shop still restoring after files rollback")
	}
	gotBody, err := os.ReadFile(notePath)
	if err != nil || string(gotBody) != "before-restore" {
		t.Fatalf("note.txt after rollback = %q, %v; want before-restore", gotBody, err)
	}
	if exists(filepath.Join(bindData, "partial.tmp")) {
		t.Fatal("partial.tmp survived files rollback")
	}
	if exists(filesEng.undoFile(undoID)) {
		t.Fatal("undo archive survived files rollback")
	}
	gotMark, ok, err := b.readRestore(mark.ID)
	if err != nil || !ok || gotMark.State != protocol.RestoreFailed || gotMark.FinishedAt == nil || !strings.Contains(gotMark.Error, "before the switch") {
		t.Fatalf("mark after files rollback = %+v, ok=%v, err=%v; want cut off before the switch", gotMark, ok, err)
	}
}

func TestRecoverDoesNotStartAppBetweenRetries(t *testing.T) {
	b, database := shopWithSQLite(t)
	logFile := filepath.Join(t.TempDir(), "docker.log")
	fakeCommand(t, "docker", `printf '%s\n' "$*" >> "`+logFile+`"
exit 0`)
	ctx := context.Background()

	undoID := protocol.NewBackupID(time.Now().UTC())
	aside := undoFile(database.HostPath, undoID)
	if err := os.Link(database.HostPath, aside); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(aside+"-wal", []byte("orig-wal"), 0o600); err != nil {
		t.Fatal(err)
	}
	blocker := database.HostPath + "-wal"
	if err := os.Mkdir(blocker, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocker, "hold"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	mark := restoreMark{ID: "r-retry-no-start", App: "shop", Database: database.Path, Undo: undoID, State: protocol.RestoreRunning}
	if err := b.writeRestore(mark); err != nil {
		t.Fatal(err)
	}
	for try := 1; try < maxRecoverTries; try++ {
		b.recover(ctx)
		if !b.restoring("shop") {
			t.Fatalf("recover gave up early on try %d", try)
		}
		logged, _ := os.ReadFile(logFile)
		if strings.Contains(string(logged), " start") {
			t.Fatalf("recover started app after failed try %d: %q", try, logged)
		}
	}

	if err := os.RemoveAll(blocker); err != nil {
		t.Fatal(err)
	}
	b.recover(ctx)
	if b.restoring("shop") {
		t.Fatal("shop still restoring after blocker removed")
	}
	gotWal, err := os.ReadFile(database.HostPath + "-wal")
	if err != nil || string(gotWal) != "orig-wal" {
		t.Fatalf("live-wal = %q, %v; want orig-wal", gotWal, err)
	}
	logged, _ := os.ReadFile(logFile)
	if !strings.Contains(string(logged), " start") {
		t.Fatalf("recover did not start app after succeeding: %q", logged)
	}
}

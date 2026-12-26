//go:build docker

package daemon

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	"github.com/axadrn/moin/protocol"
)

type backupTest struct {
	t        *testing.T
	ctx      context.Context
	a        *apps
	b        *backups
	app      string
	bucket   *Bucket
	database protocol.Database
	yours    *age.HybridIdentity
}

func newBackupTest(t *testing.T, app string, compose map[string]any, database protocol.Database) *backupTest {
	t.Helper()
	endpoint := os.Getenv("MOIN_TEST_S3")
	if endpoint == "" {
		t.Skip("set MOIN_TEST_S3 to an S3 endpoint")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	t.Cleanup(cancel)
	test := &backupTest{t: t, ctx: ctx, app: app, database: database}
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	test.a = newApps(t.TempDir())
	test.b = newBackups(test.a)
	deploy := test.a.deployDir(app, 1)
	os.MkdirAll(deploy, 0o700)
	saveJSON(filepath.Join(deploy, "compose.json"), compose)
	writeDeploy(t, deploy, deployJSON{Detected: protocol.Detected{Databases: []protocol.Database{database}}})
	writeState(test.a.appFile(app), App{Current: 1})
	composeJSON := test.a.composeJSON(app)
	down := func() { exec.Command("docker", "compose", "-p", app, "-f", composeJSON, "down", "-v").Run() }
	down()
	t.Cleanup(down)
	if out, err := exec.CommandContext(ctx, "docker", "compose", "-p", app, "-f", composeJSON, "up", "-d").CombinedOutput(); err != nil {
		t.Fatalf("compose up: %v %s", err, out)
	}
	test.bucket = &Bucket{Endpoint: endpoint, Region: "us-east-1", Bucket: "moin-test", Path: fmt.Sprintf("run-%d", time.Now().UnixNano()), AccessKey: "x", SecretKey: "y"}
	if _, err := s3Client(test.bucket).CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("moin-test")}); err != nil {
		var owned *types.BucketAlreadyOwnedByYou
		var exists *types.BucketAlreadyExists
		var apiErr smithy.APIError
		already := errors.As(err, &owned) || errors.As(err, &exists) ||
			(errors.As(err, &apiErr) && (apiErr.ErrorCode() == "BucketAlreadyOwnedByYou" || apiErr.ErrorCode() == "BucketAlreadyExists"))
		if !already {
			t.Fatalf("create test bucket at %s: %v", endpoint, err)
		}
	}
	yours, _ := age.GenerateHybridIdentity()
	test.yours = yours
	test.b.configure(Config{Name: "prod", Bucket: test.bucket, BackupKey: &BackupKey{Public: yours.Recipient().String()}, Backups: Backups{Apps: map[string]Schedule{app: {Every: "15m", Keep: "1d"}}}})
	t.Cleanup(func() { test.b.configure(Config{}) })
	return test
}

func (test *backupTest) backupNow() protocol.Backup {
	test.t.Helper()
	time.Sleep(1100 * time.Millisecond)
	if err := test.b.backupDue(test.ctx, test.app, test.database, 0); err != nil {
		test.t.Fatalf("the backup failed: %v", err)
	}
	return test.list()[0]
}

func (test *backupTest) list() []protocol.Backup {
	test.t.Helper()
	list, err := test.b.list(test.ctx, test.app, test.database)
	if err != nil {
		test.t.Fatal(err)
	}
	return list
}

func (test *backupTest) restore(request protocol.BackupRestore) restoreMark {
	test.t.Helper()
	request.ID, request.App, request.Database = fmt.Sprintf("r%d", time.Now().UnixNano()), test.app, test.database.Path
	undo, _ := test.b.restore(test.ctx, request, io.Discard)
	mark := test.stateOf(request.ID)
	if mark.Undo != undo {
		test.t.Fatalf("the restore named the undo %q, its mark %q", undo, mark.Undo)
	}
	return mark
}

func (test *backupTest) stateOf(id string) restoreMark {
	test.t.Helper()
	for _, mark := range test.b.marks() {
		if mark.ID == id {
			return mark
		}
	}
	test.t.Fatalf("no state of the restore %s", id)
	return restoreMark{}
}

func (test *backupTest) running() bool {
	out, err := exec.Command("docker", "compose", "-p", test.app, "-f", test.a.composeJSON(test.app), "ps", "-a", "--format", "{{.State}}").CombinedOutput()
	trimmed := strings.TrimSpace(string(out))
	var states []string
	if trimmed != "" {
		states = strings.Split(trimmed, "\n")
	}
	ok := err == nil && len(states) > 0
	for _, state := range states {
		if strings.TrimSpace(state) != "running" {
			ok = false
			break
		}
	}
	if ok {
		return true
	}
	test.t.Helper()
	psOut, psErr := exec.Command("docker", "compose", "-p", test.app, "-f", test.a.composeJSON(test.app), "ps", "-a").CombinedOutput()
	test.t.Logf("running(%s) failed: states err=%v out=%q; ps -a err=%v out=%s", test.app, err, string(out), psErr, string(psOut))
	idsOut, idsErr := exec.Command("docker", "ps", "-a", "-q", "--filter", "label=com.docker.compose.project="+test.app).CombinedOutput()
	ids := strings.Fields(string(idsOut))
	if idsErr != nil || len(ids) == 0 {
		test.t.Logf("running(%s) containers: err=%v out=%q", test.app, idsErr, string(idsOut))
		return false
	}
	args := append([]string{"inspect", "-f", "{{.Name}} {{json .State}}"}, ids...)
	inspectOut, inspectErr := exec.Command("docker", args...).CombinedOutput()
	test.t.Logf("running(%s) inspect: err=%v out=%s", test.app, inspectErr, string(inspectOut))
	return false
}

func (test *backupTest) putBroken() {
	test.t.Helper()
	_, folder, _ := test.b.where(test.app, test.database)
	key := folder + "/" + protocol.BackupFile(protocol.NewBackupID(time.Now().Add(time.Minute)), test.database.Kind)
	var body bytes.Buffer
	encrypted, err := test.b.encrypt(&body)
	if err != nil {
		test.t.Fatal(err)
	}
	zipped := gzip.NewWriter(encrypted)
	zipped.Write([]byte("this is not a database at all, but it is long enough to look like one"))
	zipped.Close()
	encrypted.Close()
	if _, err := s3Client(test.bucket).PutObject(test.ctx, &s3.PutObjectInput{Bucket: aws.String("moin-test"), Key: aws.String(key), Body: bytes.NewReader(body.Bytes())}); err != nil {
		test.t.Fatal(err)
	}
}

func (test *backupTest) check() string {
	test.t.Helper()
	before := time.Now().Add(-time.Second)
	test.b.check(test.ctx, test.app, test.database)
	test.b.saveStates()
	fresh := newBackups(test.a)
	status := fresh.status(test.ctx, test.app, test.database, false)
	if status.CheckedAt == nil || status.CheckedAt.Before(before) {
		test.t.Fatalf("the check was not written down: %+v", status)
	}
	fresh.load = test.b.load
	if status.CheckError == "" && status.CheckedBackup != test.list()[0].ID {
		test.t.Fatalf("the check proved %q, not the newest backup", status.CheckedBackup)
	}
	return status.CheckError
}

func TestBackupSQLite(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0o777)
	live := filepath.Join(dir, "app.db")
	app := fmt.Sprintf("bk-sqlite-%d", time.Now().UnixNano()%1e6)
	compose := map[string]any{"services": map[string]any{"web": map[string]any{"image": "alpine:latest", "command": []string{"sleep", "infinity"}, "init": true}}}
	test := newBackupTest(t, app, compose, protocol.Database{Path: "/data/app.db", HostPath: live, HostFolder: dir})
	open := func() *sql.DB {
		t.Helper()
		db, err := sql.Open("sqlite", "file:"+live+"?_pragma=journal_mode(wal)&_pragma=busy_timeout(5000)")
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	write := func(sql string) {
		t.Helper()
		db := open()
		defer db.Close()
		if _, err := db.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	rows := func() string {
		t.Helper()
		db := open()
		defer db.Close()
		var list string
		if err := db.QueryRow(`SELECT coalesce(group_concat(body, ','), '') FROM (SELECT body FROM notes ORDER BY id)`).Scan(&list); err != nil {
			t.Fatal(err)
		}
		return list
	}
	write(`CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT)`)

	write(`INSERT INTO notes (body) VALUES ('a'), ('b')`)
	test.b.tick(test.ctx)
	if list := test.list(); len(list) != 1 {
		t.Fatalf("the first backup: %+v", list)
	}
	if status := test.b.status(test.ctx, app, test.database, false); status.CheckedBackup != test.list()[0].ID || status.CheckError != "" {
		t.Fatalf("the first check: %+v", status)
	}
	test.encryptedForBoth(test.list()[0])
	test.b.tick(test.ctx)
	if list := test.list(); len(list) != 1 {
		t.Fatalf("a backup before its time: %+v", list)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(test.a.tempDir(), tempName("backup-*"))); len(leftovers) != 0 {
		t.Fatalf("the temp file stayed: %v", leftovers)
	}
	first := test.list()[0]
	write(`INSERT INTO notes (body) VALUES ('c')`)
	second := test.backupNow()

	_, folder, _ := test.b.where(app, test.database)
	old := protocol.NewBackupID(time.Now().Add(-3 * day))
	s3Client(test.bucket).PutObject(test.ctx, &s3.PutObjectInput{Bucket: aws.String("moin-test"), Key: aws.String(folder + "/" + protocol.BackupFile(old, test.database.Kind)), Body: strings.NewReader("old")})
	if listed := test.list(); listed[len(listed)-1].ID != old {
		t.Fatalf("an old backup is not listed: %+v", listed)
	}
	write(`INSERT INTO notes (body) VALUES ('d')`)
	third := test.backupNow()
	for _, backup := range test.list() {
		if backup.ID == old {
			t.Fatal("the old backup stayed")
		}
	}
	if err := test.b.prune(test.ctx, app, test.database, []protocol.Backup{{ID: old, At: time.Now().Add(-3 * day)}}); err != nil {
		t.Fatal(err)
	}

	if state := test.restore(protocol.BackupRestore{Backup: first.ID}); state.State != protocol.RestoreDone {
		t.Fatalf("restore to the first backup: %+v", state)
	}
	if got, up := rows(), test.running(); got != "a,b" || !up {
		t.Fatalf("after the restore: %q, running %v", got, up)
	}
	undos, _ := test.b.engine(app, test.database).Undos(test.ctx)
	if len(undos) != 1 {
		t.Fatalf("undos %+v", undos)
	}
	if state := test.restore(protocol.BackupRestore{Undo: undos[0].ID}); state.State != protocol.RestoreDone {
		t.Fatalf("undo: %+v", state)
	}
	if got := rows(); got != "a,b,c,d" {
		t.Fatalf("after the undo: %q", got)
	}

	for _, when := range []string{"before", "after"} {
		want := rows()
		if when == "after" {
			want = "a,b,c"
		}
		state := test.killedDuringSQLiteRestore(second.ID, when == "after")
		if got, up := rows(), test.running(); got != want || !up || integrityCheck(test.ctx, live) != nil {
			t.Fatalf("crash %s: %q, running %v", when, got, up)
		}
		if when == "after" && state.State != protocol.RestoreDone || when == "before" && (state.State != protocol.RestoreFailed || !strings.Contains(state.Error, "as it was before")) {
			t.Fatalf("crash %s: %+v", when, state)
		}
		if exists(live + ".moin-restore") {
			t.Fatalf("crash %s left the restore", when)
		}
	}
	at := time.Now().UTC().Truncate(time.Second)
	one, err1 := test.b.backup(test.ctx, app, test.database, protocol.NewBackupID(at))
	two, err2 := test.b.backup(test.ctx, app, test.database, protocol.NewBackupID(at))
	if err1 != nil || err2 != nil || one == two {
		t.Fatalf("two backups in one second: %s %s %v %v", one, two, err1, err2)
	}
	unlockRestore, _ := tryFileLock(test.b.restoreLock(app))
	if _, err := test.b.backupNow(test.ctx, app, test.database); err == nil || !strings.Contains(err.Error(), "a restore of") {
		t.Fatalf("a backup during a restore: %v", err)
	}
	unlockRestore()
	marks := len(test.b.marks())
	for _, request := range []protocol.BackupRestore{{Backup: "20200101T000000Z-123456"}, {Undo: "20200101T000000Z-123456"}} {
		request.ID, request.App = "nothing", app
		if _, err := test.b.restore(test.ctx, request, io.Discard); err == nil || !strings.Contains(err.Error(), "has no") || len(test.b.marks()) != marks {
			t.Fatalf("a restore to what is not there: %v", err)
		}
	}
	if state := test.restore(protocol.BackupRestore{Backup: third.ID}); state.State != protocol.RestoreDone || rows() != "a,b,c,d" {
		t.Fatalf("back to the third backup: %+v", state)
	}

	if why := test.check(); why != "" {
		t.Fatalf("the check failed: %s", why)
	}
	test.putBroken()
	if why := test.check(); !strings.Contains(why, "did not restore") {
		t.Fatalf("a broken backup passed the check: %q", why)
	}

	from := mustBackup(t, test, third.ID)
	if from.size == 0 {
		t.Fatal("the backup carries no note of its size")
	}
	downloaded := filepath.Join(t.TempDir(), "backup.db")
	out, err := os.Create(downloaded)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(gunzipBackup(from, out), out.Close()); err != nil {
		t.Fatal(err)
	}
	opened, _ := sql.Open("sqlite", "file:"+downloaded+"?mode=ro")
	defer opened.Close()
	var n int
	if err := opened.QueryRow(`SELECT count(*) FROM notes`).Scan(&n); err != nil || n != 4 {
		t.Fatalf("the download: %d rows, %v", n, err)
	}
	count := len(test.list())
	if ids, err := test.b.backupBefore(test.ctx, app); err != nil || len(ids) != 1 || len(test.list()) != count+1 {
		t.Fatalf("the backup before a deploy: %v %v", ids, err)
	}
	test.b.mu.Lock()
	test.b.state(app, test.database).CheckError = ""
	test.b.state(app, test.database).LastBackup = time.Now().Add(time.Hour)
	test.b.mu.Unlock()
	test.b.tick(test.ctx)
	test.b.mu.Lock()
	backedUp := test.b.state(app, test.database).LastBackup
	test.b.mu.Unlock()
	if backedUp.After(time.Now()) {
		t.Fatalf("the backups wait for one from the future: %v", backedUp)
	}
}

func TestBackupBeforeCatalogUpdate(t *testing.T) {
	defer func(stable, window time.Duration) { stableFor, startWindow = stable, window }(stableFor, startWindow)
	stableFor, startWindow = time.Second, 30*time.Second
	dir := t.TempDir()
	os.Chmod(dir, 0o777)
	live := filepath.Join(dir, "app.db")
	app := fmt.Sprintf("bk-update-%d", time.Now().UnixNano()%1e6)
	compose := map[string]any{"services": map[string]any{"web": map[string]any{"image": "alpine:latest", "command": []string{"sleep", "infinity"}, "init": true}}}
	database := protocol.Database{Path: "/data/app.db", HostPath: live, HostFolder: dir}
	test := newBackupTest(t, app, compose, database)
	t.Cleanup(func() { exec.Command("docker", "compose", "-p", app, "down", "--volumes", "--remove-orphans").Run() })
	db, err := sql.Open("sqlite", "file:"+live)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT); INSERT INTO notes (body) VALUES ('a')`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}

	start := test.a.newStart(app)
	start.Number, start.Source, start.Catalog, start.Pull = 2, "catalog", "umami", true
	record, err := test.a.startRecord(start, func(string, ...any) {})
	if err != nil {
		t.Fatal(err)
	}
	d, err := test.a.newDeploy(start, record)
	if err != nil {
		t.Fatal(err)
	}
	saveJSON(d.composeJSON, compose)
	d.detected = protocol.Detected{Service: "web", Databases: []protocol.Database{database}}
	if err := changeDeploy(d.dir, func(r *deployJSON) { r.Detected = d.detected }); err != nil {
		t.Fatal(err)
	}
	before := len(test.list())
	if err := test.a.startDeploy(test.ctx, test.b, d); err != nil {
		t.Fatal(err)
	}
	if len(test.list()) != before+1 || len(d.record.Backups) != 1 {
		t.Fatalf("the update of a catalog app made no backup of its database before it: %v", d.record.Backups)
	}
}

func TestBackupPostgres(t *testing.T) {
	for _, image := range []string{"postgres:17", "postgres:17-alpine"} {
		t.Run(image, func(t *testing.T) { testBackupPostgres(t, image) })
	}
}

func testBackupPostgres(t *testing.T, image string) {
	app := fmt.Sprintf("bk-pg-%d", time.Now().UnixNano()%1e6)
	compose := map[string]any{"services": map[string]any{
		"web": map[string]any{"image": "alpine:latest", "command": []string{"sleep", "infinity"}, "init": true},
		"db": map[string]any{"image": image, "environment": map[string]string{"POSTGRES_USER": "app", "POSTGRES_DB": "shop", "POSTGRES_PASSWORD": "secret"},
			"command": []string{"postgres", "-c", "shared_preload_libraries=pg_stat_statements"}},
	}}
	database := protocol.Database{Path: protocol.ServiceKey(protocol.DatabasePostgres, "db"), Kind: protocol.DatabasePostgres, Service: "db"}
	test := newBackupTest(t, app, compose, database)
	var target pgTarget
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(time.Second) {
		var err error
		target, err = test.a.postgres(test.ctx, app, database)
		if err == nil && (!entrypointDone(test.ctx, target.container) || !target.answers(test.ctx)) {
			err = fmt.Errorf("%s is still starting", image)
		}
		if err == nil {
			_, err = target.psql(test.ctx, `SELECT 1;`, nil, false)
		}
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	sql := func(script string) string {
		t.Helper()
		out, err := target.psql(test.ctx, script, nil, false)
		if err != nil {
			t.Fatalf("%s: %v", script, err)
		}
		return strings.TrimSpace(out)
	}
	rows := func() string { return sql(`SELECT coalesce(string_agg(body, ',' ORDER BY id), '') FROM notes;`) }
	sql(`CREATE TABLE notes (id serial PRIMARY KEY, body text); INSERT INTO notes (body) VALUES ('a'), ('b');`)
	sql(`CREATE ROLE keeper; ALTER DATABASE shop OWNER TO keeper;`)
	sql(`CREATE TABLE tags (name text); ALTER TABLE tags OWNER TO keeper; GRANT SELECT ON notes TO keeper;
ALTER TABLE tags ENABLE ROW LEVEL SECURITY; CREATE POLICY readers ON tags TO keeper USING (true);`)
	sql(`CREATE EXTENSION pg_stat_statements; CREATE MATERIALIZED VIEW statements AS SELECT count(*) FROM pg_stat_statements;`)
	test.b.tick(test.ctx)
	first := test.list()[0]
	sql(`INSERT INTO notes (body) VALUES ('c');`)
	second := test.backupNow()

	if state := test.restore(protocol.BackupRestore{Backup: first.ID}); state.State != protocol.RestoreDone {
		t.Fatalf("restore to the first backup: %+v", state)
	}
	if got, up := rows(), test.running(); got != "a,b" || !up {
		t.Fatalf("after the restore: %q, running %v", got, up)
	}
	if owner := sql(`SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = 'shop';`); owner != "keeper" {
		t.Fatalf("the owner after the restore: %q", owner)
	}
	sql(`INSERT INTO notes (body) VALUES ('x'); DELETE FROM notes WHERE body = 'x';`)
	undos, _ := test.b.engine(app, database).Undos(test.ctx)
	if len(undos) != 1 {
		t.Fatalf("undos %+v", undos)
	}
	if state := test.restore(protocol.BackupRestore{Undo: undos[0].ID}); state.State != protocol.RestoreDone {
		t.Fatalf("undo: %+v", state)
	}
	if got := rows(); got != "a,b,c" {
		t.Fatalf("after the undo: %q", got)
	}

	for _, step := range []string{"before", "after"} {
		want := "a,b,c"
		if step == "after" {
			want = "a,b"
		}
		state := test.killedDuringPostgresRestore(first.ID, step == "after")
		if got, up := rows(), test.running(); got != want || !up {
			t.Fatalf("crash at %s: %q, running %v", step, got, up)
		}
		if step == "after" && state.State != protocol.RestoreDone || step == "before" && (state.State != protocol.RestoreFailed || !strings.Contains(state.Error, "as it was before")) {
			t.Fatalf("crash at %s: %+v", step, state)
		}
		if sql(`SELECT count(*) FROM pg_database WHERE datname LIKE 'moin\_restore\_%';`) != "0" {
			t.Fatalf("crash at %s left the restore", step)
		}
		if step == "after" {
			test.restore(protocol.BackupRestore{Backup: second.ID})
		}
	}
	if got := rows(); got != "a,b,c" {
		t.Fatalf("back to the second backup: %q", got)
	}

	databases := func() string { return sql(`SELECT string_agg(datname, ',' ORDER BY datname) FROM pg_database;`) }
	had := databases()
	if why := test.check(); why != "" {
		t.Fatalf("the check failed: %s", why)
	}
	if out, _ := exec.Command("docker", "ps", "-a", "-q", "--filter", "name="+tempName("check-")).Output(); len(bytes.TrimSpace(out)) != 0 {
		t.Fatalf("the check left its container: %s", out)
	}
	if after := databases(); after != had {
		t.Fatalf("the check changed the databases of the app's Postgres: %s, before %s", after, had)
	}
	test.putBroken()
	if why := test.check(); !strings.Contains(why, "did not restore") {
		t.Fatalf("a broken backup passed the check: %q", why)
	}

	from := mustBackup(t, test, second.ID)
	if from.size == 0 {
		t.Fatal("the backup carries no note of its size")
	}
	var list bytes.Buffer
	err := target.exec(test.ctx, from.backup, &list, "pg_restore", "--list")
	if err != nil || !strings.Contains(list.String(), "TABLE public notes") {
		t.Fatalf("pg_restore --list: %v %s", err, list.String())
	}
	_, _ = io.Copy(io.Discard, &list)

	sql(`CREATE DATABASE analytics;`)
	analytics := target
	analytics.database = "analytics"
	other := func(script string) string {
		t.Helper()
		out, err := analytics.psql(test.ctx, script, nil, false)
		if err != nil {
			t.Fatalf("%s: %v", script, err)
		}
		return strings.TrimSpace(out)
	}
	other(`CREATE TABLE visits (id serial PRIMARY KEY, page text); INSERT INTO visits (page) VALUES ('/');`)
	paths := []string{}
	for _, database := range test.b.databases(test.ctx, app) {
		paths = append(paths, database.Path)
	}
	if strings.Join(paths, ",") != "postgres-db,postgres-db/analytics" {
		t.Fatalf("the databases of the service: %v", paths)
	}
	shop := test.database
	test.database = protocol.Database{Path: "postgres-db/analytics", Kind: protocol.DatabasePostgres, Service: "db", Name: "analytics"}
	defer func() { test.database = shop }()
	test.b.foundAt = time.Time{}
	test.b.tick(test.ctx)
	if list := test.list(); len(list) != 1 {
		t.Fatalf("the first backup of analytics: %+v", list)
	}
	if listed, err := test.listed(); err != nil || len(listed) != 2 || listed[1].Database != "postgres-db/analytics" {
		t.Fatalf("the list: %+v %v", listed, err)
	}
	firstVisit := test.list()[0]
	other(`INSERT INTO visits (page) VALUES ('/about');`)
	test.backupNow()
	visits := func() string { return other(`SELECT string_agg(page, ',' ORDER BY id) FROM visits;`) }
	before := rows()
	if state := test.restore(protocol.BackupRestore{Backup: firstVisit.ID}); state.State != protocol.RestoreDone {
		t.Fatalf("restore analytics: %+v", state)
	}
	if got := visits(); got != "/" || rows() != before || !test.running() {
		t.Fatalf("after the restore of analytics: %q, shop %q", got, rows())
	}
	undos, _ = test.b.engine(app, test.database).Undos(test.ctx)
	if len(undos) != 1 {
		t.Fatalf("undos of analytics %+v", undos)
	}
	if state := test.restore(protocol.BackupRestore{Undo: undos[0].ID}); state.State != protocol.RestoreDone || visits() != "/,/about" {
		t.Fatalf("undo analytics: %+v %q", state, visits())
	}
	if err := test.b.engine(app, test.database).Check(test.ctx, mustBackup(t, test, firstVisit.ID)); err != nil {
		t.Fatalf("the check of analytics: %v", err)
	}
}

func mustBackup(t *testing.T, test *backupTest, id string) source {
	t.Helper()
	backup := protocol.Backup{ID: id}
	body, size, err := test.b.readBackup(test.ctx, test.app, test.database, backup)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { body.Close() })
	plain, err := test.b.decrypt(body)
	if err != nil {
		t.Fatal(err)
	}
	return source{backup: plain, size: size}
}

func (test *backupTest) listed() ([]protocol.DatabaseBackup, error) {
	statuses := []protocol.DatabaseBackup{}
	for _, database := range test.b.databases(test.ctx, test.app) {
		statuses = append(statuses, test.b.status(test.ctx, test.app, database, true))
	}
	return statuses, nil
}

func (test *backupTest) encryptedForBoth(backup protocol.Backup) {
	test.t.Helper()
	read := func() []byte {
		body, _, err := test.b.readBackup(test.ctx, test.app, test.database, backup)
		if err != nil {
			test.t.Fatal(err)
		}
		defer body.Close()
		all, _ := io.ReadAll(body)
		return all
	}
	raw := read()
	if !bytes.HasPrefix(raw, []byte("age-encryption.org/v1")) || bytes.Contains(raw, []byte("SQLite format 3")) || bytes.Contains(raw, []byte("PGDMP")) {
		test.t.Fatalf("the backup in the bucket is not an age file: %q", raw[:min(len(raw), 40)])
	}
	server, err := serverKey()
	if err != nil {
		test.t.Fatal(err)
	}
	stranger, _ := age.GenerateHybridIdentity()
	for name, key := range map[string]age.Identity{"the server's key": server, "your key": test.yours} {
		plain, err := DecryptBackup(bytes.NewReader(raw), key)
		if err != nil {
			test.t.Fatalf("%s does not open the backup: %v", name, err)
		}
		if n, err := io.Copy(io.Discard, plain); err != nil || n == 0 {
			test.t.Fatalf("%s reads %d bytes of the backup: %v", name, n, err)
		}
	}
	if _, err := DecryptBackup(bytes.NewReader(raw), stranger); !errors.Is(err, errWrongKey) {
		test.t.Fatalf("a stranger's key: %v", err)
	}
}

func (test *backupTest) killed() restoreMark {
	test.t.Helper()
	mark := restoreMark{ID: fmt.Sprintf("r%d", time.Now().UnixNano()), App: test.app, Database: test.database.Path, Undo: protocol.NewBackupID(time.Now()), State: protocol.RestoreRunning}
	if err := test.b.writeRestore(mark); err != nil {
		test.t.Fatal(err)
	}
	return mark
}

func (test *backupTest) killedDuringSQLiteRestore(backup string, switched bool) restoreMark {
	test.t.Helper()
	live, built := test.database.HostPath, test.database.HostPath+".moin-restore"
	from := mustBackup(test.t, test, backup)
	root, name, err := databaseFolder(test.database)
	if err != nil {
		test.t.Fatal(err)
	}
	defer root.Close()
	out, err := os.Create(built)
	if err != nil {
		test.t.Fatal(err)
	}
	if err := errors.Join(gunzipBackup(from, out), out.Close()); err != nil {
		test.t.Fatal(err)
	}
	if _, err := test.b.apps.stopServices(test.ctx, test.app); err != nil {
		test.t.Fatal(err)
	}
	if err := checkpoint(test.ctx, root, name); err != nil {
		test.t.Fatal(err)
	}
	mark := test.killed()
	if err := os.Link(live, undoFile(live, mark.Undo)); err != nil {
		test.t.Fatal(err)
	}
	if switched {
		if err := os.Rename(built, live); err != nil {
			test.t.Fatal(err)
		}
	}
	test.b.recover(test.ctx)
	return test.stateOf(mark.ID)
}

func (test *backupTest) killedDuringPostgresRestore(backup string, switched bool) restoreMark {
	test.t.Helper()
	target, err := test.b.apps.postgres(test.ctx, test.app, test.database)
	if err != nil {
		test.t.Fatal(err)
	}
	built := moinName("restore", target.database)
	from := mustBackup(test.t, test, backup)
	if err := load(test.ctx, target, built, from.backup); err != nil {
		test.t.Fatal(err)
	}
	others, err := test.b.otherServices(test.app, test.database.Service)
	if err != nil {
		test.t.Fatal(err)
	}
	if _, err := test.b.apps.stopServices(test.ctx, test.app, others...); err != nil {
		test.t.Fatal(err)
	}
	mark := test.killed()
	if switched {
		if err := swap(test.ctx, target, target.database, undoName(target.database, mark.Undo), built); err != nil {
			test.t.Fatal(err)
		}
	}
	test.b.recover(test.ctx)
	return test.stateOf(mark.ID)
}

func TestBackupMirror(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	a := newApps(t.TempDir())
	conf := t.TempDir()
	os.WriteFile(filepath.Join(conf, "settings"), []byte("x"), 0o644)
	start := func(name string, args ...string) {
		t.Helper()
		exec.Command("docker", "rm", "-f", "-v", name).Run()
		t.Cleanup(func() { exec.Command("docker", "rm", "-f", "-v", name).Run() })
		if out, err := exec.CommandContext(ctx, "docker", append([]string{"run", "-d", "--name", name}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	live, mirror := tempName("test-live"), tempName("test-mirror")
	start(live, "--entrypoint", "sh", "alpine:latest", "-c", `echo "$* $OWN" > /tmp/said && exec sleep 600`, "sh", "--custom", "a b")
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", "-v", mirror).Run() })
	said := func(ctx context.Context) bool {
		return exec.CommandContext(ctx, "docker", "exec", mirror, "test", "-s", "/tmp/said").Run() == nil
	}
	if err := a.mirror(ctx, live, mirror, []string{"OWN=mine"}, said); err != nil {
		t.Fatal(err)
	}
	out, _ := exec.Command("docker", "inspect", "-f", "{{.Path}} {{.Args}} {{.Image}}", live, mirror).Output()
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 || lines[0] != lines[1] || !strings.Contains(lines[0], "--custom a b") {
		t.Fatalf("the mirror runs another command than the live one:\n%s", out)
	}
	if out, _ := exec.Command("docker", "exec", mirror, "cat", "/tmp/said").Output(); strings.TrimSpace(string(out)) != "--custom a b mine" {
		t.Fatalf("the mirror said %q", out)
	}
	if out, _ := exec.Command("docker", "inspect", "-f", "{{.HostConfig.NetworkMode}}", mirror).Output(); strings.TrimSpace(string(out)) != "none" {
		t.Fatalf("the mirror has a network: %s", out)
	}

	start(live+"-file", "-v", conf+":/conf:ro", "alpine:latest", "sh", "-c", "cat /conf/settings && exec sleep 600")
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", "-v", mirror+"-file").Run() })
	began := time.Now()
	err := a.mirror(ctx, live+"-file", mirror+"-file", nil, func(context.Context) bool { return false })
	if err == nil || !strings.Contains(err.Error(), "stopped") || time.Since(began) > 30*time.Second {
		t.Fatalf("a mirror that stopped: %v after %s", err, time.Since(began))
	}
}

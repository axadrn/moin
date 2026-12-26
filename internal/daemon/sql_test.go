package daemon

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/protocol"
)

func sqliteNotes(t *testing.T) protocol.Database {
	t.Helper()
	folder := t.TempDir()
	file := filepath.Join(folder, "app.db")
	db, err := sql.Open("sqlite", "file:"+file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT, at DATETIME); INSERT INTO notes (body, at) VALUES ('a', '2026-11-27 14:07:00'), (NULL, NULL), ('', NULL);`); err != nil {
		t.Fatal(err)
	}
	return protocol.Database{Path: "/data/app.db", HostPath: file, HostFolder: folder}
}

func texts(rows [][]*string) [][]string {
	out := [][]string{}
	for _, row := range rows {
		cells := []string{}
		for _, value := range row {
			if value == nil {
				cells = append(cells, "<nil>")
			} else {
				cells = append(cells, *value)
			}
		}
		out = append(out, cells)
	}
	return out
}

func TestSQLiteRead(t *testing.T) {
	ctx := context.Background()
	database := sqliteNotes(t)
	result, err := sqliteRead(ctx, database, `SELECT id, body FROM notes ORDER BY id`, 200)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"id", "body"}; !reflect.DeepEqual(result.Columns, want) {
		t.Errorf("columns = %v", result.Columns)
	}
	if want := [][]string{{"1", "a"}, {"2", "<nil>"}, {"3", ""}}; !reflect.DeepEqual(texts(result.Rows), want) || result.More {
		t.Errorf("rows = %v, more = %v", texts(result.Rows), result.More)
	}

	result, err = sqliteRead(ctx, database, `SELECT id FROM notes ORDER BY id`, 2)
	if err != nil || len(result.Rows) != 2 || !result.More {
		t.Errorf("with a limit of 2: %v, more = %v, %v", texts(result.Rows), result.More, err)
	}
	result, err = sqliteRead(ctx, database, `SELECT id FROM notes ORDER BY id`, 3)
	if err != nil || len(result.Rows) != 3 || result.More {
		t.Errorf("with a limit of 3: %v, more = %v, %v", texts(result.Rows), result.More, err)
	}

	for _, write := range []string{`DELETE FROM notes`, `SELECT 1; DELETE FROM notes`, `DROP TABLE notes`} {
		if _, err := sqliteRead(ctx, database, write, 200); err == nil {
			t.Errorf("%s ran on a read", write)
		}
	}
	result, err = sqliteRead(ctx, database, `SELECT count(*) FROM notes`, 200)
	if err != nil || *result.Rows[0][0] != "3" {
		t.Fatalf("after the refused writes: %v %v", texts(result.Rows), err)
	}

	tables, err := sqliteRead(ctx, database, tablesQuery(database), 200)
	if err != nil || !reflect.DeepEqual(texts(tables.Rows), [][]string{{"notes"}}) {
		t.Errorf("tables = %v %v", texts(tables.Rows), err)
	}
}

func TestSQLiteWrite(t *testing.T) {
	ctx := context.Background()
	database := sqliteNotes(t)
	affected, err := sqliteWrite(ctx, database, `UPDATE notes SET body = 'x' WHERE id < 3`)
	if err != nil || affected != 2 {
		t.Fatalf("affected = %d, %v", affected, err)
	}
	if _, err := sqliteWrite(ctx, database, `DELETE FROM notes; INSERT INTO nowhere VALUES (1)`); err == nil {
		t.Fatal("a statement on a table that is not there worked")
	}
	result, err := sqliteRead(ctx, database, `SELECT body FROM notes ORDER BY id`, 200)
	if want := [][]string{{"x"}, {"x"}, {""}}; err != nil || !reflect.DeepEqual(texts(result.Rows), want) {
		t.Fatalf("rows = %v %v", texts(result.Rows), err)
	}
}

func TestRejectReadOnlyBypass(t *testing.T) {
	allowed := []struct {
		kind  string
		query string
	}{
		{protocol.DatabaseSQLite, `SELECT 1`},
		{protocol.DatabasePostgres, `SELECT 1`},
		{protocol.DatabaseMySQL, `SELECT 1`},
		{protocol.DatabaseSQLite, `SELECT id, body FROM notes ORDER BY id;`},
		{protocol.DatabasePostgres, `SELECT 'a; b', "c; d", 'it''s; fine' FROM notes;`},
		{protocol.DatabasePostgres, `WITH cte AS (SELECT 1 AS n) SELECT n FROM cte`},
		{protocol.DatabaseSQLite, `EXPLAIN SELECT * FROM notes`},
		{protocol.DatabasePostgres, `EXPLAIN ANALYZE SELECT count(*) FROM notes`},
		{protocol.DatabaseMySQL, `SHOW TABLES`},
		{protocol.DatabaseMySQL, `DESCRIBE notes`},
		{protocol.DatabaseMySQL, `DESC notes`},
		{protocol.DatabasePostgres, `VALUES (1, 2)`},
		{protocol.DatabasePostgres, `TABLE notes`},
		{protocol.DatabaseSQLite, "-- comment\nSELECT 1; -- trailing"},
		{protocol.DatabaseMySQL, "-- comment\nSELECT 1; -- trailing"},
		{protocol.DatabaseMySQL, "# comment\nSELECT 1; # trailing"},
		{protocol.DatabasePostgres, `/* lead */ SELECT 'a\'b'`},
		{protocol.DatabaseSQLite, `PRAGMA table_info(notes)`},
		{protocol.DatabaseSQLite, `PRAGMA table_list`},
		{protocol.DatabaseSQLite, `PRAGMA main.table_info('notes')`},
		{protocol.DatabaseSQLite, `PRAGMA foreign_keys`},
		{protocol.DatabaseSQLite, `SELECT [id], [body] FROM [notes]`},
		{protocol.DatabaseMySQL, "SELECT 'outfile', `delimiter` FROM notes"},
		{protocol.DatabaseSQLite, tablesQuery(protocol.Database{})},
		{protocol.DatabasePostgres, tablesQuery(protocol.Database{Kind: protocol.DatabasePostgres})},
		{protocol.DatabaseMySQL, tablesQuery(protocol.Database{Kind: protocol.DatabaseMySQL})},
	}
	for _, tc := range allowed {
		if err := rejectReadOnlyBypass(tc.kind, tc.query); err != nil {
			t.Errorf("rejectReadOnlyBypass(%q, %q) = %v, want nil", tc.kind, tc.query, err)
		}
	}

	rejected := []string{
		`\! id`,
		"SELECT 1\n\\! id",
		`  \i /etc/passwd`,
		`\copy (SELECT 1) TO PROGRAM 'id'`,
		`SELECT 1 \! id`,
		`source /etc/passwd`,
		`system id`,
		"SELECT 1\nSYSTEM id",
		`SET default_transaction_read_only = off; DROP TABLE x`,
		`SET default_transaction_read_only = off`,
		`SET SESSION TRANSACTION READ WRITE`,
		`/* comment */ SET default_transaction_read_only = off`,
		`BEGIN`,
		`START TRANSACTION READ WRITE`,
		`COMMIT`,
		`ROLLBACK`,
		`SAVEPOINT s1`,
		`LOCK TABLE notes`,
		`UNLOCK TABLES`,
		`CALL evil()`,
		`DO $$ BEGIN END $$`,
		`COPY notes TO '/tmp/x'`,
		`CREATE TABLE x (id INT)`,
		`DROP TABLE notes`,
		`ALTER TABLE notes ADD COLUMN x INT`,
		`INSERT INTO notes VALUES (1, 'a')`,
		`UPDATE notes SET body = 'x'`,
		`DELETE FROM notes`,
		`TRUNCATE notes`,
		`GRANT ALL ON notes TO public`,
		`REVOKE ALL ON notes FROM public`,
		`ATTACH DATABASE '/tmp/x' AS x`,
		`DETACH DATABASE x`,
		`VACUUM`,
		`SHUTDOWN`,
		`PURGE BINARY LOGS BEFORE '2026-01-01'`,
		`PRAGMA foreign_keys = 1`,
		`PRAGMA query_only(0)`,
		`PRAGMA journal_mode(WAL)`,
		`PRAGMA wal_checkpoint(TRUNCATE)`,
		`PRAGMA optimize`,
		`PRAGMA "writable_schema" = 1`,
		`SELECT 1; SELECT 2`,
		`SELECT 1; DROP TABLE notes`,
		`SELECT 'a\' ' ; DROP TABLE notes`,
		`SELECT 'a\'; DROP TABLE notes -- '`,
		`/*!50000 SET SESSION TRANSACTION READ WRITE */`,
		`/* /* */ SET SESSION TRANSACTION READ WRITE -- */`,
	}
	for _, kind := range []string{protocol.DatabaseSQLite, protocol.DatabasePostgres, protocol.DatabaseMySQL} {
		for _, query := range rejected {
			err := rejectReadOnlyBypass(kind, query)
			if err == nil {
				t.Errorf("rejectReadOnlyBypass(%q, %q) = nil, want error", kind, query)
				continue
			}
			if !readOnly.MatchString(err.Error()) && !strings.Contains(err.Error(), "only reads") {
				t.Errorf("rejectReadOnlyBypass(%q, %q) err = %q, want read-only mention", kind, query, err)
			}
		}
	}

	perDialectRejected := []struct {
		kind  string
		query string
	}{
		{protocol.DatabasePostgres, `SELECT 1 # 1; COMMIT; BEGIN READ WRITE; DROP TABLE t; COMMIT`},
		{protocol.DatabaseSQLite, `SELECT 1 # 1; DROP TABLE t`},
		{protocol.DatabasePostgres, `SELECT $$'$$; COMMIT; BEGIN READ WRITE; DROP TABLE t; COMMIT; --'`},
		{protocol.DatabasePostgres, `SELECT $tag$'$tag$; DROP TABLE t; --'`},
		{protocol.DatabasePostgres, `SELECT a$tag$; DROP TABLE t; --$tag$`},
		{protocol.DatabasePostgres, "SELECT 1 ` 1; COMMIT; BEGIN READ WRITE; DROP TABLE t; COMMIT -- `"},
		{protocol.DatabasePostgres, `SELECT E'a\''; COMMIT; BEGIN READ WRITE; DROP TABLE t; --'`},
		{protocol.DatabasePostgres, `SELECT e'a\''; DROP TABLE t; --'`},
		{protocol.DatabasePostgres, "SELECT 1 --\r; COMMIT; BEGIN READ WRITE; DROP TABLE t; COMMIT"},
		{protocol.DatabasePostgres, "-- comment\rDROP TABLE t"},
		{protocol.DatabaseMySQL, `SELECT 5--1; SET SESSION TRANSACTION READ WRITE; DROP TABLE t`},
		{protocol.DatabaseMySQL, "SELECT 1 --\f '\n; SET SESSION TRANSACTION READ WRITE; DROP TABLE t; -- '"},
		{protocol.DatabaseMySQL, "SELECT 1 --\v '\n; SET SESSION TRANSACTION READ WRITE; DROP TABLE t; -- '"},
		{protocol.DatabaseMySQL, "SELECT 1 --\x01 '\n; SET SESSION TRANSACTION READ WRITE; DROP TABLE t; -- '"},
		{protocol.DatabaseMySQL, "SELECT 1 --\x7f '\n; SET SESSION TRANSACTION READ WRITE; DROP TABLE t; -- '"},
		{protocol.DatabaseMySQL, `SELECT /*+ SET_VAR(max_execution_time=1) */ 1`},
		{protocol.DatabaseMySQL, `/*+ SET_VAR(sql_mode='') */ SELECT 1`},
		{protocol.DatabaseMySQL, "DELIMITER //\nSELECT 1//\nSET SESSION TRANSACTION READ WRITE//\nDROP TABLE t//"},
		{protocol.DatabaseMySQL, "SELECT 1\nDELIMITER //\nDROP TABLE t//"},
		{protocol.DatabaseMySQL, `SELECT 'pwn' INTO OUTFILE '/tmp/pwn.txt'`},
		{protocol.DatabaseMySQL, `SELECT 'pwn' INTO DUMPFILE '/tmp/pwn.so'`},
		{protocol.DatabaseMySQL, `SELECT 1 /*M!100000 SET SESSION TRANSACTION READ WRITE */`},
		{protocol.DatabaseMySQL, `SELECT 1 /*M! SET SESSION TRANSACTION READ WRITE */`},
		{protocol.DatabaseSQLite, `SELECT 1 AS [']; DROP TABLE notes; --'`},
		{protocol.DatabaseSQLite, `SELECT 1 AS [']; ATTACH DATABASE '/tmp/x.db' AS x; --'`},
		{protocol.DatabaseSQLite, `SELECT 1 AS [unclosed`},
	}
	for _, tc := range perDialectRejected {
		err := rejectReadOnlyBypass(tc.kind, tc.query)
		if err == nil {
			t.Errorf("rejectReadOnlyBypass(%q, %q) = nil, want error", tc.kind, tc.query)
			continue
		}
		if !readOnly.MatchString(err.Error()) {
			t.Errorf("rejectReadOnlyBypass(%q, %q) err = %q, want read-only mention", tc.kind, tc.query, err)
		}
	}
}

func TestSQLWriteErrorMessageByDialect(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	base := errors.New("syntax error")

	pgErr := sqlWriteError("shop", protocol.Database{Kind: protocol.DatabasePostgres}, "20261225T120000Z-1", base)
	if !strings.Contains(pgErr.Error(), "The transaction was rolled back") {
		t.Errorf("postgres write err = %q, want rollback note", pgErr)
	}

	sqliteErr := sqlWriteError("shop", protocol.Database{Kind: protocol.DatabaseSQLite}, "", base)
	if !strings.Contains(sqliteErr.Error(), "The transaction was rolled back") {
		t.Errorf("sqlite write err = %q, want rollback note", sqliteErr)
	}

	mysqlWithBackup := sqlWriteError("shop", protocol.Database{Kind: protocol.DatabaseMySQL}, "20261225T120000Z-1", base)
	if strings.Contains(mysqlWithBackup.Error(), "rolled back") {
		t.Errorf("mysql write err falsely claimed rollback: %q", mysqlWithBackup)
	}
	if !strings.Contains(mysqlWithBackup.Error(), "Some statements may have been saved") || !strings.Contains(mysqlWithBackup.Error(), BeforeSQL) {
		t.Errorf("mysql write err = %q, want partial-save warning and before-sql hint", mysqlWithBackup)
	}

	mysqlNoBackup := sqlWriteError("shop", protocol.Database{Kind: protocol.DatabaseMySQL}, "", base)
	if strings.Contains(mysqlNoBackup.Error(), "rolled back") {
		t.Errorf("mysql write err without backup falsely claimed rollback: %q", mysqlNoBackup)
	}
	if !strings.Contains(mysqlNoBackup.Error(), "Some statements may have been saved") {
		t.Errorf("mysql write err without backup = %q, want partial-save warning", mysqlNoBackup)
	}
}

func TestSQLWriteHoldsAppLock(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	database := sqliteNotes(t)
	deployDir := a.deployDir("shop", 1)
	if err := os.MkdirAll(deployDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeDeploy(t, deployDir, deployJSON{Detected: protocol.Detected{Databases: []protocol.Database{database}}})
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	b := newBackups(a)

	unlock, err := fileLock(a.lockFile("shop"))
	if err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			unlock()
		}
	}
	done := make(chan error, 1)
	var finished bool
	defer func() {
		release()
		if !finished {
			select {
			case <-done:
			case <-time.After(time.Second):
			}
		}
	}()

	go func() {
		_, err := b.sql(context.Background(), SQL{
			App:      "shop",
			Query:    `UPDATE notes SET body = 'locked' WHERE id = 1`,
			Write:    true,
			NoBackup: true,
		}, io.Discard)
		done <- err
	}()

	waitAppLockContended(t, a, "shop", done)

	before, err := sqliteRead(context.Background(), database, `SELECT body FROM notes WHERE id = 1`, 10)
	if err != nil || len(before.Rows) != 1 || *before.Rows[0][0] != "a" {
		t.Fatalf("while lock held: %v %v", texts(before.Rows), err)
	}
	release()

	select {
	case err := <-done:
		finished = true
		if err != nil {
			t.Fatalf("sql write after lock release: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("sql write did not finish after lock release")
	}
	res, err := sqliteRead(context.Background(), database, `SELECT body FROM notes WHERE id = 1`, 10)
	if err != nil || len(res.Rows) != 1 || *res.Rows[0][0] != "locked" {
		t.Fatalf("after locked write: %v %v", texts(res.Rows), err)
	}
}

func TestPostgresReadUsesDashC(t *testing.T) {
	argsFile := filepath.Join(t.TempDir(), "args.txt")
	stdinFile := filepath.Join(t.TempDir(), "stdin.txt")
	fakeCommand(t, "docker", `case "$1" in
ps) echo pg-container-1 ;;
inspect) echo '["POSTGRES_USER=app","POSTGRES_DB=shop"]' ;;
exec)
	cat > "`+stdinFile+`"
	printf '%s\n' "$@" > "`+argsFile+`"
	printf 'n\0361\n'
	;;
esac`)
	b := newBackups(newApps(t.TempDir()))
	db := protocol.Database{Path: protocol.ServiceKey(protocol.DatabasePostgres, "db"), Kind: protocol.DatabasePostgres, Service: "db"}
	result, err := b.sqlRead(context.Background(), "shop", db, "SELECT 1 AS n", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Rows) != 1 || *result.Rows[0][0] != "1" {
		t.Fatalf("rows = %v", texts(result.Rows))
	}
	argsBody, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(argsBody)), "\n")
	if len(lines) < 2 || lines[len(lines)-2] != "-c" || lines[len(lines)-1] != "SELECT 1 AS n" {
		t.Fatalf("psql args did not end with -c <query>: %q", lines)
	}
	stdinBody, err := os.ReadFile(stdinFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(stdinBody) != 0 {
		t.Fatalf("stdin was not empty: %q", stdinBody)
	}
}

func TestSQLReadOnlyKinderbuchErrors(t *testing.T) {
	for _, query := range []string{`\dt`, `SELECT 1 \g /tmp/x`} {
		err := rejectReadOnlyBypass(protocol.DatabasePostgres, query)
		want := "This only reads data. Leave out commands that start with a backslash"
		if err == nil || err.Error() != want {
			t.Fatalf("%q: err = %v, want %q", query, err, want)
		}
	}
	err := rejectReadOnlyBypass(protocol.DatabasePostgres, "SELECT /* no end")
	wantComment := "A comment in your query has no end. Add */"
	if err == nil || err.Error() != wantComment {
		t.Fatalf("unterminated comment: err = %v, want %q", err, wantComment)
	}
}

func TestMySQLWriteTrailingCommentTerminatesStatement(t *testing.T) {
	stdinFile := filepath.Join(t.TempDir(), "stdin.sql")
	fakeCommand(t, "docker", `case "$1" in
ps) echo mysql-container-1 ;;
inspect) echo '["MYSQL_DATABASE=shop"]' ;;
exec)
	cat > "`+stdinFile+`"
	echo "1"
	;;
esac`)
	b := newBackups(newApps(t.TempDir()))
	db := protocol.Database{Path: protocol.ServiceKey(protocol.DatabaseMySQL, "db"), Kind: protocol.DatabaseMySQL, Service: "db"}
	affected, err := b.sqlWrite(t.Context(), "shop", db, "UPDATE notes SET body = 'x' -- trailing comment")
	if err != nil || affected != 1 {
		t.Fatalf("sqlWrite = %d, %v", affected, err)
	}
	script, err := os.ReadFile(stdinFile)
	if err != nil {
		t.Fatal(err)
	}
	want := "START TRANSACTION;\nUPDATE notes SET body = 'x' -- trailing comment\n;\nSELECT ROW_COUNT();\nCOMMIT;\n"
	if string(script) != want {
		t.Fatalf("mysql write script = %q, want %q", string(script), want)
	}
}

func TestBeforeSQLBackupReturnsLoadError(t *testing.T) {
	a := newApps(t.TempDir())
	if err := os.MkdirAll(a.appDir("shop"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.appFile("shop"), []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := a.beforeSQLBackup("shop")
	if err == nil {
		t.Fatal("beforeSQLBackup succeeded on corrupt app.json")
	}
	if strings.Contains(err.Error(), "has no "+BeforeSQL) {
		t.Fatalf("beforeSQLBackup swallowed load error: %v", err)
	}
}

func TestSQLWriteRefusedWhileRestoreInProgress(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	database := sqliteNotes(t)
	deployDir := a.deployDir("shop", 1)
	if err := os.MkdirAll(deployDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeDeploy(t, deployDir, deployJSON{Detected: protocol.Detected{Databases: []protocol.Database{database}}})
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	b := newBackups(a)
	ctx := t.Context()

	for _, state := range []string{protocol.RestoreRunning, restoreSwitched} {
		mark := restoreMark{ID: "r-sql-" + state, App: "shop", Database: database.Path, State: state}
		if err := b.writeRestore(mark); err != nil {
			t.Fatal(err)
		}
		_, err := b.sql(ctx, SQL{
			App:      "shop",
			Query:    `UPDATE notes SET body = 'changed' WHERE id = 1`,
			Write:    true,
			NoBackup: true,
		}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "restore") {
			t.Fatalf("sql --write during %s restore = %v, want restore error", state, err)
		}
		_, err = b.runSQLWrite(ctx, "shop", database.Path, `UPDATE notes SET body = 'changed' WHERE id = 1`, "")
		if err == nil || !strings.Contains(err.Error(), "restore") {
			t.Fatalf("runSQLWrite during %s restore = %v, want restore error", state, err)
		}
		got, err := sqliteRead(ctx, database, `SELECT body FROM notes WHERE id = 1`, 10)
		if err != nil || len(got.Rows) != 1 || *got.Rows[0][0] != "a" {
			t.Fatalf("during %s restore, row changed: %v %v", state, texts(got.Rows), err)
		}
		if err := b.finish(mark, nil); err != nil {
			t.Fatal(err)
		}
	}

	res, err := b.sql(ctx, SQL{
		App:      "shop",
		Query:    `UPDATE notes SET body = 'after' WHERE id = 1`,
		Write:    true,
		NoBackup: true,
	}, io.Discard)
	if err != nil || res.Affected != 1 {
		t.Fatalf("sql --write after restore finished = (%+v, %v), want 1 affected", res, err)
	}
	got, err := sqliteRead(ctx, database, `SELECT body FROM notes WHERE id = 1`, 10)
	if err != nil || len(got.Rows) != 1 || *got.Rows[0][0] != "after" {
		t.Fatalf("after restore finished: %v %v", texts(got.Rows), err)
	}
}

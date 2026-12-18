package daemon

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"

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

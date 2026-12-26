package db

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func openAt(t *testing.T, files ...string) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cloud.db")
	database, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { database.Close() })
	for i, name := range files {
		text, err := migrations.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if err := run(database, string(text), i+1); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	return database
}

func TestMigrationChecksLinks(t *testing.T) {
	database := openAt(t, "001_cloud.sql")
	err := run(database, `INSERT INTO servers (id, workspace_id, name, token_hash, created) VALUES ('s1', 'gone', 'prod', 'h1', 0)`, 2)
	if err == nil {
		t.Fatal("a server of no workspace went in")
	}
	var servers int
	if err := database.QueryRow(`SELECT count(*) FROM servers`).Scan(&servers); err != nil || servers != 0 {
		t.Errorf("servers = %d, %v", servers, err)
	}
	var fk int
	if err := database.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Errorf("foreign_keys after failed migration = %d, %v", fk, err)
	}
}

func TestOpenSetsSingleConnection(t *testing.T) {
	database, err := Open(filepath.Join(t.TempDir(), "cloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if got := database.Stats().MaxOpenConnections; got != 1 {
		t.Errorf("MaxOpenConnections = %d, want 1", got)
	}
}

func TestOpenEscapesSpecialPathChars(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a?b#c", "cloud.db")
	database, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected database at %q: %v", path, err)
	}
	var fk int
	if err := database.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Errorf("foreign_keys = %d, %v", fk, err)
	}

	t.Chdir(t.TempDir())
	rel, err := Open(filepath.Join("data", "a?b#c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer rel.Close()
	if _, err := os.Stat(filepath.Join("data", "a?b#c.db")); err != nil {
		t.Fatalf("expected relative database: %v", err)
	}
}

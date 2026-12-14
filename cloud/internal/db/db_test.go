package db

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// openAt opens a fresh database and runs the migration files, numbered
// from 1.
func openAt(t *testing.T, files ...string) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cloud.db")
	database, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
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

// Migrating from version 2 to 3 splits workspaces into users, workspaces
// and subscriptions without losing servers or breaking sessions.
func TestMigrateUsers(t *testing.T) {
	database := openAt(t, "001_cloud.sql", "002_sessions.sql")
	if _, err := database.Exec(`
		INSERT INTO workspaces (id, mail, status, stripe_customer, created)
		VALUES ('w1', 'ada@example.com', 'paid', 'cus_1', 100);
		INSERT INTO servers (id, workspace_id, name, token_hash, created)
		VALUES ('s1', 'w1', 'prod', 'srv_hash', 100);
		INSERT INTO sessions (token_hash, workspace_id, kind, expires, created, last_used)
		VALUES ('tok_hash', 'w1', 'browser', 999, 100, 200);
	`); err != nil {
		t.Fatal(err)
	}
	if err := migrate(database); err != nil {
		t.Fatal(err)
	}

	var serverName string
	if err := database.QueryRow(`SELECT name FROM servers WHERE workspace_id = 'w1'`).Scan(&serverName); err != nil || serverName != "prod" {
		t.Fatalf("server = %q, %v", serverName, err)
	}
	var ownerID, sessionUser string
	if err := database.QueryRow(`SELECT owner_id FROM workspaces WHERE id = 'w1'`).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if err := database.QueryRow(`SELECT user_id FROM sessions WHERE token_hash = 'tok_hash'`).Scan(&sessionUser); err != nil || sessionUser != ownerID {
		t.Fatalf("session user = %q, workspace owner = %q, %v", sessionUser, ownerID, err)
	}
	var customer string
	if err := database.QueryRow(`SELECT stripe_customer FROM subscriptions WHERE workspace_id = 'w1'`).Scan(&customer); err != nil || customer != "cus_1" {
		t.Fatalf("stripe_customer = %q, %v", customer, err)
	}
	var mail string
	if err := database.QueryRow(`SELECT mail FROM users WHERE id = ?`, ownerID).Scan(&mail); err != nil || mail != "ada@example.com" {
		t.Fatalf("user mail = %q, %v", mail, err)
	}
}

// Migrating from version 3 to 4 drops workspaces.watcher_state and the
// report columns on servers without losing workspaces or servers.
func TestMigrateWatcherTables(t *testing.T) {
	database := openAt(t, "001_cloud.sql", "002_sessions.sql", "003_users.sql")
	if _, err := database.Exec(`
		INSERT INTO users (id, mail, created) VALUES ('u1', 'ada@example.com', 100);
		INSERT INTO workspaces (id, owner_id, watcher_state, created) VALUES ('w1', 'u1', X'0102', 100);
		INSERT INTO servers (id, workspace_id, name, token_hash, created, last_report, apps, releases, knocks)
		VALUES ('s1', 'w1', 'prod', 'srv_hash', 100, 200, 2, '{"shop":3}', 40);
	`); err != nil {
		t.Fatal(err)
	}
	if err := migrate(database); err != nil {
		t.Fatal(err)
	}
	var name, tokenHash string
	if err := database.QueryRow(`SELECT name, token_hash FROM servers WHERE workspace_id = 'w1'`).Scan(&name, &tokenHash); err != nil || name != "prod" || tokenHash != "srv_hash" {
		t.Fatalf("server = %q %q, %v", name, tokenHash, err)
	}
	for _, query := range []string{
		`SELECT watcher_state FROM workspaces`,
		`SELECT last_report FROM servers`,
		`SELECT apps FROM servers`,
		`SELECT releases FROM servers`,
		`SELECT knocks FROM servers`,
	} {
		if _, err := database.Query(query); err == nil {
			t.Errorf("%s still worked after migration 004", query)
		}
	}
}

// A migration that leaves a row pointing to nothing fails, and nothing
// of it stays.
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
}

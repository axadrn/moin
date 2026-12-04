package cli

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/protocol"
)

// A downloaded copy is the plain database: SQLite unzipped, a dump as it
// is. Another key or half a copy writes nothing usable and fails.
func TestWritePlain(t *testing.T) {
	yours, _ := age.GenerateHybridIdentity()
	other, _ := age.GenerateHybridIdentity()
	rows := strings.Repeat("rows ", 20000)
	for _, c := range []struct {
		kind   string
		zipped bool
		body   string
	}{
		{"", true, sqliteStart + rows},
		{protocol.DatabasePostgres, false, postgresStart + rows},
	} {
		var out bytes.Buffer
		size, err := writePlain(bytes.NewReader(encryptedCopy(t, c.body, c.zipped, yours)), c.kind, []age.Identity{yours}, &out)
		if err != nil || out.String() != c.body || size != int64(len(c.body)) {
			t.Errorf("kind %q: %d bytes, %v", c.kind, size, err)
		}
	}
	sqlite := encryptedCopy(t, sqliteStart+rows, true, yours)
	if _, err := writePlain(bytes.NewReader(sqlite), "", []age.Identity{other}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "does not open") {
		t.Errorf("another key: %v", err)
	}
	if _, err := writePlain(bytes.NewReader(sqlite[:len(sqlite)/2]), "", []age.Identity{yours}, &bytes.Buffer{}); err == nil {
		t.Error("half a copy passed")
	}
	// A key file with another key and yours, and comments: one opens it.
	file := "# created: today\n" + other.String() + "\n  " + yours.String() + "\n"
	text, err := yourKey("-", strings.NewReader(file), io.Discard)
	keys, _ := daemon.ParseBackupKeys(text)
	if _, werr := writePlain(bytes.NewReader(sqlite), "", keys, &bytes.Buffer{}); err != nil || text != file || len(keys) != 2 || werr != nil {
		t.Errorf("a key file with two keys: %d keys, %v %v", len(keys), err, werr)
	}
	if _, err := yourKey("-", strings.NewReader("# only a comment\n"), io.Discard); err == nil {
		t.Error("a key file without a key passed")
	}
}

// --copy names the copy, and the copy names its database: --db only
// narrows it. A copy the bucket does not have stops.
func TestDatabaseOf(t *testing.T) {
	flags := newFlags("backups download", "")
	app := protocol.DatabaseBackup{Database: "data/app.db", Copies: []protocol.Copy{{ID: "20261127T140000Z-2"}, {ID: "20261126T140000Z-1"}}}
	jobs := protocol.DatabaseBackup{Database: "data/jobs.db", Copies: []protocol.Copy{{ID: "20261127T140000Z-3"}}}
	databases := []protocol.DatabaseBackup{app, jobs}
	if got, err := databaseOf(flags, "my-app", "web-1", databases, "", "20261127T140000Z-3"); err != nil || got.Database != "data/jobs.db" {
		t.Errorf("the copy of jobs: %q, %v", got.Database, err)
	}
	if got, err := databaseOf(flags, "my-app", "web-1", databases, "data/app.db", "20261126T140000Z-1"); err != nil || got.Database != "data/app.db" {
		t.Errorf("with --db: %q, %v", got.Database, err)
	}
	if _, err := databaseOf(flags, "my-app", "web-1", databases, "data/app.db", "20261127T140000Z-3"); err == nil {
		t.Error("--db of a database without the copy: want an error")
	}
	if _, err := databaseOf(flags, "my-app", "web-1", databases, "", "nope"); err == nil || !strings.Contains(err.Error(), "backups --app my-app --server web-1") {
		t.Errorf("a copy the bucket does not have: %v", err)
	}
}

// moin backups download without --copy lists the newest copies and
// stops with the command to type. It never downloads the newest by itself.
func TestDownloadNeedsCopy(t *testing.T) {
	fakeSSH(t, `[{"database": "data/app.db", "copies": [{"id": "20261127T140000Z-2", "at": "2026-11-27T14:00:00Z"}]}]`)
	err := backups(t.Context(), []string{"download", "--app", "shop", "--server", "web-1"}, strings.NewReader(""), io.Discard)
	want := "moin backups download needs --copy. Type: `moin backups download --app shop --server web-1 --copy <copy>`. The newest copies of shop on web-1:\n  20261127T140000Z-2  bucket  data/app.db"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v", err)
	}
}

// The file is named after the app, the copy and what it holds.
func TestDownloadName(t *testing.T) {
	for _, c := range []struct {
		database, kind string
		several        bool
		want           string
	}{
		{"/data/app.db", "", false, "my-app-c1.db"},
		{"/data/app.db", "", true, "my-app-app-c1.db"},
		{"postgres-db", protocol.DatabasePostgres, false, "my-app-c1.dump"},
		{"postgres-db/other", protocol.DatabasePostgres, true, "my-app-postgres-db-other-c1.dump"},
		{"mysql-db", protocol.DatabaseMySQL, false, "my-app-c1.sql.gz"},
		{"mongo-db", protocol.DatabaseMongo, false, "my-app-c1.archive.gz"},
	} {
		if got := downloadName("my-app", c.database, c.several, "c1", c.kind); got != c.want {
			t.Errorf("%s: %s, want %s", c.database, got, c.want)
		}
	}
}

package protocol

import "time"

// How a restore stands on the server.
const (
	RestoreRunning = "running"
	RestoreDone    = "done"
	RestoreFailed  = "failed"
)

// DatabaseBackup is how one database is backed up. Copies are its copies
// in the bucket, newest first; CopiedAt is the newest. Undos are the
// states before its restores, kept on the server: going back to one
// undoes that restore. CheckedAt is the newest daily check: it restored
// the newest copy into a throwaway database and read it, and CheckError
// says why it failed. Error says what keeps the backup from working, and
// BucketDown that it is the bucket, not this database. CloudError says
// why no watcher that takes copies took the last one of a server with a
// bucket, and CloudFailingSince since when none did.
type DatabaseBackup struct {
	Database   string     `json:"database"`
	Kind       string     `json:"kind,omitempty"`
	CopiedAt   *time.Time `json:"copied_at,omitempty"`
	Copies     []Copy     `json:"copies,omitempty"`
	Undos      []Copy     `json:"undos,omitempty"`
	CheckedAt  *time.Time `json:"checked_at,omitempty"`
	CheckError string     `json:"check_error,omitempty"`
	// CheckedCopy is the copy the last check that worked restored.
	CheckedCopy string `json:"checked_copy,omitempty"`
	// Checks are the last 10 checks, newest first.
	Checks []Check `json:"checks,omitempty"`
	Error  string  `json:"error,omitempty"`
	// Note says why a service that looks like a database has no backup
	// and needs none: a Redis that is only a cache. Nothing else is set.
	Note       string `json:"note,omitempty"`
	BucketDown bool   `json:"bucket_down,omitempty"`

	CloudError        string     `json:"cloud_error,omitempty"`
	CloudFailingSince *time.Time `json:"cloud_failing_since,omitempty"`
}

// Check is one restore check of a database: when, which copy, and why it failed ("" when it restored).
type Check struct {
	At    time.Time `json:"at"`
	Copy  string    `json:"copy"`
	Error string    `json:"error,omitempty"`
}

// Copy is one copy of a database in the bucket or at a watcher, or one
// state before a restore on the server. Its ID starts with when it was
// taken (NewCopyID).
// Size is 0 when moin does not know it. Plain says a copy in the bucket is
// not encrypted: one from before every copy was. Where names where it
// lives when shown to a person ("bucket", "moin cloud"); empty on the wire
// from a daemon. Folder is a name the server had before a rename, whose
// folder in the bucket holds the copy; empty for the folder of its name.
type Copy struct {
	ID     string    `json:"id"`
	At     time.Time `json:"at"`
	Size   int64     `json:"size"`
	Plain  bool      `json:"plain,omitempty"`
	Where  string    `json:"where,omitempty"`
	Folder string    `json:"folder,omitempty"`
}

// BackupRestore puts one database back: to the copy Copy, or to the state
// Undo before an earlier restore, which undoes that restore. moin builds
// the database beside the live one, stops the app, switches in one step
// and starts it; the live one stays as the undo of this restore.
type BackupRestore struct {
	ID       string `json:"id"`
	App      string `json:"app"`
	Database string `json:"database,omitempty"`
	Copy     string `json:"copy,omitempty"`
	Undo     string `json:"undo,omitempty"`
}

// Encrypted ends the name of every copy in the bucket: an age file.
const Encrypted = ".age"

// CopyFile is the copy id in the folder of a database of kind: a gzipped
// SQLite file, a pg_dump in its custom format, a gzipped dump of MySQL or
// MariaDB, a gzipped archive of mongodump, a zip of ClickHouse's BACKUP,
// or a gzipped dump of Redis, encrypted with age. plain names a copy from
// before every copy was encrypted.
func CopyFile(id, kind string, plain bool) string {
	name := "copies/" + id + ".db.gz"
	switch kind {
	case DatabasePostgres:
		name = "copies/" + id + ".dump"
	case DatabaseMySQL:
		name = "copies/" + id + ".sql.gz"
	case DatabaseMongo:
		name = "copies/" + id + ".archive.gz"
	case DatabaseClickHouse:
		name = "copies/" + id + ".zip"
	case DatabaseRedis:
		name = "copies/" + id + ".rdb.gz"
	}
	if plain {
		return name
	}
	return name + Encrypted
}

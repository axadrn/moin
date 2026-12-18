package protocol

import "time"

const (
	RestoreRunning = "running"
	RestoreDone    = "done"
	RestoreFailed  = "failed"
)

type DatabaseBackup struct {
	Database    string     `json:"database"`
	Kind        string     `json:"kind,omitempty"`
	CopiedAt    *time.Time `json:"copied_at,omitempty"`
	Copies      []Copy     `json:"copies,omitempty"`
	Undos       []Copy     `json:"undos,omitempty"`
	CheckedAt   *time.Time `json:"checked_at,omitempty"`
	CheckError  string     `json:"check_error,omitempty"`
	CheckedCopy string     `json:"checked_copy,omitempty"`
	Checks      []Check    `json:"checks,omitempty"`
	Error       string     `json:"error,omitempty"`
	Note        string     `json:"note,omitempty"`
	BucketDown  bool       `json:"bucket_down,omitempty"`

	CloudError        string     `json:"cloud_error,omitempty"`
	CloudFailingSince *time.Time `json:"cloud_failing_since,omitempty"`
}

type Check struct {
	At    time.Time `json:"at"`
	Copy  string    `json:"copy"`
	Error string    `json:"error,omitempty"`
}

type Copy struct {
	ID     string    `json:"id"`
	At     time.Time `json:"at"`
	Size   int64     `json:"size"`
	Plain  bool      `json:"plain,omitempty"`
	Where  string    `json:"where,omitempty"`
	Folder string    `json:"folder,omitempty"`
}

type BackupRestore struct {
	ID       string `json:"id"`
	App      string `json:"app"`
	Database string `json:"database,omitempty"`
	Copy     string `json:"copy,omitempty"`
	Undo     string `json:"undo,omitempty"`
}

const Encrypted = ".age"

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

package protocol

import "time"

const (
	RestoreRunning = "running"
	RestoreDone    = "done"
	RestoreFailed  = "failed"
)

type DatabaseBackup struct {
	Database      string     `json:"database"`
	Kind          string     `json:"kind,omitempty"`
	BackedUpAt    *time.Time `json:"backed_up_at,omitempty"`
	Backups       []Backup   `json:"backups,omitempty"`
	Undos         []Backup   `json:"undos,omitempty"`
	CheckedAt     *time.Time `json:"checked_at,omitempty"`
	CheckError    string     `json:"check_error,omitempty"`
	CheckedBackup string     `json:"checked_backup,omitempty"`
	Checks        []Check    `json:"checks,omitempty"`
	Error         string     `json:"error,omitempty"`
	BucketDown    bool       `json:"bucket_down,omitempty"`

	CloudError        string     `json:"cloud_error,omitempty"`
	CloudFailingSince *time.Time `json:"cloud_failing_since,omitempty"`
}

type Check struct {
	At     time.Time `json:"at"`
	Backup string    `json:"backup"`
	Error  string    `json:"error,omitempty"`
}

type Backup struct {
	ID    string    `json:"id"`
	At    time.Time `json:"at"`
	Size  int64     `json:"size"`
	Where string    `json:"where,omitempty"`
}

type BackupRestore struct {
	ID       string `json:"id"`
	App      string `json:"app"`
	Database string `json:"database,omitempty"`
	Backup   string `json:"backup,omitempty"`
	Undo     string `json:"undo,omitempty"`
}

const Encrypted = ".age"

func BackupFile(id, kind string) string {
	name := "backups/" + id + ".db.gz"
	switch kind {
	case DatabasePostgres:
		name = "backups/" + id + ".dump"
	case DatabaseMySQL:
		name = "backups/" + id + ".sql.gz"
	case DatabaseMongo:
		name = "backups/" + id + ".archive.gz"
	case DatabaseClickHouse:
		name = "backups/" + id + ".zip"
	}
	return name + Encrypted
}

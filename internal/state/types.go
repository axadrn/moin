package state

import (
	"context"
	"io"
	"slices"
	"time"

	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

type PendingState struct {
	Kinds  []string
	Count  int
	Deploy int
}

func (p *PendingState) Record(kind string) {
	if kind == "" {
		return
	}
	if !slices.Contains(p.Kinds, kind) {
		p.Kinds = append(p.Kinds, kind)
	}
	p.Count++
}

type Options struct {
	Binary      string
	Commands    []runner.Command
	Servers     func() ([]string, error)
	Latest      string
	NoOpen      bool
	Stdout      io.Writer
	Status      func(ctx context.Context, server string) (daemon.Status, error)
	Bucket      func(ctx context.Context, server string) (daemon.BucketCheck, *daemon.BackupKey, error)
	Backups     func(ctx context.Context, server, app string, said io.Writer) ([]protocol.DatabaseBackup, error)
	Unreachable func(error) string
	Check       func(database protocol.DatabaseBackup, now time.Time) string
}

type RunRequest struct {
	Args   []string `json:"args"`
	Inputs []string `json:"inputs,omitempty"`
}

type RunSnapshot struct {
	ID        string             `json:"id"`
	Line      string             `json:"line"`
	Reads     bool               `json:"reads"`
	Ended     bool               `json:"ended"`
	Err       string             `json:"err,omitempty"`
	Lines     []string           `json:"lines,omitempty"`
	Pending   *terminal.Question `json:"pending,omitempty"`
	StartedAt time.Time          `json:"started_at"`
	TookMS    int64              `json:"took_ms,omitempty"`
}

type Event struct {
	Kind     string             `json:"kind"`
	Line     string             `json:"line,omitempty"`
	Question *terminal.Question `json:"question,omitempty"`
	Ended    bool               `json:"ended,omitempty"`
	Err      string             `json:"err,omitempty"`
	TookMS   int64              `json:"took_ms,omitempty"`
}

type Overview struct {
	Servers   []ServerView
	Apps      []AppView
	Backups   []BackupView
	Needs     []NeedView
	Cloud     CloudView
	ActiveRun *RunSnapshot
	CheckedAt time.Time
	Error     string
}

type ServerView struct {
	Name         string
	Version      string
	Latest       string
	Outdated     bool
	OtherVersion bool
	Cloud        bool
	PublicSSH    bool
	Tailscale    bool
	Tunnel       *bool
	Online       bool
	Error        string
	AppCount     int
	NeedsCount   int
	Apps         []AppView
	Needs        []NeedView
}

type AppView struct {
	Server         string
	Name           string
	Deploy         int
	State          string
	Running        bool
	Stopped        bool
	NeedsRestart   bool
	PendingChanges []string
	PendingCount   int
	Addresses      []string
	Password       bool
	Catalog        string
	Version        string
	Origin         string
	PreviewOf      string
}

func (a AppView) PendingSummary() string {
	summary := daemon.PendingSummary(a.PendingChanges, a.PendingCount)
	if summary == "" && a.NeedsRestart {
		return daemon.PendingSummary([]string{"env"}, 1)
	}
	return summary
}

type SnapshotView struct {
	ID      string
	Where   string
	Target  string
	At      time.Time
	Ago     string
	Size    int64
	Checked bool
}

type UndoView struct {
	ID   string
	At   time.Time
	Ago  string
	Size int64
}

type CheckView struct {
	At     time.Time
	Ago    string
	Backup string
	Error  string
}

type BackupView struct {
	Server        string
	App           string
	Database      string
	Kind          string
	Where         string
	Target        string
	CheckLine     string
	Error         string
	CloudError    string
	Count         int
	LatestID      string
	LatestAgo     string
	CheckedAgo    string
	CheckedBackup string
	CheckError    string
	Snapshots     []SnapshotView
	Undos         []UndoView
	Checks        []CheckView
}

type CloudUptimeView struct {
	H24 float64 `json:"24h"`
	D7  float64 `json:"7d"`
	D30 float64 `json:"30d"`
	D90 float64 `json:"90d"`
}

type CloudDomainView struct {
	Name       string
	State      string
	OK         bool
	CheckedAt  time.Time
	Checked    string
	StatusCode int
	Uptime     *CloudUptimeView
}

type CloudStatusPageView struct {
	Slug    string
	Title   string
	URL     string
	Domains []string
	Enabled bool
}

type CloudHeartbeatView struct {
	Name         string
	State        string
	EverySeconds int
	GraceSeconds int
	LastPing     *time.Time
	DownSince    *time.Time
}

type CloudBackupView struct {
	ID       string
	Server   string
	App      string
	Database string
	Size     int64
	At       time.Time
}

type CloudServerView struct {
	Name     string
	Cloud    bool
	Error    string
	OK       bool
	Silent   bool
	State    string
	Reported string
	Version  string
	Apps     int
	Domains  []CloudDomainView
}

type CloudOutageView struct {
	Server    string
	Domain    string
	Reason    string
	StartedAt time.Time
	EndedAt   *time.Time
	Active    bool
}

type CloudView struct {
	SignedIn          bool
	Message           string
	Mail              string
	Status            string
	Plan              string
	TrialDaysLeft     int
	Billing           string
	Storage           int64
	StorageLimit      int64
	StorageBytes      int64
	StorageLimitBytes int64
	KeepBackups       int
	Servers           []CloudServerView
	Outages           []CloudOutageView
	Backups           []CloudBackupView
	StatusPages       []CloudStatusPageView
	Heartbeats        []CloudHeartbeatView
	Error             string
}

type NeedView struct {
	Server  string
	Text    string
	Command string
	Soft    bool
}

type KeyView struct {
	Name        string
	Fingerprint string
}

type RegistryView struct {
	Registry string
	User     string
}

type NetworkAppView struct {
	App     string
	Service string
	Answers string
}

type NetworkView struct {
	Name string
	Apps []NetworkAppView
}

type BucketView struct {
	Name         string
	Endpoint     string
	Locked       bool
	Cloud        bool
	Error        string
	KeyPublic    string
	KeyConfirmed bool
}

type DomainView struct {
	Domain  string
	Service string
}

type DeployView struct {
	Number int
	When   string
	From   string
	Status string
	Live   bool
	Took   string
	What   string
}

type PasswordView struct {
	Enabled bool
	User    string
}

type FollowView struct {
	Repo    string
	Branch  string
	Path    string
	Image   string
	Problem string
}

type PreviewItemView struct {
	App     string
	Branch  string
	Domain  string
	Commit  string
	Running bool
}

type PreviewView struct {
	Repo    string
	Domain  string
	Base    string
	Problem string
	Items   []PreviewItemView
}

type AppBackups struct {
	Every   string
	Keep    string
	Files   bool
	Backups []BackupView
	Error   string
}

type AppSettings struct {
	Password PasswordView
	Follow   FollowView
	Preview  *PreviewView
	Networks []NetworkView
	Errors   []string
}

type ServerTopView struct {
	Server      string       `json:"server"`
	At          time.Time    `json:"at,omitzero"`
	CPU         float64      `json:"cpu"`
	CPUs        int          `json:"cpus"`
	Load1       float64      `json:"load1"`
	MemUsed     int64        `json:"mem_used"`
	MemTotal    int64        `json:"mem_total"`
	MemPercent  float64      `json:"mem_percent"`
	DiskUsed    int64        `json:"disk_used"`
	DiskTotal   int64        `json:"disk_total"`
	DiskPercent float64      `json:"disk_percent"`
	Apps        []AppTopView `json:"apps"`
	Error       string       `json:"error,omitempty"`
}

type AppTopView struct {
	Name       string  `json:"name"`
	Containers int     `json:"containers"`
	CPU        float64 `json:"cpu"`
	MemUsed    int64   `json:"mem_used"`
	MemLimit   int64   `json:"mem_limit"`
	MemPercent float64 `json:"mem_percent"`
	DiskUsed   int64   `json:"disk_used"`
}

type HistoryEntryView struct {
	ID     int64     `json:"id"`
	Server string    `json:"server,omitempty"`
	At     time.Time `json:"at"`
	Ago    string    `json:"-"`
	Who    string    `json:"who"`
	App    string    `json:"app,omitempty"`
	Action string    `json:"action"`
	Detail string    `json:"detail,omitempty"`
	OK     bool      `json:"ok"`
	Error  string    `json:"error,omitempty"`
}

type ServerAccess struct {
	Keys       []KeyView
	Alerts     []string
	Registries []RegistryView
	Networks   []NetworkView
	Errors     []string
}

type CatalogEntry struct {
	Name     string `json:"name"`
	Title    string `json:"title"`
	Pitch    string `json:"pitch"`
	Category string `json:"category"`
	Website  string `json:"website"`
	Login    string `json:"login,omitempty"`
}

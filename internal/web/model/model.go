package model

import (
	"context"
	"io"
	"time"

	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

type Options struct {
	Binary      string
	Commands    []runner.Command
	Servers     []string
	Latest      string
	NoOpen      bool
	Stdout      io.Writer
	Status      func(ctx context.Context, server string) (daemon.Status, error)
	Backups     func(ctx context.Context, server, app string, said io.Writer) ([]protocol.DatabaseBackup, error)
	Unreachable func(error) string
	Check       func(database protocol.DatabaseBackup, now time.Time) string
}

type RunRequest struct {
	Args []string `json:"args"`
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
	ActiveRun *RunSnapshot
	CheckedAt time.Time
}

type ServerView struct {
	Name       string
	Version    string
	Latest     string
	Outdated   bool
	Cloud      bool
	PublicSSH  bool
	Online     bool
	Error      string
	AppCount   int
	NeedsCount int
	Needs      []NeedView
}

type AppView struct {
	Server    string
	Name      string
	Deploy    int
	State     string
	Running   bool
	Stopped   bool
	Addresses []string
	Password  bool
	Catalog   string
	Version   string
}

type BackupView struct {
	Server        string
	App           string
	Database      string
	Kind          string
	CheckLine     string
	Error         string
	CloudError    string
	Count         int
	LatestID      string
	LatestAgo     string
	CheckedAgo    string
	CheckedBackup string
	CheckError    string
}

type NeedView struct {
	Server  string
	Text    string
	Command string
	Soft    bool
}

package model

import (
	"github.com/axadrn/moin/internal/state"
	"github.com/axadrn/moin/internal/ui/terminal"
)

type Options = state.Options
type RunRequest = state.RunRequest
type RunSnapshot = state.RunSnapshot

type Snapshot struct {
	RunSnapshot
	Args      []string `json:"args,omitempty"`
	PendingID string   `json:"pending_id,omitempty"`
}

type Event struct {
	Kind       string             `json:"kind"`
	Line       string             `json:"line,omitempty"`
	QuestionID string             `json:"question_id,omitempty"`
	Question   *terminal.Question `json:"question,omitempty"`
	Snapshot   *Snapshot          `json:"-"`
	Ended      bool               `json:"ended,omitempty"`
	Err        string             `json:"err,omitempty"`
	TookMS     int64              `json:"took_ms,omitempty"`
}
type Overview = state.Overview
type ServerView = state.ServerView
type AppView = state.AppView
type SnapshotView = state.SnapshotView
type BackupView = state.BackupView
type CloudUptimeView = state.CloudUptimeView
type CloudDomainView = state.CloudDomainView
type CloudStatusPageView = state.CloudStatusPageView
type CloudHeartbeatView = state.CloudHeartbeatView
type CloudBackupView = state.CloudBackupView
type CloudServerView = state.CloudServerView
type CloudOutageView = state.CloudOutageView
type CloudView = state.CloudView
type NeedView = state.NeedView
type KeyView = state.KeyView
type NetworkView = state.NetworkView
type BucketView = state.BucketView
type DomainView = state.DomainView
type DeployView = state.DeployView
type FollowView = state.FollowView
type PreviewItemView = state.PreviewItemView
type PreviewView = state.PreviewView
type AppBackups = state.AppBackups
type AppSettings = state.AppSettings
type ServerTopView = state.ServerTopView
type AppTopView = state.AppTopView
type HistoryEntryView = state.HistoryEntryView
type ServerAccess = state.ServerAccess
type CatalogEntry = state.CatalogEntry

var (
	AppSourceLabel       = state.AppSourceLabel
	FollowLabel          = state.FollowLabel
	CloudPlanLabel       = state.CloudPlanLabel
	CloudPlanShort       = state.CloudPlanShort
	CloudOutageTarget    = state.CloudOutageTarget
	FormatUptime         = state.FormatUptime
	FormatUptimeWindows  = state.FormatUptimeWindows
	BackupDestination    = state.BackupDestination
	GroupCloudDomains    = state.GroupCloudDomains
	CloudDomainSummary   = state.CloudDomainSummary
	CloudServerState     = state.CloudServerState
	FilterCloudOutages   = state.FilterCloudOutages
	FilterCloudBackups   = state.FilterCloudBackups
	CountCloudBackupApps = state.CountCloudBackupApps
	OutageTime           = state.OutageTime
)

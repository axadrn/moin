package model

import "github.com/axadrn/moin/internal/state"

type Options = state.Options
type RunRequest = state.RunRequest
type RunSnapshot = state.RunSnapshot
type Event = state.Event
type Overview = state.Overview
type ServerView = state.ServerView
type AppView = state.AppView
type SnapshotView = state.SnapshotView
type UndoView = state.UndoView
type CheckView = state.CheckView
type BackupView = state.BackupView
type CloudDomainView = state.CloudDomainView
type GroupedCloudDomain = state.GroupedCloudDomain
type CloudBackupView = state.CloudBackupView
type CloudServerView = state.CloudServerView
type CloudOutageView = state.CloudOutageView
type CloudView = state.CloudView
type NeedView = state.NeedView
type KeyView = state.KeyView
type RegistryView = state.RegistryView
type NetworkAppView = state.NetworkAppView
type NetworkView = state.NetworkView
type BucketView = state.BucketView
type DomainView = state.DomainView
type DeployView = state.DeployView
type PasswordView = state.PasswordView
type FollowView = state.FollowView
type AppBackups = state.AppBackups
type AppSettings = state.AppSettings
type ServerAccess = state.ServerAccess
type CatalogEntry = state.CatalogEntry

func BackupDestination(bucket BucketView, cloud bool) string {
	return state.BackupDestination(bucket, cloud)
}

func GroupCloudDomains(domains []CloudDomainView) []GroupedCloudDomain {
	return state.GroupCloudDomains(domains)
}

func CloudDomainSummary(domains []CloudDomainView) string {
	return state.CloudDomainSummary(domains)
}

func CloudServerState(s CloudServerView) string {
	return state.CloudServerState(s)
}

func FilterCloudOutages(outages []CloudOutageView, server string) []CloudOutageView {
	return state.FilterCloudOutages(outages, server)
}

func FilterCloudBackups(backups []CloudBackupView, server string) []CloudBackupView {
	return state.FilterCloudBackups(backups, server)
}

func CountCloudBackupApps(backups []CloudBackupView) int {
	return state.CountCloudBackupApps(backups)
}

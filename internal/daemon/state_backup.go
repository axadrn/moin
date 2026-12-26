package daemon

import (
	"cmp"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"

	"github.com/axadrn/moin/protocol"
)

const (
	stateBackupKey    = "_state"
	stateBackupSuffix = ".sqlite.gz" + protocol.Encrypted
)

func stateObjectKey(folder, id string) *string {
	return aws.String(folder + "/backups/" + id + stateBackupSuffix)
}

func (b *backups) stateWhere() (*Bucket, string, error) {
	config, err := b.configNow()
	if config.Bucket == nil {
		return nil, "", cmp.Or(err, noBucket(config.Name))
	}
	name := cmp.Or(b.other, config.Name)
	return config.Bucket, strings.Trim(path.Join(config.Bucket.Path, name, stateBackupKey), "/"), nil
}

func (b *backups) stateBackupStatus() *state {
	if b.states[stateBackupKey] == nil {
		b.states[stateBackupKey] = &state{}
	}
	return b.states[stateBackupKey]
}

func (b *backups) backupStateIfDue(ctx context.Context) {
	if !b.on() || !exists(filepath.Join(b.stateDir(), stateFile)) {
		return
	}
	b.mu.Lock()
	backedUp := b.stateBackupStatus().LastBackup
	b.mu.Unlock()
	if time.Since(backedUp) < defaultEvery && !backedUp.After(time.Now()) {
		return
	}
	err := b.backupStateDue(ctx)
	b.mu.Lock()
	s := b.stateBackupStatus()
	if err == nil {
		s.BackupError, s.BucketDown, s.FailingSince = "", false, time.Time{}
	} else {
		slog.Error("backup: state backup failed", "error", err)
		if s.BackupError == "" {
			s.FailingSince = time.Now().UTC()
		}
		var down bucketError
		s.BackupError, s.BucketDown = err.Error(), errors.As(err, &down)
	}
	b.mu.Unlock()
	b.saveStates()
}

func (b *backups) backupStateDue(ctx context.Context) error {
	list, err := b.listStateBackups(ctx)
	if err != nil {
		return fmt.Errorf("back up %s: %w", stateFile, err)
	}
	for len(list) > 0 && list[0].At.After(time.Now()) {
		list = list[1:]
	}
	if len(list) > 0 && time.Since(list[0].At) < defaultEvery {
		b.mu.Lock()
		b.stateBackupStatus().LastBackup = list[0].At
		b.mu.Unlock()
		return nil
	}
	at := time.Now().UTC().Truncate(time.Second)
	id := protocol.NewBackupID(at)
	file, size, err := b.backupStateToFile(ctx)
	if err != nil {
		return fmt.Errorf("back up %s: %w", stateFile, err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	bucket, folder, err := b.stateWhere()
	if err == nil {
		err = uploadToBucket(ctx, bucket, stateObjectKey(folder, id), file, size)
	}
	if err != nil {
		return fmt.Errorf("back up %s: %w", stateFile, err)
	}
	b.mu.Lock()
	if s := b.stateBackupStatus(); at.After(s.LastBackup) {
		s.LastBackup = at
	}
	b.mu.Unlock()
	if err := b.pruneStateBackups(ctx, append([]protocol.Backup{{ID: id, At: at}}, list...)); err != nil {
		slog.Warn("backup: prune old state backups failed", "error", err)
	}
	return nil
}

func (b *backups) backupStateToFile(ctx context.Context) (*os.File, int64, error) {
	src := filepath.Join(b.stateDir(), stateFile)
	tempDir := b.apps.tempDir()
	if err := os.MkdirAll(tempDir, 0o700); err != nil {
		return nil, 0, err
	}
	if err := room(tempDir, fileSize(src)); err != nil {
		return nil, 0, err
	}
	work, err := os.MkdirTemp(tempDir, tempName("state-backup-*"))
	if err != nil {
		return nil, 0, err
	}
	defer os.RemoveAll(work)
	snap := filepath.Join(work, stateFile)
	if err := vacuumStateSnapshot(ctx, src, snap); err != nil {
		return nil, 0, err
	}
	out, err := b.encryptGzipSnapshot(tempDir, snap)
	if err != nil {
		return nil, 0, err
	}
	return out, fileSize(snap), nil
}

func vacuumStateSnapshot(ctx context.Context, src, snap string) error {
	db, err := sql.Open("sqlite", sqliteURI(src, "_pragma=busy_timeout(10000)"))
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `VACUUM INTO '`+strings.ReplaceAll(snap, `'`, `''`)+`'`)
	db.Close()
	return err
}

func (b *backups) encryptGzipSnapshot(tempDir, snap string) (*os.File, error) {
	in, err := os.Open(snap)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	out, err := os.CreateTemp(tempDir, tempName("state-*.age"))
	if err != nil {
		return nil, err
	}
	encrypted, err := b.encrypt(out)
	if err != nil {
		out.Close()
		os.Remove(out.Name())
		return nil, err
	}
	zipped := gzip.NewWriter(encrypted)
	_, copyErr := io.Copy(zipped, in)
	err = errors.Join(copyErr, zipped.Close(), encrypted.Close())
	if err == nil {
		err = out.Sync()
	}
	if err != nil {
		out.Close()
		os.Remove(out.Name())
		return nil, err
	}
	return out, nil
}

func (b *backups) listStateBackups(ctx context.Context) ([]protocol.Backup, error) {
	bucket, folder, err := b.stateWhere()
	if err != nil {
		return nil, err
	}
	return listBucketBackups(ctx, bucket, folder, stateBackupSuffix)
}

func (b *backups) pruneStateBackups(ctx context.Context, list []protocol.Backup) error {
	if len(list) == 0 {
		return nil
	}
	before := list[0].At.Add(-defaultKeep)
	var err error
	for index, backup := range list {
		if index < keepNewest || !backup.At.Before(before) {
			continue
		}
		bucket, folder, whereErr := b.stateWhere()
		if whereErr != nil {
			err = errors.Join(err, whereErr)
			continue
		}
		err = errors.Join(err, deleteFromBucket(ctx, bucket, stateObjectKey(folder, backup.ID)))
	}
	return err
}

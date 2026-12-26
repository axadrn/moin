package service

import (
	"bufio"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"filippo.io/age"
	_ "modernc.org/sqlite"
)

const (
	DBBackupPrefix   = "cloud-db/"
	dbBackupSuffix   = ".sqlite.gz.age"
	dbBackupLayout   = "20060102T150405.000Z"
	DBBackupInterval = 5 * time.Minute
	dbBackupTimeout  = 2 * time.Minute
	dbBackupMaxAge   = time.Hour
)

var ErrNoDBBackup = errors.New("no database backup in the bucket")

type DBBackup struct {
	dbPath    string
	bucket    *Bucket
	recipient age.Recipient
	interval  time.Duration
}

type DBBackupCheck struct {
	Key        string
	Workspaces int
}

func NewDBBackup(dbPath string, bucket *Bucket, publicKey string, interval time.Duration) (*DBBackup, error) {
	recipient, err := age.ParseHybridRecipient(strings.TrimSpace(publicKey))
	if err != nil {
		return nil, fmt.Errorf("database backup public key is invalid: %w", err)
	}
	if interval <= 0 {
		interval = DBBackupInterval
	}
	return &DBBackup{
		dbPath:    dbPath,
		bucket:    bucket,
		recipient: recipient,
		interval:  interval,
	}, nil
}

func (b *DBBackup) Run(ctx context.Context) {
	ticker := time.NewTicker(b.interval)
	defer ticker.Stop()
	for {
		b.runOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (b *DBBackup) runOnce(ctx context.Context) {
	runCtx, cancel := context.WithTimeout(ctx, dbBackupTimeout)
	defer cancel()
	key, err := b.BackupOnce(runCtx)
	if err == nil {
		slog.Info("db backup uploaded", "key", key)
		return
	}
	if ctx.Err() == nil {
		slog.Error("db backup failed", "error", err)
	}
}

func (b *DBBackup) BackupOnce(ctx context.Context) (string, error) {
	return b.BackupAt(ctx, time.Now().UTC())
}

func (b *DBBackup) BackupAt(ctx context.Context, at time.Time) (string, error) {
	dir, err := os.MkdirTemp("", "cloud-db-backup-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)

	snapshot := filepath.Join(dir, "cloud.db")
	if err := snapshotSQLite(ctx, b.dbPath, snapshot); err != nil {
		return "", fmt.Errorf("snapshot database: %w", err)
	}

	archivePath := filepath.Join(dir, "backup"+dbBackupSuffix)
	size, err := compressAndEncryptFile(snapshot, archivePath, b.recipient)
	if err != nil {
		return "", err
	}

	archive, err := os.Open(archivePath)
	if err != nil {
		return "", err
	}
	defer archive.Close()

	key := DBBackupPrefix + at.UTC().Format(dbBackupLayout) + dbBackupSuffix
	if err := b.bucket.Put(ctx, key, archive, size); err != nil {
		return "", fmt.Errorf("upload database backup: %w", err)
	}
	return key, nil
}

func snapshotSQLite(ctx context.Context, src, dst string) error {
	dsn := (&url.URL{Scheme: "file", OmitHost: true, Path: src, RawQuery: "_pragma=busy_timeout(5000)"}).String()
	database, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	defer database.Close()
	database.SetMaxOpenConns(1)
	_, err = database.ExecContext(ctx, `VACUUM INTO '`+strings.ReplaceAll(dst, `'`, `''`)+`'`)
	return err
}

func compressAndEncryptFile(src, dst string, recipient age.Recipient) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	encrypted, err := age.Encrypt(out, recipient)
	if err != nil {
		out.Close()
		return 0, fmt.Errorf("encrypt database backup: %w", err)
	}
	zipped := gzip.NewWriter(encrypted)
	_, copyErr := io.Copy(zipped, in)
	zipErr := zipped.Close()
	encErr := encrypted.Close()
	syncErr := out.Sync()
	closeErr := out.Close()
	if err := errors.Join(copyErr, zipErr, encErr, syncErr, closeErr); err != nil {
		return 0, err
	}
	info, err := os.Stat(dst)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func ParseDBBackupKey(raw string) (*age.HybridIdentity, error) {
	for line := range strings.Lines(raw) {
		if key, err := age.ParseHybridIdentity(strings.TrimSpace(line)); err == nil {
			return key, nil
		}
	}
	return nil, errors.New("database backup private key must start with AGE-SECRET-KEY-PQ-1")
}

func LatestDBBackup(ctx context.Context, bucket *Bucket) (string, error) {
	keys, err := bucket.List(ctx, DBBackupPrefix)
	if err != nil {
		return "", err
	}
	latest := ""
	var latestTime time.Time
	for _, key := range keys {
		ts, ok := parseDBBackupTime(key)
		if !ok {
			continue
		}
		if latest == "" || ts.After(latestTime) {
			latest = key
			latestTime = ts
		}
	}
	if latest == "" {
		return "", ErrNoDBBackup
	}
	return latest, nil
}

func parseDBBackupTime(key string) (time.Time, bool) {
	if !strings.HasPrefix(key, DBBackupPrefix) || !strings.HasSuffix(key, dbBackupSuffix) {
		return time.Time{}, false
	}
	base := strings.TrimSuffix(strings.TrimPrefix(key, DBBackupPrefix), dbBackupSuffix)
	if strings.Contains(base, "/") {
		return time.Time{}, false
	}
	ts, err := time.Parse(dbBackupLayout, base)
	if err != nil || ts.UTC().Format(dbBackupLayout) != base {
		return time.Time{}, false
	}
	return ts, true
}

func RestoreDBBackup(ctx context.Context, bucket *Bucket, key age.Identity, dest string, ifMissing, ifBackupExists bool) (string, error) {
	if ifMissing {
		exists, err := fileExists(dest)
		if err != nil || exists {
			return "", err
		}
	}
	backupKey, err := LatestDBBackup(ctx, bucket)
	if errors.Is(err, ErrNoDBBackup) && ifBackupExists {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if key == nil {
		return "", errors.New("need a database backup private key to restore")
	}
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmpDir, err := os.MkdirTemp(dir, ".restore-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	tmpFile := filepath.Join(tmpDir, "cloud.db")
	if _, err := downloadAndVerifyDB(ctx, bucket, backupKey, key, tmpFile); err != nil {
		return "", err
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err := os.Remove(dest + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	if err := syncDir(dir); err != nil {
		return "", err
	}
	if err := os.Rename(tmpFile, dest); err != nil {
		return "", err
	}
	if err := syncDir(dir); err != nil {
		return "", err
	}
	return backupKey, nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

func RestoreCheckDBBackup(ctx context.Context, bucket *Bucket, key age.Identity) (DBBackupCheck, error) {
	if key == nil {
		return DBBackupCheck{}, errors.New("need a database backup private key")
	}
	backupKey, err := LatestDBBackup(ctx, bucket)
	if err != nil {
		return DBBackupCheck{}, err
	}
	ts, ok := parseDBBackupTime(backupKey)
	if !ok {
		return DBBackupCheck{}, fmt.Errorf("the newest database backup %s has no readable time", backupKey)
	}
	if backupAge := time.Since(ts); backupAge > dbBackupMaxAge {
		return DBBackupCheck{}, fmt.Errorf("the newest database backup is %s old (older than 1 hour)", backupAge.Round(time.Second))
	}
	dir, err := os.MkdirTemp("", "cloud-restore-check-*")
	if err != nil {
		return DBBackupCheck{}, err
	}
	defer os.RemoveAll(dir)

	workspaces, err := downloadAndVerifyDB(ctx, bucket, backupKey, key, filepath.Join(dir, "check.db"))
	if err != nil {
		return DBBackupCheck{}, err
	}
	if workspaces <= 0 {
		return DBBackupCheck{}, errors.New("the restored database has no workspaces")
	}
	return DBBackupCheck{Key: backupKey, Workspaces: workspaces}, nil
}

func downloadAndVerifyDB(ctx context.Context, bucket *Bucket, backupKey string, key age.Identity, dest string) (int, error) {
	body, err := bucket.Get(ctx, backupKey)
	if err != nil {
		return 0, fmt.Errorf("download database backup %s: %w", backupKey, err)
	}
	defer body.Close()

	if err := decryptDBBackup(body, key, dest); err != nil {
		return 0, err
	}
	workspaces, err := verifySQLite(ctx, dest)
	if err != nil {
		return 0, fmt.Errorf("verify database backup %s: %w", backupKey, err)
	}
	return workspaces, nil
}

func decryptDBBackup(body io.Reader, key age.Identity, dest string) error {
	plain, err := age.Decrypt(body, key)
	var wrong *age.NoIdentityMatchError
	if errors.As(err, &wrong) {
		return errors.New("this key cannot open the database backup")
	}
	if err != nil {
		return fmt.Errorf("decrypt database backup: %w", err)
	}
	buffered := bufio.NewReader(plain)
	unzipped, err := gzip.NewReader(buffered)
	if err != nil {
		return fmt.Errorf("read gzip backup: %w", err)
	}
	unzipped.Multistream(false)
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		unzipped.Close()
		return err
	}
	_, copyErr := io.Copy(out, unzipped)
	zipErr := unzipped.Close()
	var tailErr error
	if copyErr == nil && zipErr == nil {
		tailErr = verifyNoTrailingBytes(buffered)
	}
	syncErr := out.Sync()
	closeErr := out.Close()
	if err := errors.Join(copyErr, zipErr, tailErr, syncErr, closeErr); err != nil {
		os.Remove(dest)
		return err
	}
	return nil
}

func verifyNoTrailingBytes(r io.Reader) error {
	n, err := io.Copy(io.Discard, r)
	if err != nil {
		return fmt.Errorf("verify encrypted stream end: %w", err)
	}
	if n != 0 {
		return errors.New("extra bytes after the gzip backup")
	}
	return nil
}

func fileExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func verifySQLite(ctx context.Context, path string) (int, error) {
	dsn := (&url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: "mode=ro"}).String()
	database, err := sql.Open("sqlite", dsn)
	if err != nil {
		return 0, err
	}
	defer database.Close()
	var integrity string
	if err := database.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); err != nil {
		return 0, fmt.Errorf("integrity check: %w", err)
	}
	if integrity != "ok" {
		return 0, fmt.Errorf("integrity check failed: %s", integrity)
	}
	var workspaces int
	if err := database.QueryRowContext(ctx, `SELECT count(*) FROM workspaces`).Scan(&workspaces); err != nil {
		return 0, fmt.Errorf("count workspaces: %w", err)
	}
	return workspaces, nil
}

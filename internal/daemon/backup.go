package daemon

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"filippo.io/age"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/protocol"
)

type engine interface {
	Backup(ctx context.Context, w io.Writer) error
	Restore(ctx context.Context, from source, id string) error
	Recover(ctx context.Context, mark restoreMark) (switched bool, err error)
	Check(ctx context.Context, from source) error
	Size(ctx context.Context) (int64, error)
	Undos(ctx context.Context) ([]protocol.Backup, error)
	Drop(ctx context.Context, id string) error
}

type source struct {
	backup io.Reader
	undo   string
	size   int64
}

const (
	day        = 24 * time.Hour
	stallLimit = 30 * time.Minute
	sizeNote   = "database-size"
)

type backups struct {
	apps     *apps
	load     func() (Config, error)
	configMu sync.Mutex
	good     Config
	mistake  error

	mu           sync.Mutex
	states       map[string]*state
	loaded       bool
	recoverFails map[string]int
	ticking      sync.Mutex
	looking      sync.Mutex
	found        map[string][]protocol.Database
	foundAt      time.Time
	other        string
	key          age.Identity
}

type state struct {
	LastBackup        time.Time `json:"last_backup,omitzero"`
	BackupError       string    `json:"backup_error,omitempty"`
	BucketDown        bool      `json:"bucket_down,omitempty"`
	FailingSince      time.Time `json:"failing_since,omitzero"`
	CheckedAt         time.Time `json:"checked_at,omitzero"`
	CheckError        string    `json:"check_error,omitempty"`
	CheckedBackup     string    `json:"checked_backup,omitempty"`
	CloudTried        time.Time `json:"cloud_tried,omitzero"`
	CloudError        string    `json:"cloud_error,omitempty"`
	CloudFailingSince time.Time `json:"cloud_failing_since,omitzero"`
	pausedAt          time.Time
}

func newBackups(a *apps) *backups {
	b := &backups{apps: a, states: map[string]*state{}, recoverFails: map[string]int{}, load: LoadConfig}
	b.loadStates()
	return b
}

func (b *backups) configNow() (Config, error) {
	config, err := b.load()
	b.configMu.Lock()
	defer b.configMu.Unlock()
	if b.mistake = err; err == nil {
		b.good = config
	}
	return b.good, b.mistake
}

func (b *backups) config() Config {
	config, _ := b.configNow()
	return config
}

func (b *backups) stateDir() string { return filepath.Dir(b.apps.dir) }

func (b *backups) loadStates() {
	states, err := readStates(b.stateDir())
	if err != nil {
		slog.Error("backup: read the state", "error", err)
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.states = states
	b.loaded = true
}

func (b *backups) statesLoaded() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.loaded
}

func (b *backups) saveStates() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.loaded {
		slog.Warn("backup: skip saving state until reading the previous state succeeds")
		return
	}
	if err := writeStates(b.stateDir(), b.states); err != nil {
		slog.Error("backup: write down the state", "error", err)
	}
}

func readStates(dir string) (map[string]*state, error) {
	db, err := openState(dir)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT database, last_backup, backup_error, bucket_down, failing_since, checked_at, check_error, checked_backup, cloud_tried, cloud_error, cloud_failing_since FROM backups`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := map[string]*state{}
	for rows.Next() {
		var database string
		s := &state{}
		err := rows.Scan(&database, &s.LastBackup, &s.BackupError, &s.BucketDown, &s.FailingSince, &s.CheckedAt, &s.CheckError, &s.CheckedBackup, &s.CloudTried, &s.CloudError, &s.CloudFailingSince)
		if err != nil {
			return nil, err
		}
		states[database] = s
	}
	return states, rows.Err()
}

func writeStates(dir string, states map[string]*state) error {
	return changeState(dir, func(tx *sql.Tx) error {
		return insertBackupStates(tx, states)
	})
}

func insertBackupStates(tx *sql.Tx, states map[string]*state) error {
	if _, err := tx.Exec(`DELETE FROM backups`); err != nil {
		return err
	}
	for database, s := range states {
		_, err := tx.Exec(`INSERT INTO backups (database, last_backup, backup_error, bucket_down, failing_since, checked_at, check_error, checked_backup, cloud_tried, cloud_error, cloud_failing_since)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			database, s.LastBackup, s.BackupError, s.BucketDown, s.FailingSince, s.CheckedAt, s.CheckError, s.CheckedBackup, s.CloudTried, s.CloudError, s.CloudFailingSince)
		if err != nil {
			return err
		}
	}
	return nil
}

func (b *backups) engine(app string, database protocol.Database) engine {
	switch database.Kind {
	case protocol.DatabaseSQLite:
		return &sqliteEngine{b: b, app: app, database: database}
	case protocol.DatabasePostgres:
		return &postgresEngine{b: b, app: app, database: database}
	case protocol.DatabaseMySQL:
		return newMySQLEngine(b, app, database)
	case protocol.DatabaseMongo:
		return newMongoEngine(b, app, database)
	case protocol.DatabaseClickHouse:
		return newClickhouseEngine(b, app, database)
	case protocol.DatabaseFiles:
		return newFilesEngine(b, app, database)
	}
	return nil
}

func (b *backups) otherServices(app, service string) ([]string, error) {
	var config struct {
		Services map[string]json.RawMessage `json:"services"`
	}
	body, err := os.ReadFile(b.apps.composeJSON(app))
	if err != nil {
		return nil, fmt.Errorf("read %s compose file: %w", app, err)
	}
	if err := json.Unmarshal(body, &config); err != nil {
		return nil, fmt.Errorf("read %s compose file: %w", app, err)
	}
	others := []string{}
	for name := range config.Services {
		if name != service {
			others = append(others, name)
		}
	}
	return others, nil
}

func stateKey(app string, database protocol.Database) string {
	if database.Service != "" {
		return app + "/" + database.Service + "/" + database.Name
	}
	return database.HostPath
}

func (b *backups) state(app string, database protocol.Database) *state {
	k := stateKey(app, database)
	if b.states[k] == nil {
		b.states[k] = &state{}
	}
	return b.states[k]
}

func (b *backups) configure(config Config) {
	b.load = func() (Config, error) { return config, nil }
}

func (b *backups) on() bool { return b.config().Bucket != nil }

var errNoBucket = errors.New("no bucket yet")

func noBucket(server string) error {
	return fmt.Errorf("%w: set one with `%s`", errNoBucket, serverCommand(server, "backup", "set", "--bucket", "<name>"))
}

func (b *backups) where(app string, database protocol.Database) (*Bucket, string, error) {
	config, err := b.configNow()
	if config.Bucket == nil {
		return nil, "", cmp.Or(err, noBucket(config.Name))
	}
	config.Name = cmp.Or(b.other, config.Name)
	return config.Bucket, databaseKey(config, app, database.Path), nil
}

func databaseKey(config Config, app, database string) string {
	name := strings.NewReplacer("%", "%25", "~", "%7E", "/", "~").Replace(strings.Trim(database, "/"))
	return strings.Trim(path.Join(config.Bucket.Path, config.Name, app, name), "/")
}

func backupKey(folder, id string, database protocol.Database) *string {
	return aws.String(folder + "/" + protocol.BackupFile(id, database.Kind))
}

type bucketError struct{ err error }

func (e bucketError) Error() string { return "the bucket: " + shortS3(e.err) }
func (e bucketError) Unwrap() error { return e.err }

func shortS3(err error) string {
	var said smithy.APIError
	if errors.As(err, &said) {
		return said.ErrorCode() + ": " + said.ErrorMessage()
	}
	var unreached *url.Error
	if errors.As(err, &unreached) {
		return unreached.Err.Error()
	}
	return err.Error()
}

type remember struct {
	reader io.Reader
	failed error
}

func (r *remember) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if err != nil && err != io.EOF {
		r.failed = err
	}
	return n, err
}

func (b *backups) backup(ctx context.Context, app string, database protocol.Database, id string) (string, error) {
	return b.backupTo(ctx, app, database, id, false)
}

var errNoTaker = errors.New("no bucket, and " + build.Name + " cloud takes no backups")

var errNotRestored = errors.New("the backup did not restore, so it was not uploaded")

type notChecked struct{ err error }

func (e notChecked) Error() string { return e.err.Error() }
func (e notChecked) Unwrap() error { return e.err }

func (b *backups) backupTo(ctx context.Context, app string, database protocol.Database, id string, scheduled bool) (string, error) {
	config, mistake := b.configNow()
	var cloud *Cloud
	cloudDue := scheduled && b.cloudDue(app, database)
	if cloudDue {
		cloud = takingBackups(ctx, config.Cloud)
	}
	if config.Bucket == nil && cloud == nil {
		if scheduled && config.Cloud != nil {
			return "", errNoTaker
		}
		return "", cmp.Or(mistake, noBucket(config.Name))
	}
	file, size, err := b.backupToFile(ctx, app, database)
	if err != nil {
		return "", fmt.Errorf("back up %s: %w", database.Path, err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	checked, err := b.maybeCheckBeforeUpload(ctx, app, database, id, file, size, scheduled)
	if err != nil {
		return "", err
	}
	if config.Bucket != nil {
		if err := b.upload(ctx, app, database, id, file, size); err != nil {
			return "", fmt.Errorf("back up %s: %w", database.Path, err)
		}
	}
	var cloudErr error
	if cloud != nil {
		cloudErr = b.toCloud(ctx, app, database, id, file, *cloud)
		if cloudErr != nil && config.Bucket == nil {
			return "", fmt.Errorf("back up %s: %w", database.Path, cloudErr)
		}
	}
	if cloudDue || scheduled && config.Cloud == nil {
		b.noteCloud(app, database, id, cloudErr)
	}
	if checked {
		b.noteCheck(app, database, id, false, nil)
	}
	if scheduled {
		b.recordLastBackup(app, database, id)
	}
	return id, nil
}

func (b *backups) maybeCheckBeforeUpload(ctx context.Context, app string, database protocol.Database, id string, file *os.File, size int64, scheduled bool) (bool, error) {
	if !scheduled || !b.checkDue(app, database) {
		return false, nil
	}
	_, err := file.Seek(0, io.SeekStart)
	if err == nil {
		err = b.checkBackup(ctx, app, database, file, size)
	}
	if err == nil {
		return true, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	b.noteCheck(app, database, id, false, err)
	if !errors.As(err, new(notChecked)) {
		return false, fmt.Errorf("back up %s: %w", database.Path, errNotRestored)
	}
	return false, nil
}

func (b *backups) recordLastBackup(app string, database protocol.Database, id string) {
	at, _ := protocol.BackupTime(id)
	b.mu.Lock()
	defer b.mu.Unlock()
	if s := b.state(app, database); at.After(s.LastBackup) {
		s.LastBackup = at
	}
}

func (b *backups) cloudDue(app string, database protocol.Database) bool {
	if b.config().Cloud == nil || database.Kind == protocol.DatabaseFiles {
		return false
	}
	b.mu.Lock()
	tried := b.state(app, database).CloudTried
	b.mu.Unlock()
	return !b.on() || tried.After(time.Now()) || time.Since(tried) >= max(b.every(app), cloudAgain)
}

func (b *backups) every(app string) time.Duration {
	every, _ := b.config().schedule(app)
	if b.on() {
		return every
	}
	return max(every, cloudAgain)
}

func (b *backups) noteCloud(app string, database protocol.Database, id string, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.state(app, database)
	s.CloudTried, _ = protocol.BackupTime(id)
	if err == nil || errors.Is(err, errNoTaker) {
		s.CloudError, s.CloudFailingSince = "", time.Time{}
		return
	}
	if s.CloudError == "" {
		s.CloudFailingSince = time.Now().UTC()
	}
	s.CloudError = err.Error()
}

func (b *backups) backupToFile(ctx context.Context, app string, database protocol.Database) (*os.File, int64, error) {
	engine := b.engine(app, database)
	size, err := engine.Size(ctx)
	if err != nil {
		return nil, 0, err
	}
	if err := os.MkdirAll(b.apps.tempDir(), 0o700); err != nil {
		return nil, 0, err
	}
	file, err := os.CreateTemp(b.apps.tempDir(), tempName("backup-*.age"))
	if err != nil {
		return nil, 0, err
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	reader, writer := io.Pipe()
	go func() { writer.CloseWithError(b.backupEncrypted(ctx, engine, writer)) }()
	firstLimit := stallLimit + time.Duration(size/(10<<20))*time.Second
	body, stopWatching := stopWhenStuck(reader, firstLimit, stallLimit, stop)
	defer stopWatching()
	_, err = io.Copy(file, body)
	reader.CloseWithError(errors.New("the backup ended"))
	if stuck := context.Cause(ctx); stuck != nil {
		err = stuck
	}
	if err == nil {
		err = file.Sync()
	}
	if err != nil {
		file.Close()
		os.Remove(file.Name())
		return nil, 0, err
	}
	return file, size, nil
}

func (b *backups) upload(ctx context.Context, app string, database protocol.Database, id string, file *os.File, size int64) error {
	bucket, folder, err := b.where(app, database)
	if err != nil {
		return err
	}
	return uploadToBucket(ctx, bucket, backupKey(folder, id, database), file, size)
}

func uploadToBucket(ctx context.Context, bucket *Bucket, key *string, file *os.File, size int64) error {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	body, stopWatching := stopWhenStuck(file, stallLimit, stallLimit, stop)
	defer stopWatching()
	uploader := manager.NewUploader(s3Client(bucket), func(u *manager.Uploader) { u.PartSize, u.Concurrency = 32<<20, 2 })
	_, err := uploader.Upload(ctx, &s3.PutObjectInput{
		Bucket:   aws.String(bucket.Bucket),
		Key:      key,
		Body:     body,
		Metadata: map[string]string{sizeNote: strconv.FormatInt(size, 10)},
	})
	if stuck := context.Cause(ctx); err != nil && stuck != nil {
		return stuck
	}
	if err != nil {
		return bucketError{err}
	}
	return nil
}

func (b *backups) backupEncrypted(ctx context.Context, engine engine, w io.Writer) error {
	encrypted, err := b.encrypt(w)
	if err != nil {
		return err
	}
	if err := engine.Backup(ctx, encrypted); err != nil {
		return err
	}
	return encrypted.Close()
}

type watchedReader struct {
	reader io.Reader
	timer  *time.Timer
	limit  time.Duration
}

func (w watchedReader) Read(p []byte) (int, error) {
	n, err := w.reader.Read(p)
	if n > 0 {
		w.timer.Reset(w.limit)
	}
	return n, err
}

func stopWhenStuck(reader io.Reader, first, limit time.Duration, stop context.CancelCauseFunc) (io.Reader, func()) {
	timer := time.AfterFunc(first, func() {
		stop(errors.New("no data moved for too long"))
	})
	return watchedReader{reader: reader, timer: timer, limit: limit}, func() { timer.Stop() }
}

const listWait = 15 * time.Second

func (b *backups) list(ctx context.Context, app string, database protocol.Database) ([]protocol.Backup, error) {
	bucket, folder, err := b.where(app, database)
	if err != nil {
		return nil, err
	}
	return listBucketBackups(ctx, bucket, folder, path.Base(protocol.BackupFile("", database.Kind)))
}

func listBucketBackups(ctx context.Context, bucket *Bucket, folder, suffix string) ([]protocol.Backup, error) {
	ctx, cancel := context.WithTimeout(ctx, listWait)
	defer cancel()
	list := []protocol.Backup{}
	pages := s3.NewListObjectsV2Paginator(s3Client(bucket), &s3.ListObjectsV2Input{Bucket: aws.String(bucket.Bucket), Prefix: aws.String(folder + "/backups/")})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, bucketError{err}
		}
		list = appendBucketBackups(list, page.Contents, suffix)
	}
	slices.SortFunc(list, func(x, y protocol.Backup) int { return y.At.Compare(x.At) })
	return list, nil
}

func appendBucketBackups(list []protocol.Backup, objects []types.Object, suffix string) []protocol.Backup {
	for _, object := range objects {
		id := strings.TrimSuffix(path.Base(aws.ToString(object.Key)), suffix)
		if at, ok := protocol.BackupTime(id); ok {
			list = append(list, protocol.Backup{ID: id, At: at, Size: aws.ToInt64(object.Size)})
		}
	}
	return list
}

var errNoBackup = errors.New("is not in the bucket")

func (b *backups) readBackup(ctx context.Context, app string, database protocol.Database, backup protocol.Backup) (io.ReadCloser, int64, error) {
	bucket, folder, err := b.where(app, database)
	if err != nil {
		return nil, 0, err
	}
	return readFromBucket(ctx, bucket, backupKey(folder, backup.ID, database), backup.ID, database.Path)
}

func readFromBucket(ctx context.Context, bucket *Bucket, key *string, id, what string) (io.ReadCloser, int64, error) {
	object, err := s3Client(bucket).GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket.Bucket), Key: key})
	var gone *types.NoSuchKey
	if errors.As(err, &gone) {
		return nil, 0, fmt.Errorf("the backup %s of %s %w", id, what, errNoBackup)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("the backup %s of %s: %w", id, what, bucketError{err})
	}
	size, _ := strconv.ParseInt(object.Metadata[sizeNote], 10, 64)
	return object.Body, size, nil
}

func deleteFromBucket(ctx context.Context, bucket *Bucket, key *string) error {
	_, err := s3Client(bucket).DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(bucket.Bucket), Key: key})
	return err
}

const keepNewest = 3

func (b *backups) prune(ctx context.Context, app string, database protocol.Database, list []protocol.Backup) error {
	if len(list) == 0 {
		return nil
	}
	_, keep := b.config().schedule(app)
	before := list[0].At.Add(-keep)
	b.mu.Lock()
	proven := b.state(app, database).CheckedBackup
	b.mu.Unlock()
	var err error
	for index, backup := range list {
		if index < keepNewest || backup.ID == proven || !backup.At.Before(before) {
			continue
		}
		err = errors.Join(err, b.deleteBackup(ctx, app, database, backup.ID))
	}
	return errors.Join(err, b.pruneUndos(ctx, app, database, before))
}

func (b *backups) pruneUndos(ctx context.Context, app string, database protocol.Database, before time.Time) error {
	e := b.engine(app, database)
	undos, err := e.Undos(ctx)
	for _, undo := range undos {
		if undo.At.Before(before) {
			err = errors.Join(err, e.Drop(ctx, undo.ID))
		}
	}
	return err
}

func (b *backups) deleteBackup(ctx context.Context, app string, database protocol.Database, id string) error {
	bucket, folder, err := b.where(app, database)
	if err != nil {
		return err
	}
	return deleteFromBucket(ctx, bucket, backupKey(folder, id, database))
}

func (b *backups) loop(ctx context.Context) {
	minute := time.NewTicker(time.Minute)
	defer minute.Stop()
	hourly := time.NewTimer(time.Minute)
	for {
		select {
		case <-ctx.Done():
			return
		case <-minute.C:
			go b.tick(ctx)
		case <-hourly.C:
			go b.searchDatabases(ctx)
			hourly.Reset(time.Hour)
		}
	}
}

func (b *backups) tick(ctx context.Context) {
	b.recover(ctx)
	if !b.ticking.TryLock() {
		return
	}
	defer b.ticking.Unlock()
	if !b.statesLoaded() {
		b.loadStates()
	}
	if !b.on() && b.config().Cloud == nil {
		return
	}
	for app, databases := range b.running(ctx) {
		for _, database := range databases {
			b.backupIfDue(ctx, app, database)
			b.checkIfDue(ctx, app, database)
			b.saveStates()
		}
	}
	b.backupStateIfDue(ctx)
}

func (b *backups) backupIfDue(ctx context.Context, app string, database protocol.Database) {
	unlock, ok := tryLock(b.restoreLock(app), syscall.LOCK_SH)
	if !ok {
		return
	}
	defer unlock()
	if b.restoring(app) {
		return
	}
	if b.paused(app, database) {
		b.notePaused(app, database)
		return
	}
	due := b.every(app)
	if !b.isBackupDue(app, database, due) {
		return
	}
	err := b.backupDue(ctx, app, database, due)
	b.recordBackupOutcome(app, database, err)
}

func (b *backups) databaseStopped(app string, database protocol.Database) bool {
	return database.Service != "" && b.apps.stoppedOnPurpose(app)
}

func (b *backups) paused(app string, database protocol.Database) bool {
	return b.config().backupsOff(app) || b.databaseStopped(app, database)
}

func (b *backups) notePaused(app string, database protocol.Database) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.state(app, database)
	s.pausedAt = time.Now()
	s.BackupError, s.BucketDown, s.FailingSince = "", false, time.Time{}
	s.CheckedAt = time.Time{}
}

func (b *backups) isBackupDue(app string, database protocol.Database, due time.Duration) bool {
	b.mu.Lock()
	s := *b.state(app, database)
	b.mu.Unlock()
	now := time.Now()
	if time.Since(s.LastBackup) < due && !s.LastBackup.After(now) {
		return false
	}
	if !b.on() && time.Since(s.CloudTried) < cloudAgain && !s.CloudTried.After(now) {
		return false
	}
	if s.CheckError != "" && time.Since(s.CheckedAt) < checkAgain && !s.CheckedAt.After(now) {
		return false
	}
	return true
}

func (b *backups) recordBackupOutcome(app string, database protocol.Database, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.state(app, database)
	if !b.on() && err != nil {
		s.CloudTried = time.Now().UTC()
	}
	if errors.Is(err, errNotRestored) {
		slog.Error("backup: the backup did not restore and was not uploaded", "app", app, "database", database.Path)
		return
	}
	if err == nil || errors.Is(err, errNoTaker) {
		s.BackupError, s.BucketDown, s.FailingSince = "", false, time.Time{}
		return
	}
	slog.Error("backup: the backup failed", "app", app, "database", database.Path, "error", err)
	if s.BackupError == "" {
		s.FailingSince = time.Now().UTC()
	}
	var down bucketError
	s.BackupError, s.BucketDown = err.Error(), errors.As(err, &down)
}

const cloudAgain = time.Hour

const checkAgain = time.Hour

func (b *backups) checkDue(app string, database protocol.Database) bool {
	b.mu.Lock()
	s := *b.state(app, database)
	b.mu.Unlock()
	today := time.Now().UTC().Truncate(day)
	return s.CheckError != "" || !s.CheckedAt.UTC().Truncate(day).Equal(today)
}

func (b *backups) checkIfDue(ctx context.Context, app string, database protocol.Database) {
	if !b.on() || b.paused(app, database) {
		return
	}
	b.mu.Lock()
	s := *b.state(app, database)
	b.mu.Unlock()
	since := time.Since(s.CheckedAt)
	if since >= day+checkAgain || s.CheckError != "" && since >= checkAgain {
		b.check(ctx, app, database)
	}
}

func (b *backups) searchDatabases(ctx context.Context) {
	for _, app := range b.apps.names() {
		b.apps.findNewDatabases(ctx, app)
	}
}

func (b *backups) backupDue(ctx context.Context, app string, database protocol.Database, due time.Duration) error {
	var list []protocol.Backup
	if b.on() {
		stored, err := b.list(ctx, app, database)
		if err != nil {
			return fmt.Errorf("back up %s: %w", database.Path, err)
		}
		list = stored
	}
	for len(list) > 0 && list[0].At.After(time.Now()) {
		list = list[1:]
	}
	if len(list) > 0 && time.Since(list[0].At) < due && !b.cloudDue(app, database) {
		b.mu.Lock()
		b.state(app, database).LastBackup = list[0].At
		b.mu.Unlock()
	} else {
		at := time.Now().UTC().Truncate(time.Second)
		id, err := b.backupTo(ctx, app, database, protocol.NewBackupID(at), true)
		if err != nil {
			return err
		}
		list = append([]protocol.Backup{{ID: id, At: at}}, list...)
	}
	if err := b.prune(ctx, app, database, list); err != nil {
		slog.Warn("backup: prune old backups failed", "app", app, "database", database.Path, "error", err)
	}
	return nil
}

func (b *backups) cannotBackUp(app string) []protocol.DatabaseBackup {
	statuses := []protocol.DatabaseBackup{}
	reason := noBackupText
	if b.config().backupsOff(app) {
		reason = ""
	}
	for _, database := range b.apps.live(app).NoBackup {
		statuses = append(statuses, protocol.DatabaseBackup{Database: database.Path, Kind: database.Kind, Error: reason})
	}
	return statuses
}

const shownChecks = 10

func readChecks(dir, database string) ([]protocol.Check, error) {
	db, err := openState(dir)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT at, backup, error FROM checks WHERE database = ? ORDER BY at DESC LIMIT ?`, database, shownChecks)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var checks []protocol.Check
	for rows.Next() {
		var c protocol.Check
		if err := rows.Scan(&c.At, &c.Backup, &c.Error); err != nil {
			return nil, err
		}
		checks = append(checks, c)
	}
	return checks, rows.Err()
}

const failGrace = 10 * time.Minute

func (b *backups) status(ctx context.Context, app string, database protocol.Database, full bool) protocol.DatabaseBackup {
	status := protocol.DatabaseBackup{Database: database.Path, Kind: database.Kind}
	b.mu.Lock()
	s := *b.state(app, database)
	b.mu.Unlock()
	if !s.LastBackup.IsZero() {
		status.BackedUpAt = &s.LastBackup
	}
	if !s.CheckedAt.IsZero() {
		status.CheckedAt, status.CheckError, status.CheckedBackup = &s.CheckedAt, s.CheckError, s.CheckedBackup
	}
	if checks, err := readChecks(b.stateDir(), stateKey(app, database)); err != nil {
		slog.Error("backup: read the checks", "error", err)
	} else {
		status.Checks = checks
	}
	if b.on() && s.CloudError != "" {
		status.CloudError, status.CloudFailingSince = s.CloudError, &s.CloudFailingSince
	}
	switch {
	case b.paused(app, database) || time.Since(s.pausedAt) < failGrace:
		status.CheckedAt, status.CheckError = nil, ""
		status.CloudError, status.CloudFailingSince = "", nil
	case b.cloudRefuses(s):
		status.Error = refusedByCloud(b.config().Name)
	case !b.on() && s.LastBackup.IsZero() && s.BackupError == "" && (b.config().Cloud == nil || !s.CloudTried.IsZero()):
		status.Error = noBucket(b.config().Name).Error()
	case s.BackupError != "" && time.Since(s.FailingSince) > failGrace:
		status.Error, status.BucketDown = s.BackupError, s.BucketDown
	case b.late(app, s.LastBackup):
		status.Error = "the backups are late: the newest is from " + human.Date(s.LastBackup)
	}
	if full && b.on() {
		list, err := b.list(ctx, app, database)
		if err != nil {
			status.Error = err.Error()
		}
		if status.Backups = list; len(list) > 0 {
			status.BackedUpAt = &list[0].At
		}
	}
	if full {
		undos, undosErr := b.engine(app, database).Undos(ctx)
		if undosErr != nil {
			slog.Warn("backup: list undos", "app", app, "database", database.Path, "error", undosErr)
		}
		status.Undos = undos
	}
	return status
}

func (b *backups) cloudRefuses(s state) bool {
	return !b.on() && b.config().Cloud != nil && s.BackupError == "" && s.CloudTried.After(s.LastBackup)
}

func refusedByCloud(server string) string {
	return fmt.Sprintf("%s cloud takes no backups from this server. See your plan with `%s cloud`, or set your own bucket with `%s`",
		build.Name, build.Name, serverCommand(server, "backup", "set", "--bucket", "<name>"))
}

func (b *backups) late(app string, backedUp time.Time) bool {
	if backedUp.IsZero() {
		return false
	}
	every := b.every(app)
	return time.Since(backedUp) > max(2*every, every+time.Hour)
}

func (b *backups) statuses(ctx context.Context) map[string][]protocol.DatabaseBackup {
	all := map[string][]protocol.DatabaseBackup{}
	for app, databases := range b.running(ctx) {
		for _, database := range databases {
			all[app] = append(all[app], b.status(ctx, app, database, false))
		}
		all[app] = append(all[app], b.cannotBackUp(app)...)
	}
	return all
}

func (b *backups) check(ctx context.Context, app string, database protocol.Database) {
	list, err := b.list(ctx, app, database)
	if err != nil {
		slog.Warn("backup: list backups for check", "app", app, "database", database.Path, "error", err)
		return
	}
	if len(list) == 0 {
		return
	}
	newest := list[0]
	cut, err := b.checkOnce(ctx, app, database, newest)
	if cut {
		slog.Warn("backup: reading the backup for the check broke, once more", "app", app, "database", database.Path, "backup", newest.ID, "error", err)
		cut, err = b.checkOnce(ctx, app, database, newest)
	}
	if errors.Is(err, errNoBackup) || ctx.Err() != nil {
		return
	}
	b.noteCheck(app, database, newest.ID, cut, err)
}

func (b *backups) noteCheck(app string, database protocol.Database, id string, cut bool, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.state(app, database)
	s.CheckedAt, s.CheckError = time.Now().UTC(), ""
	reason := ""
	switch {
	case err == nil:
		s.CheckedBackup = id
		slog.Info("backup: the check restored the backup", "app", app, "database", database.Path, "backup", id)
	case cut:
		reason = "could not read it: " + shortS3(err)
		s.CheckError = "could not read the backup " + id + ": " + shortS3(err)
	case errors.As(err, new(notChecked)):
		reason = "could not check it: " + err.Error()
		s.CheckError = "could not check the backup " + id + ": " + err.Error()
	default:
		reason = "did not restore: " + err.Error()
		s.CheckError = "the backup " + id + " did not restore: " + err.Error()
	}
	if err != nil {
		slog.Error("backup: the check failed", "app", app, "database", database.Path, "backup", id, "error", err)
	}
	if err := changeState(b.stateDir(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO checks (database, at, backup, error) VALUES (?, ?, ?, ?)`,
			stateKey(app, database), s.CheckedAt, id, reason)
		return err
	}); err != nil {
		slog.Error("backup: write down the check", "error", err)
	}
}

func (b *backups) checkBackup(ctx context.Context, app string, database protocol.Database, body io.Reader, size int64) error {
	plain, err := b.decrypt(body)
	if err != nil {
		return err
	}
	return b.engine(app, database).Check(ctx, source{backup: plain, size: size})
}

func (b *backups) checkOnce(ctx context.Context, app string, database protocol.Database, backup protocol.Backup) (cut bool, err error) {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	body, size, err := b.readBackup(ctx, app, database, backup)
	if err != nil {
		return !errors.Is(err, errNoBackup), err
	}
	defer body.Close()
	fromBucket := &remember{reader: body}
	watched, stopWatching := stopWhenStuck(fromBucket, stallLimit, stallLimit, stop)
	defer stopWatching()
	err = b.checkBackup(ctx, app, database, &untilEnd{reader: watched, done: stopWatching}, size)
	if stuck := context.Cause(ctx); stuck != nil {
		return true, stuck
	}
	if fromBucket.failed != nil {
		return true, fromBucket.failed
	}
	return false, err
}

type untilEnd struct {
	reader io.Reader
	done   func()
}

func (u *untilEnd) Read(p []byte) (int, error) {
	n, err := u.reader.Read(p)
	if err != nil {
		u.done()
	}
	return n, err
}

func (b *backups) backupBefore(ctx context.Context, app string, logf func(string, ...any)) ([]string, error) {
	if b == nil || !b.on() {
		return nil, nil
	}
	var ids []string
	for _, database := range b.databases(ctx, app) {
		if b.databaseStopped(app, database) {
			logf("no backup of %s before this deploy: %s is stopped", database.Path, app)
			continue
		}
		id, err := b.backup(ctx, app, database, protocol.NewBackupID(time.Now()))
		if err != nil {
			return ids, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

const runningFresh = 50 * time.Second

func (b *backups) running(ctx context.Context) map[string][]protocol.Database {
	b.looking.Lock()
	defer b.looking.Unlock()
	if b.found != nil && time.Since(b.foundAt) < runningFresh {
		return b.found
	}
	found := map[string][]protocol.Database{}
	for _, app := range b.apps.names() {
		databases := b.databases(ctx, app)
		if len(databases) > 0 || len(b.cannotBackUp(app)) > 0 {
			found[app] = databases
		}
	}
	if ctx.Err() == nil {
		b.found, b.foundAt = found, time.Now()
	}
	return found
}

func (b *backups) liveDatabases(app string, includeFiles bool) ([]protocol.Database, error) {
	current, err := b.apps.currentDeploy(app)
	if err != nil {
		return nil, err
	}
	if current == 0 {
		return nil, nil
	}
	saved, err := readDeploy(b.apps.deployDir(app, current))
	if err != nil {
		return nil, fmt.Errorf("read %s deploy state: %w", app, err)
	}
	all := slices.Clone(saved.Detected.Databases)
	if includeFiles {
		all = append(all, filesDatabase())
	}
	return all, nil
}

func findDatabase(all []protocol.Database, app, name string) (protocol.Database, error) {
	for _, database := range all {
		if database.Path == name {
			return database, nil
		}
		if other, ok := strings.CutPrefix(name, database.Path+"/"); ok && database.Postgres() && other != "" {
			database.Path, database.Name = name, other
			return database, nil
		}
	}
	return protocol.Database{}, fmt.Errorf("no database %s in %s", name, app)
}

func (b *backups) one(app, name string) (protocol.Database, error) {
	all, err := b.liveDatabases(app, b.config().Backups.Apps[app].Files)
	if err != nil {
		return protocol.Database{}, err
	}
	if name == "" {
		if len(all) == 1 {
			return all[0], nil
		}
		if len(all) > 1 {
			return protocol.Database{}, errors.New("the app has several databases: name the one")
		}
		return protocol.Database{}, fmt.Errorf("no database %s in %s", name, app)
	}
	return findDatabase(all, app, name)
}

type restoreMark struct {
	ID         string     `json:"id"`
	App        string     `json:"app"`
	Database   string     `json:"database"`
	Undo       string     `json:"undo"`
	From       string     `json:"from,omitempty"`
	State      string     `json:"state"`
	Error      string     `json:"error,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

var restoreID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

func (b *backups) restoreLock(app string) string {
	return filepath.Join(filepath.Dir(b.apps.dir), "locks", app+".restore")
}

func (b *backups) restore(ctx context.Context, request protocol.BackupRestore, out io.Writer) (undo string, err error) {
	if !restoreID.MatchString(request.ID) {
		return "", errors.New("a restore needs an ID")
	}
	database, err := b.one(request.App, request.Database)
	if err != nil {
		return "", err
	}
	unlockRestore, err := b.lockRestore(ctx, request.App, out)
	if err != nil {
		return "", err
	}
	defer unlockRestore()
	backup, err := b.restoreFrom(ctx, request, database)
	if err != nil {
		return "", err
	}
	mark := restoreMark{ID: request.ID, App: request.App, Database: database.Path, Undo: protocol.NewBackupID(time.Now()), From: request.Undo, State: protocol.RestoreRunning}
	if err := b.writeRestore(mark); err != nil {
		return "", fmt.Errorf("write the restore down: %w", err)
	}
	unlock, err := b.apps.lockApp(request.App)
	if err != nil {
		b.finish(mark, err)
		return "", err
	}
	from := source{undo: request.Undo}
	if request.Undo == "" {
		var body io.ReadCloser
		if body, from.size, err = b.readBackup(ctx, request.App, database, backup); err == nil {
			defer body.Close()
			from.backup, err = b.decrypt(body)
		}
	}
	if err == nil {
		err = b.engine(request.App, database).Restore(ctx, from, mark.Undo)
	}
	finishErr := b.finish(mark, err)
	unlock()
	if err == nil && finishErr != nil {
		return mark.Undo, fmt.Errorf("the restored data is in place, but could not save how the restore ended: %w", finishErr)
	}
	return mark.Undo, err
}

func (b *backups) lockRestore(ctx context.Context, app string, out io.Writer) (unlock func(), err error) {
	path := b.restoreLock(app)
	if unlock, ok := tryFileLock(path); ok {
		return unlock, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fmt.Fprintf(out, "waiting for a backup or another restore of %s to end\n", app)
	type locked struct {
		unlock func()
		err    error
	}
	got := make(chan locked)
	go func() {
		u, err := fileLock(path)
		select {
		case got <- locked{unlock: u, err: err}:
		case <-ctx.Done():
			if u != nil {
				u()
			}
		}
	}()
	select {
	case res := <-got:
		return res.unlock, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (b *backups) restoreFrom(ctx context.Context, request protocol.BackupRestore, database protocol.Database) (protocol.Backup, error) {
	hint := fmt.Sprintf("See them with `%s`", appCommand(request.App, "backup"))
	if protocol.ValidBackupID(request.Backup) {
		return b.findBackupByID(ctx, request.App, database, request.Backup, hint)
	}
	if protocol.ValidBackupID(request.Undo) {
		return protocol.Backup{}, b.findUndoByID(ctx, request.App, database, request.Undo, hint)
	}
	return protocol.Backup{}, errors.New("pick a backup or an undo to go back to. " + hint)
}

func (b *backups) findBackupByID(ctx context.Context, app string, database protocol.Database, id, hint string) (protocol.Backup, error) {
	list, err := b.list(ctx, app, database)
	if err != nil {
		return protocol.Backup{}, err
	}
	for _, backup := range list {
		if backup.ID == id {
			return backup, nil
		}
	}
	return protocol.Backup{}, fmt.Errorf("%s has no backup %s. %s", database.Path, id, hint)
}

func (b *backups) findUndoByID(ctx context.Context, app string, database protocol.Database, id, hint string) error {
	undos, err := b.engine(app, database).Undos(ctx)
	if err != nil {
		return err
	}
	for _, undo := range undos {
		if undo.ID == id {
			return nil
		}
	}
	return fmt.Errorf("%s has no undo %s%s. %s", database.Path, undoPrefix, id, hint)
}

func (b *backups) finish(mark restoreMark, err error) error {
	b.clearRecoverFail(mark.ID)
	now := time.Now().UTC()
	mark.State, mark.FinishedAt = protocol.RestoreDone, &now
	if err != nil {
		mark.State, mark.Error = protocol.RestoreFailed, err.Error()
	}
	writeErr := b.writeRestore(mark)
	if writeErr != nil {
		slog.Error("backup: write down how a restore ended", "id", mark.ID, "error", writeErr)
	}
	slog.Info("backup: restore", "app", mark.App, "database", mark.Database, "state", mark.State, "error", mark.Error)
	return writeErr
}

const (
	restoreSwitched = "switched"
	maxRecoverTries = 3
)

func isRestoreInProgress(state string) bool {
	return state == protocol.RestoreRunning || state == restoreSwitched
}

func (b *backups) recordRecoverFail(id string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.recoverFails == nil {
		b.recoverFails = map[string]int{}
	}
	b.recoverFails[id]++
	return b.recoverFails[id]
}

func (b *backups) clearRecoverFail(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.recoverFails, id)
}

func (a *apps) finishRestores(app, reason string) error {
	now := time.Now().UTC()
	return changeState(filepath.Dir(a.dir), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE restores SET state = ?, error = ?, finished_at = ? WHERE app = ? AND state IN (?, ?)`,
			protocol.RestoreFailed, reason, now, app, protocol.RestoreRunning, restoreSwitched)
		return err
	})
}

func (b *backups) markRestoreSwitched(app, database, undo string) error {
	return changeState(b.stateDir(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE restores SET state = ? WHERE app = ? AND database = ? AND undo = ? AND state = ?`,
			restoreSwitched, app, database, undo, protocol.RestoreRunning)
		return err
	})
}

func (b *backups) readRestore(id string) (restoreMark, bool, error) {
	db, err := openState(b.stateDir())
	if err != nil {
		return restoreMark{}, false, err
	}
	defer db.Close()
	var mark restoreMark
	err = db.QueryRow(`SELECT id, app, database, undo, from_undo, state, error, finished_at FROM restores WHERE id = ?`, id).
		Scan(&mark.ID, &mark.App, &mark.Database, &mark.Undo, &mark.From, &mark.State, &mark.Error, &mark.FinishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return restoreMark{}, false, nil
	}
	if err != nil {
		return restoreMark{}, false, err
	}
	return mark, true, nil
}

func (b *backups) writeRestore(mark restoreMark) error {
	return changeState(b.stateDir(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM restores WHERE id = ?`, mark.ID); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO restores (id, app, database, undo, from_undo, state, error, finished_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			mark.ID, mark.App, mark.Database, mark.Undo, mark.From, mark.State, mark.Error, mark.FinishedAt)
		return err
	})
}

func (b *backups) marks() []restoreMark {
	marks := []restoreMark{}
	db, err := openState(b.stateDir())
	if err != nil {
		slog.Error("backup: read the restores", "error", err)
		return marks
	}
	defer db.Close()
	rows, err := db.Query(`SELECT id, app, database, undo, from_undo, state, error, finished_at FROM restores`)
	if err != nil {
		slog.Error("backup: read the restores", "error", err)
		return marks
	}
	defer rows.Close()
	old := []string{}
	for rows.Next() {
		var mark restoreMark
		if err := rows.Scan(&mark.ID, &mark.App, &mark.Database, &mark.Undo, &mark.From, &mark.State, &mark.Error, &mark.FinishedAt); err != nil {
			slog.Error("backup: read a restore", "error", err)
			continue
		}
		if mark.FinishedAt != nil && time.Since(*mark.FinishedAt) > 7*day {
			old = append(old, mark.ID)
			continue
		}
		marks = append(marks, mark)
	}
	if err := rows.Err(); err != nil {
		slog.Error("backup: read the restores", "error", err)
	}
	rows.Close()
	for _, id := range old {
		if _, err := db.Exec(`DELETE FROM restores WHERE id = ?`, id); err != nil {
			slog.Error("backup: forget an old restore", "id", id, "error", err)
		}
	}
	return marks
}

func (b *backups) restoring(app string) bool {
	return slices.ContainsFunc(b.marks(), func(mark restoreMark) bool {
		return mark.App == app && isRestoreInProgress(mark.State)
	})
}

func (b *backups) recover(ctx context.Context) {
	for _, mark := range b.marks() {
		if !isRestoreInProgress(mark.State) {
			continue
		}
		if unlock, ok := tryLock(b.restoreLock(mark.App), syscall.LOCK_EX); ok {
			b.recoverMark(ctx, mark.ID)
			unlock()
		}
	}
}

func (b *backups) recoverMark(ctx context.Context, id string) {
	mark, ok, err := b.readRestore(id)
	if err != nil {
		slog.Error("backup: read a restore before recovery", "id", id, "error", err)
		return
	}
	if !ok || !isRestoreInProgress(mark.State) {
		return
	}
	b.recoverRestore(ctx, mark)
}

func (b *backups) startIfRunning(ctx context.Context, app string) error {
	state, err := b.apps.load(app)
	if err != nil {
		return fmt.Errorf("read %s app state: %w", app, err)
	}
	if state.Current == 0 || state.Stopped {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	defer cancel()
	composeJSON := filepath.Join(b.apps.deployDir(app, state.Current), "compose.json")
	if err := b.apps.compose(ctx, app, composeJSON, func(string, ...any) {}, "start"); err != nil {
		return err
	}
	ids, err := b.apps.expectedContainerIDs(ctx, app, composeJSON)
	if err != nil {
		return err
	}
	return b.apps.ensureContainersRunning(ctx, app, ids)
}

func (b *backups) failRecover(ctx context.Context, mark restoreMark, err error) {
	if ctx.Err() == nil && b.recordRecoverFail(mark.ID) >= maxRecoverTries {
		_ = b.startIfRunning(ctx, mark.App)
		b.finish(mark, fmt.Errorf("could not recover the cut-off restore (%w): check the app's data", err))
		return
	}
	slog.Error("backup: how a restore that was cut off ended is not known yet", "app", mark.App, "database", mark.Database, "error", err)
}

func (b *backups) recoverRestore(ctx context.Context, mark restoreMark) {
	unlock, err := b.apps.lockApp(mark.App)
	if err != nil {
		slog.Error("backup: lock the app to finish a restore that was cut off", "app", mark.App, "database", mark.Database, "error", err)
		return
	}
	defer unlock()
	current, ok, readErr := b.readRestore(mark.ID)
	if readErr == nil && (!ok || !isRestoreInProgress(current.State)) {
		b.clearRecoverFail(mark.ID)
		return
	}
	if readErr == nil {
		mark = current
	}
	all, stateErr := b.liveDatabases(mark.App, true)
	if stateErr != nil {
		b.failRecover(ctx, mark, stateErr)
		return
	}
	database, err := findDatabase(all, mark.App, mark.Database)
	if err != nil {
		_ = b.startIfRunning(ctx, mark.App)
		b.finish(mark, err)
		return
	}
	switched, err := b.engine(mark.App, database).Recover(ctx, mark)
	if err != nil {
		b.failRecover(ctx, mark, err)
		return
	}
	startErr := b.startIfRunning(ctx, mark.App)
	switch {
	case !switched:
		err = errors.New("the restore was cut off before the switch; the data is as it was before")
	case startErr != nil:
		err = fmt.Errorf("the restored data is in place, but start the app: %w", startErr)
	}
	b.finish(mark, err)
}

func (a *apps) removeOldTemp() {
	entries, _ := os.ReadDir(a.tempDir())
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > day {
			_ = os.RemoveAll(filepath.Join(a.tempDir(), entry.Name()))
		}
	}
	clones, _ := filepath.Glob(filepath.Join(a.tempDir(), tempName("clone-*")))
	for _, clone := range clones {
		_ = os.RemoveAll(clone)
	}
}

func fileLock(name string) (unlock func(), err error) {
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	return func() { file.Close() }, nil
}

func tryFileLock(name string) (unlock func(), ok bool) {
	return tryLock(name, syscall.LOCK_EX)
}

func tryLock(name string, how int) (unlock func(), ok bool) {
	if os.MkdirAll(filepath.Dir(name), 0o700) != nil {
		return nil, false
	}
	file, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false
	}
	if syscall.Flock(int(file.Fd()), how|syscall.LOCK_NB) != nil {
		file.Close()
		return nil, false
	}
	return func() { file.Close() }, true
}

func writeState(name string, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return writeWhole(name, body)
}

func writeWhole(name string, body []byte) error {
	return writeWholeFrom(filepath.Dir(name), name, body)
}

func writeWholeFrom(tempDir, name string, body []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(tempDir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(tempDir, filepath.Base(name)+".new-*")
	if err != nil {
		return err
	}
	temp := file.Name()
	defer os.Remove(temp)
	_, err = file.Write(body)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temp, name)
	}
	if err == nil {
		err = syncFile(filepath.Dir(name))
	}
	return err
}

func syncFile(name string) error {
	file, err := os.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}

func exists(name string) bool {
	_, err := os.Stat(name)
	return err == nil
}

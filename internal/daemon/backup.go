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
	"github.com/axadrn/moin/protocol"
)

type engine interface {
	Copy(ctx context.Context, w io.Writer) error
	Restore(ctx context.Context, from source, id string) error
	Recover(ctx context.Context, mark restoreMark) (switched bool, err error)
	Check(ctx context.Context, from source) error
	Size(ctx context.Context) (int64, error)
	Undos(ctx context.Context) ([]protocol.Copy, error)
	Drop(ctx context.Context, id string) error
}

type source struct {
	copy io.Reader
	undo string
	size int64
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

	mu      sync.Mutex
	states  map[string]*state
	ticking sync.Mutex
	looking sync.Mutex
	found   map[string][]protocol.Database
	foundAt time.Time
	other   string
	key     age.Identity
}

type state struct {
	LastCopy          time.Time `json:"last_copy,omitzero"`
	CopyError         string    `json:"copy_error,omitempty"`
	BucketDown        bool      `json:"bucket_down,omitempty"`
	FailingSince      time.Time `json:"failing_since,omitzero"`
	CheckedAt         time.Time `json:"checked_at,omitzero"`
	CheckError        string    `json:"check_error,omitempty"`
	CheckedCopy       string    `json:"checked_copy,omitempty"`
	CloudTried        time.Time `json:"cloud_tried,omitzero"`
	CloudError        string    `json:"cloud_error,omitempty"`
	CloudFailingSince time.Time `json:"cloud_failing_since,omitzero"`
}

func newBackups(a *apps) *backups {
	b := &backups{apps: a, states: map[string]*state{}, load: LoadConfig}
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
}

func (b *backups) saveStates() {
	b.mu.Lock()
	defer b.mu.Unlock()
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
	rows, err := db.Query(`SELECT database, last_copy, copy_error, bucket_down, failing_since, checked_at, check_error, checked_copy, cloud_tried, cloud_error, cloud_failing_since FROM backups`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := map[string]*state{}
	for rows.Next() {
		var database string
		s := &state{}
		err := rows.Scan(&database, &s.LastCopy, &s.CopyError, &s.BucketDown, &s.FailingSince, &s.CheckedAt, &s.CheckError, &s.CheckedCopy, &s.CloudTried, &s.CloudError, &s.CloudFailingSince)
		if err != nil {
			return nil, err
		}
		states[database] = s
	}
	return states, rows.Err()
}

func writeStates(dir string, states map[string]*state) error {
	return changeState(dir, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM backups`); err != nil {
			return err
		}
		for database, s := range states {
			if err := insertState(tx, database, s); err != nil {
				return err
			}
		}
		return nil
	})
}

func insertState(tx *sql.Tx, database string, s *state) error {
	_, err := tx.Exec(`INSERT OR IGNORE INTO backups (database, last_copy, copy_error, bucket_down, failing_since, checked_at, check_error, checked_copy, cloud_tried, cloud_error, cloud_failing_since)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		database, s.LastCopy, s.CopyError, s.BucketDown, s.FailingSince, s.CheckedAt, s.CheckError, s.CheckedCopy, s.CloudTried, s.CloudError, s.CloudFailingSince)
	return err
}

func (b *backups) engine(app string, database protocol.Database) engine {
	switch database.Kind {
	case protocol.DatabasePostgres:
		return &postgresEngine{b: b, app: app, database: database}
	case protocol.DatabaseMySQL:
		return &mysqlEngine{b: b, app: app, database: database}
	case protocol.DatabaseMongo:
		return newMongoEngine(b, app, database)
	case protocol.DatabaseClickHouse:
		return newClickhouseEngine(b, app, database)
	case protocol.DatabaseRedis:
		return newRedisEngine(b, app, database)
	}
	return &sqliteEngine{b: b, app: app, database: database}
}

func (b *backups) otherServices(app, service string) []string {
	var config struct {
		Services map[string]json.RawMessage `json:"services"`
	}
	body, _ := os.ReadFile(b.apps.composeJSON(app))
	_ = json.Unmarshal(body, &config)
	others := []string{}
	for name := range config.Services {
		if name != service {
			others = append(others, name)
		}
	}
	return others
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
	return fmt.Errorf("%w: set one with `%s`", errNoBucket, serverCommand(server, "backups", "set", "--bucket", "<name>"))
}

func (b *backups) folders() []string {
	if b.other != "" {
		return []string{""}
	}
	return append([]string{""}, b.config().FormerNames...)
}

func (b *backups) where(app string, database protocol.Database, former string) (*Bucket, string, error) {
	config, err := b.configNow()
	if config.Bucket == nil {
		return nil, "", cmp.Or(err, noBucket(config.Name))
	}
	config.Name = cmp.Or(former, b.other, config.Name)
	return config.Bucket, databaseKey(config, app, database.Path), nil
}

func databaseKey(config Config, app, database string) string {
	name := strings.NewReplacer("%", "%25", "~", "%7E", "/", "~").Replace(strings.Trim(database, "/"))
	return strings.Trim(path.Join(config.Bucket.Path, config.Name, app, name), "/")
}

func copyKey(folder string, copy protocol.Copy, database protocol.Database) *string {
	return aws.String(folder + "/" + protocol.CopyFile(copy.ID, database.Kind, copy.Plain))
}

func copyOf(key string, database protocol.Database) protocol.Copy {
	name := path.Base(key)
	plain := path.Base(protocol.CopyFile("", database.Kind, true))
	if id, ok := strings.CutSuffix(name, plain+protocol.Encrypted); ok {
		return protocol.Copy{ID: id}
	}
	return protocol.Copy{ID: strings.TrimSuffix(name, plain), Plain: true}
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

func (b *backups) copy(ctx context.Context, app string, database protocol.Database, id string) (string, error) {
	return b.copyTo(ctx, app, database, id, false)
}

var errNoTaker = errors.New("no bucket, and " + build.Name + " cloud takes no copies")

var errNotRestored = errors.New("the copy did not restore, so it was not uploaded")

type notChecked struct{ err error }

func (e notChecked) Error() string { return e.err.Error() }
func (e notChecked) Unwrap() error { return e.err }

func (b *backups) copyTo(ctx context.Context, app string, database protocol.Database, id string, scheduled bool) (string, error) {
	config, mistake := b.configNow()
	var cloud *Watcher
	if scheduled {
		cloud = takingCopies(ctx, config.cloud())
	}
	if config.Bucket == nil && cloud == nil {
		if scheduled && config.cloud() != nil {
			return "", errNoTaker
		}
		return "", cmp.Or(mistake, noBucket(config.Name))
	}
	file, size, err := b.copyToFile(ctx, app, database)
	if err != nil {
		return "", fmt.Errorf("copy %s: %w", database.Path, err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	check := scheduled && b.checkDue(app, database)
	if check {
		if err := b.checkFile(ctx, app, database, id, file, size); err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			b.noteCheck(app, database, id, false, err)
			if !errors.As(err, new(notChecked)) {
				return "", fmt.Errorf("copy %s: %w", database.Path, errNotRestored)
			}
			check = false
		}
	}
	if config.Bucket != nil {
		if err := b.upload(ctx, app, database, id, file, size); err != nil {
			return "", fmt.Errorf("copy %s: %w", database.Path, err)
		}
	}
	var cloudErr error
	if cloud != nil {
		cloudErr = b.toCloud(ctx, app, database, id, file, *cloud)
		if cloudErr != nil && config.Bucket == nil {
			return "", fmt.Errorf("copy %s: %w", database.Path, cloudErr)
		}
	}
	if scheduled {
		b.noteCloud(app, database, cloudErr)
	}
	if check {
		b.noteCheck(app, database, id, false, nil)
	}
	at, _ := protocol.CopyTime(id)
	b.mu.Lock()
	if s := b.state(app, database); at.After(s.LastCopy) {
		s.LastCopy = at
	}
	b.mu.Unlock()
	return id, nil
}

func (b *backups) noteCloud(app string, database protocol.Database, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.state(app, database)
	if err == nil || errors.Is(err, errNoTaker) {
		s.CloudError, s.CloudFailingSince = "", time.Time{}
		return
	}
	if s.CloudError == "" {
		s.CloudFailingSince = time.Now().UTC()
	}
	s.CloudError = err.Error()
}

func (b *backups) copyToFile(ctx context.Context, app string, database protocol.Database) (*os.File, int64, error) {
	engine := b.engine(app, database)
	size, err := engine.Size(ctx)
	if err != nil {
		return nil, 0, err
	}
	if err := os.MkdirAll(b.apps.tempDir(), 0o700); err != nil {
		return nil, 0, err
	}
	file, err := os.CreateTemp(b.apps.tempDir(), tempName("copy-*.age"))
	if err != nil {
		return nil, 0, err
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	reader, writer := io.Pipe()
	go func() { writer.CloseWithError(b.copyEncrypted(ctx, engine, writer)) }()
	body, stopWatching := stopWhenStuck(reader, firstDataLimit(size), stallLimit, stop)
	defer stopWatching()
	_, err = io.Copy(file, body)
	reader.CloseWithError(errors.New("the copy ended"))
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
	bucket, folder, err := b.where(app, database, "")
	if err != nil {
		return err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	body, stopWatching := stopWhenStuck(file, stallLimit, stallLimit, stop)
	defer stopWatching()
	uploader := manager.NewUploader(s3Client(bucket), func(u *manager.Uploader) { u.PartSize, u.Concurrency = 32<<20, 2 })
	_, err = uploader.Upload(ctx, &s3.PutObjectInput{
		Bucket:   aws.String(bucket.Bucket),
		Key:      copyKey(folder, protocol.Copy{ID: id}, database),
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

func (b *backups) copyEncrypted(ctx context.Context, engine engine, w io.Writer) error {
	encrypted, err := b.encrypt(w)
	if err != nil {
		return err
	}
	if err := engine.Copy(ctx, encrypted); err != nil {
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

func firstDataLimit(size int64) time.Duration {
	return stallLimit + time.Duration(size/(10<<20))*time.Second
}

func stopWhenStuck(reader io.Reader, first, limit time.Duration, stop context.CancelCauseFunc) (io.Reader, func()) {
	timer := time.AfterFunc(first, func() {
		stop(errors.New("no data moved for too long"))
	})
	return watchedReader{reader: reader, timer: timer, limit: limit}, func() { timer.Stop() }
}

const listWait = 15 * time.Second

func (b *backups) copies(ctx context.Context, app string, database protocol.Database) ([]protocol.Copy, error) {
	ctx, cancel := context.WithTimeout(ctx, listWait)
	defer cancel()
	copies := []protocol.Copy{}
	for _, former := range b.folders() {
		bucket, folder, err := b.where(app, database, former)
		if err != nil {
			return nil, err
		}
		pages := s3.NewListObjectsV2Paginator(s3Client(bucket), &s3.ListObjectsV2Input{Bucket: aws.String(bucket.Bucket), Prefix: aws.String(folder + "/copies/")})
		for pages.HasMorePages() {
			page, err := pages.NextPage(ctx)
			if err != nil {
				return nil, bucketError{err}
			}
			for _, object := range page.Contents {
				copy := copyOf(aws.ToString(object.Key), database)
				if at, ok := protocol.CopyTime(copy.ID); ok {
					copy.At, copy.Size, copy.Folder = at, aws.ToInt64(object.Size), former
					copies = append(copies, copy)
				}
			}
		}
	}
	slices.SortFunc(copies, func(x, y protocol.Copy) int { return y.At.Compare(x.At) })
	return copies, nil
}

var errNoCopy = errors.New("is not in the bucket")

func (b *backups) readCopy(ctx context.Context, app string, database protocol.Database, copy protocol.Copy) (io.ReadCloser, int64, error) {
	bucket, folder, err := b.where(app, database, copy.Folder)
	if err != nil {
		return nil, 0, err
	}
	object, err := s3Client(bucket).GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket.Bucket), Key: copyKey(folder, copy, database)})
	var gone *types.NoSuchKey
	if errors.As(err, &gone) {
		return nil, 0, fmt.Errorf("the copy %s of %s %w", copy.ID, database.Path, errNoCopy)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("the copy %s of %s: %w", copy.ID, database.Path, bucketError{err})
	}
	size, _ := strconv.ParseInt(object.Metadata[sizeNote], 10, 64)
	return object.Body, size, nil
}

func (b *backups) deleteCopy(ctx context.Context, app string, database protocol.Database, copy protocol.Copy) error {
	bucket, folder, err := b.where(app, database, copy.Folder)
	if err != nil {
		return err
	}
	_, err = s3Client(bucket).DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(bucket.Bucket), Key: copyKey(folder, copy, database)})
	return err
}

const keepNewest = 3

func (b *backups) prune(ctx context.Context, app string, database protocol.Database, copies []protocol.Copy) error {
	if len(copies) == 0 {
		return nil
	}
	_, keep := b.config().schedule(app)
	before := copies[0].At.Add(-keep)
	b.mu.Lock()
	proven := b.state(app, database).CheckedCopy
	b.mu.Unlock()
	var err error
	for index, copy := range copies {
		if index >= keepNewest && copy.ID != proven && copy.At.Before(before) {
			err = errors.Join(err, b.deleteCopy(ctx, app, database, copy))
		}
	}
	e := b.engine(app, database)
	undos, undosErr := e.Undos(ctx)
	for _, undo := range undos {
		if undo.At.Before(before) {
			err = errors.Join(err, e.Drop(ctx, undo.ID))
		}
	}
	if dropErr := b.dropFormerNames(ctx); dropErr != nil {
		slog.Warn("backup: could not look whether a former name's folder is empty", "error", dropErr)
	}
	return errors.Join(err, undosErr)
}

func (b *backups) dropFormerNames(ctx context.Context) error {
	config := b.config()
	if config.Bucket == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, listWait)
	defer cancel()
	for _, former := range config.FormerNames {
		prefix := strings.Trim(path.Join(config.Bucket.Path, former), "/") + "/"
		pages := s3.NewListObjectsV2Paginator(s3Client(config.Bucket), &s3.ListObjectsV2Input{Bucket: aws.String(config.Bucket.Bucket), Prefix: aws.String(prefix)})
		left := false
		for pages.HasMorePages() && !left {
			page, err := pages.NextPage(ctx)
			if err != nil {
				return bucketError{err}
			}
			left = slices.ContainsFunc(page.Contents, func(object types.Object) bool {
				return strings.Contains(strings.TrimPrefix(aws.ToString(object.Key), prefix), "/copies/")
			})
		}
		if left {
			continue
		}
		err := changeConfig(func(config *Config) error {
			config.FormerNames = slices.DeleteFunc(config.FormerNames, func(name string) bool { return name == former })
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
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
	if !b.on() && b.config().cloud() == nil {
		return
	}
	for app, databases := range b.running(ctx) {
		for _, database := range databases {
			b.copyIfDue(ctx, app, database)
			b.checkIfDue(ctx, app, database)
			b.saveStates()
		}
	}
}

func (b *backups) copyIfDue(ctx context.Context, app string, database protocol.Database) {
	unlock, ok := tryLock(b.restoreLock(app), syscall.LOCK_SH)
	if !ok {
		return
	}
	defer unlock()
	if b.restoring(app) {
		return
	}
	b.mu.Lock()
	copied, tried := b.state(app, database).LastCopy, b.state(app, database).CloudTried
	checked, checkFailed := b.state(app, database).CheckedAt, b.state(app, database).CheckError != ""
	b.mu.Unlock()
	due, _ := b.config().schedule(app)
	if time.Since(copied) < due && !copied.After(time.Now()) {
		return
	}
	if !b.on() && time.Since(tried) < min(due, cloudAgain) && !tried.After(time.Now()) {
		return
	}
	if checkFailed && time.Since(checked) < checkAgain && !checked.After(time.Now()) {
		return
	}
	err := b.copyDue(ctx, app, database, due)
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.state(app, database)
	if !b.on() && err != nil {
		s.CloudTried = time.Now().UTC()
	}
	if errors.Is(err, errNotRestored) {
		slog.Error("backup: the copy did not restore and was not uploaded", "app", app, "database", database.Path)
		return
	}
	if errors.Is(err, errNoTaker) {
		s.CopyError, s.BucketDown, s.FailingSince = "", false, time.Time{}
		return
	}
	if err == nil {
		s.CopyError, s.BucketDown, s.FailingSince = "", false, time.Time{}
		return
	}
	slog.Error("backup: the copy failed", "app", app, "database", database.Path, "error", err)
	if s.CopyError == "" {
		s.FailingSince = time.Now().UTC()
	}
	var down bucketError
	s.CopyError, s.BucketDown = err.Error(), errors.As(err, &down)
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
	if !b.on() {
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

func (b *backups) copyDue(ctx context.Context, app string, database protocol.Database, due time.Duration) error {
	if !b.on() {
		_, err := b.copyTo(ctx, app, database, protocol.NewCopyID(time.Now()), true)
		return err
	}
	copies, err := b.copies(ctx, app, database)
	if err != nil {
		return fmt.Errorf("copy %s: %w", database.Path, err)
	}
	for len(copies) > 0 && copies[0].At.After(time.Now()) {
		copies = copies[1:]
	}
	if len(copies) > 0 && time.Since(copies[0].At) < due {
		b.mu.Lock()
		b.state(app, database).LastCopy = copies[0].At
		b.mu.Unlock()
		return nil
	}
	at := time.Now().UTC().Truncate(time.Second)
	id, err := b.copyTo(ctx, app, database, protocol.NewCopyID(at), true)
	if err != nil {
		return err
	}
	return b.prune(ctx, app, database, append([]protocol.Copy{{ID: id, At: at}}, copies...))
}

func (b *backups) cannotBackUp(app string) []protocol.DatabaseBackup {
	statuses := []protocol.DatabaseBackup{}
	detected := b.apps.live(app)
	for _, database := range detected.NoBackup {
		statuses = append(statuses, protocol.DatabaseBackup{Database: database.Path, Kind: database.Kind, Error: noBackupText})
	}
	return statuses
}

func (b *backups) caches(app string) []protocol.DatabaseBackup {
	statuses := []protocol.DatabaseBackup{}
	detected := b.apps.live(app)
	for _, cache := range detected.Caches {
		statuses = append(statuses, protocol.DatabaseBackup{Database: cache.Path, Kind: cache.Kind, Note: cacheText})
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
	rows, err := db.Query(`SELECT at, copy, error FROM checks WHERE database = ? ORDER BY at DESC LIMIT ?`, database, shownChecks)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var checks []protocol.Check
	for rows.Next() {
		var c protocol.Check
		if err := rows.Scan(&c.At, &c.Copy, &c.Error); err != nil {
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
	if !s.LastCopy.IsZero() {
		status.CopiedAt = &s.LastCopy
	}
	if !s.CheckedAt.IsZero() {
		status.CheckedAt, status.CheckError, status.CheckedCopy = &s.CheckedAt, s.CheckError, s.CheckedCopy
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
	case !b.on() && s.LastCopy.IsZero() && s.CopyError == "" && (b.config().cloud() == nil || !s.CloudTried.IsZero()):
		status.Error = noBucket(b.config().Name).Error()
	case s.CopyError != "" && time.Since(s.FailingSince) > failGrace:
		status.Error, status.BucketDown = s.CopyError, s.BucketDown
	case b.late(app, s.LastCopy):
		status.Error = "the copies are late: the newest is from " + s.LastCopy.UTC().Format("Jan 2 15:04 UTC")
	}
	if full && b.on() {
		copies, err := b.copies(ctx, app, database)
		if err != nil {
			status.Error = err.Error()
		}
		if status.Copies = copies; len(copies) > 0 {
			status.CopiedAt = &copies[0].At
		}
		status.Undos, _ = b.engine(app, database).Undos(ctx)
	}
	return status
}

func (b *backups) late(app string, copied time.Time) bool {
	if copied.IsZero() {
		return false
	}
	every, _ := b.config().schedule(app)
	return time.Since(copied) > max(2*every, every+time.Hour)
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
	copies, err := b.copies(ctx, app, database)
	if err != nil || len(copies) == 0 {
		return
	}
	newest := copies[0]
	cut, err := b.checkOnce(ctx, app, database, newest)
	if cut {
		slog.Warn("backup: reading the copy for the check broke, once more", "app", app, "database", database.Path, "copy", newest.ID, "error", err)
		cut, err = b.checkOnce(ctx, app, database, newest)
	}
	if errors.Is(err, errNoCopy) || ctx.Err() != nil {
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
		s.CheckedCopy = id
		slog.Info("backup: the check restored the copy", "app", app, "database", database.Path, "copy", id)
	case cut:
		reason = "could not read it: " + shortS3(err)
		s.CheckError = "could not read the copy " + id + ": " + shortS3(err)
	case errors.As(err, new(notChecked)):
		reason = "could not check it: " + err.Error()
		s.CheckError = "could not check the copy " + id + ": " + err.Error()
	default:
		reason = "did not restore: " + err.Error()
		s.CheckError = "the copy " + id + " did not restore: " + err.Error()
	}
	if err != nil {
		slog.Error("backup: the check failed", "app", app, "database", database.Path, "copy", id, "error", err)
	}
	if err := changeState(b.stateDir(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO checks (database, at, copy, error) VALUES (?, ?, ?, ?)`,
			stateKey(app, database), s.CheckedAt, id, reason)
		return err
	}); err != nil {
		slog.Error("backup: write down the check", "error", err)
	}
}

func (b *backups) checkCopy(ctx context.Context, app string, database protocol.Database, copy protocol.Copy, body io.Reader, size int64) error {
	plain, err := b.decrypt(copy, body)
	if err != nil {
		return err
	}
	return b.engine(app, database).Check(ctx, source{copy: plain, size: size})
}

func (b *backups) checkFile(ctx context.Context, app string, database protocol.Database, id string, file *os.File, size int64) error {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return b.checkCopy(ctx, app, database, protocol.Copy{ID: id}, file, size)
}

func (b *backups) checkOnce(ctx context.Context, app string, database protocol.Database, copy protocol.Copy) (cut bool, err error) {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	body, size, err := b.readCopy(ctx, app, database, copy)
	if err != nil {
		return !errors.Is(err, errNoCopy), err
	}
	defer body.Close()
	fromBucket := &remember{reader: body}
	watched, stopWatching := stopWhenStuck(fromBucket, stallLimit, stallLimit, stop)
	defer stopWatching()
	err = b.checkCopy(ctx, app, database, copy, &untilEnd{reader: watched, done: stopWatching}, size)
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

func (b *backups) copyBefore(ctx context.Context, app string) ([]string, error) {
	if b == nil || !b.on() {
		return nil, nil
	}
	var ids []string
	for _, database := range b.databases(ctx, app) {
		id, err := b.copy(ctx, app, database, protocol.NewCopyID(time.Now()))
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

func (b *backups) one(app, name string) (protocol.Database, error) {
	all := b.apps.liveDatabases(app)
	for _, database := range all {
		if database.Path == name || name == "" && len(all) == 1 {
			return database, nil
		}
		if other, ok := strings.CutPrefix(name, database.Path+"/"); ok && database.Postgres() && other != "" {
			database.Path, database.Name = name, other
			return database, nil
		}
	}
	if name == "" && len(all) > 1 {
		return protocol.Database{}, errors.New("the app has several databases: name the one")
	}
	return protocol.Database{}, fmt.Errorf("no database %s in %s", name, app)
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
	copy, err := b.restoreFrom(ctx, request, database)
	if err != nil {
		return "", err
	}
	mark := restoreMark{ID: request.ID, App: request.App, Database: database.Path, Undo: protocol.NewCopyID(time.Now()), From: request.Undo, State: protocol.RestoreRunning}
	if err := b.writeRestore(mark); err != nil {
		return "", fmt.Errorf("write the restore down: %w", err)
	}
	unlock := b.apps.lock(request.App)
	from := source{undo: request.Undo}
	if request.Undo == "" {
		var body io.ReadCloser
		if body, from.size, err = b.readCopy(ctx, request.App, database, copy); err == nil {
			defer body.Close()
			from.copy, err = b.decrypt(copy, body)
		}
	}
	if err == nil {
		err = b.engine(request.App, database).Restore(ctx, from, mark.Undo)
	}
	unlock()
	b.finish(mark, err)
	return mark.Undo, err
}

func (b *backups) lockRestore(ctx context.Context, app string, out io.Writer) (unlock func(), err error) {
	for said := false; ; {
		if unlock, ok := tryLock(b.restoreLock(app), syscall.LOCK_EX); ok {
			return unlock, nil
		}
		if !said {
			fmt.Fprintf(out, "waiting for a copy or another restore of %s to end\n", app)
			said = true
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (b *backups) restoreFrom(ctx context.Context, request protocol.BackupRestore, database protocol.Database) (protocol.Copy, error) {
	hint := fmt.Sprintf("See them with `%s`", appCommand(request.App, "backups"))
	switch {
	case protocol.ValidCopyID(request.Copy):
		copies, err := b.copies(ctx, request.App, database)
		if err != nil {
			return protocol.Copy{}, err
		}
		for _, copy := range copies {
			if copy.ID == request.Copy {
				return copy, nil
			}
		}
		return protocol.Copy{}, fmt.Errorf("%s has no copy %s. %s", database.Path, request.Copy, hint)
	case protocol.ValidCopyID(request.Undo):
		undos, err := b.engine(request.App, database).Undos(ctx)
		if err != nil {
			return protocol.Copy{}, err
		}
		for _, undo := range undos {
			if undo.ID == request.Undo {
				return protocol.Copy{}, nil
			}
		}
		return protocol.Copy{}, fmt.Errorf("%s has no undo %s%s. %s", database.Path, undoPrefix, request.Undo, hint)
	}
	return protocol.Copy{}, errors.New("pick a copy or an undo to go back to. " + hint)
}

func (b *backups) finish(mark restoreMark, err error) {
	now := time.Now().UTC()
	mark.State, mark.FinishedAt = protocol.RestoreDone, &now
	if err != nil {
		mark.State, mark.Error = protocol.RestoreFailed, err.Error()
	}
	if err := b.writeRestore(mark); err != nil {
		slog.Error("backup: write down how a restore ended", "id", mark.ID, "error", err)
	}
	slog.Info("backup: restore", "app", mark.App, "database", mark.Database, "state", mark.State, "error", mark.Error)
}

func (b *backups) writeRestore(mark restoreMark) error {
	return changeState(b.stateDir(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM restores WHERE id = ?`, mark.ID); err != nil {
			return err
		}
		return insertRestore(tx, mark)
	})
}

func insertRestore(tx *sql.Tx, mark restoreMark) error {
	_, err := tx.Exec(`INSERT OR IGNORE INTO restores (id, app, database, undo, from_undo, state, error, finished_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		mark.ID, mark.App, mark.Database, mark.Undo, mark.From, mark.State, mark.Error, mark.FinishedAt)
	return err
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
		return mark.App == app && mark.State == protocol.RestoreRunning
	})
}

func (b *backups) recover(ctx context.Context) {
	for _, mark := range b.marks() {
		if mark.State != protocol.RestoreRunning {
			continue
		}
		if unlock, ok := tryLock(b.restoreLock(mark.App), syscall.LOCK_EX); ok {
			b.recoverRestore(ctx, mark)
			unlock()
		}
	}
}

func (b *backups) recoverRestore(ctx context.Context, mark restoreMark) {
	database, err := b.one(mark.App, mark.Database)
	switched := false
	if err == nil {
		switched, err = b.engine(mark.App, database).Recover(ctx, mark)
	}
	startErr := b.apps.compose(context.WithoutCancel(ctx), mark.App, b.apps.composeJSON(mark.App), func(string, ...any) {}, "start")
	if err != nil {
		slog.Error("backup: how a restore that was cut off ended is not known yet", "app", mark.App, "database", mark.Database, "error", err)
		return
	}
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
	body, _ := json.Marshal(value)
	return writeWhole(name, body)
}

func writeWhole(name string, body []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(name), filepath.Base(name)+".new-*")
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

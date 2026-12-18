package daemon

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	"filippo.io/age"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

const undoPrefix = "undo-"

func BackupsHere(ctx context.Context, dir, app, from string) ([]protocol.DatabaseBackup, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return nil, err
	}
	b := a.backups
	b.other = from
	statuses := []protocol.DatabaseBackup{}
	for _, database := range b.databases(ctx, app) {
		statuses = append(statuses, b.status(ctx, app, database, true))
	}
	statuses = append(statuses, b.cannotBackUp(app)...)
	return append(statuses, b.caches(app)...), nil
}

type Copied struct {
	Database string `json:"database"`
	Copy     string `json:"copy"`
}

func BackupHere(ctx context.Context, dir, app string, out io.Writer) ([]Copied, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return nil, err
	}
	b := a.backups
	if !b.on() {
		name := b.config().Name
		return nil, fmt.Errorf("`%s backups add` copies into a bucket, and %s has none: set one with `%s`. Without one, the copies on its schedule go to %s cloud, when it watches %s", build.Name, name, serverCommand(name, "backups", "set", "--bucket", "<name>"), build.Name, name)
	}
	databases := b.databases(ctx, app)
	if len(databases) == 0 {
		return nil, fmt.Errorf("%s has no database %s can copy", app, build.Name)
	}
	copied := []Copied{}
	for _, database := range databases {
		fmt.Fprintf(out, "copying %s\n", database.Path)
		id, err := b.copyNow(ctx, app, database)
		if err != nil {
			return copied, err
		}
		copied = append(copied, Copied{Database: database.Path, Copy: id})
	}
	return copied, nil
}

func (b *backups) copyNow(ctx context.Context, app string, database protocol.Database) (string, error) {
	unlock, ok := tryLock(b.restoreLock(app), syscall.LOCK_SH)
	if !ok || b.restoring(app) {
		if ok {
			unlock()
		}
		return "", fmt.Errorf("a restore of %s runs: copy it when it is done", app)
	}
	defer unlock()
	return b.copy(ctx, app, database, protocol.NewCopyID(time.Now()))
}

type Restore struct {
	App      string
	To       string
	Database string
	From     string
	Key      string
}

var ErrNeedsYourKey = errors.New("the server's key does not open this copy")

type Restored struct {
	Database string `json:"database"`
	To       string `json:"to"`
	Undo     string `json:"undo"`
}

func RestoreHere(ctx context.Context, dir string, r Restore, out io.Writer) (Restored, error) {
	return restoreHere(ctx, newApps(dir), r, out)
}

func restoreHere(ctx context.Context, a *apps, r Restore, out io.Writer) (Restored, error) {
	if err := a.mustHave(r.App); err != nil {
		return Restored{}, err
	}
	if r.To == BeforeSQL {
		var err error
		if r.Database, r.To, err = a.beforeSQLCopy(r.App); err != nil {
			return Restored{}, err
		}
	}
	b := a.backups
	b.other = r.From
	if r.Key != "" {
		key, err := age.ParseHybridIdentity(strings.TrimSpace(r.Key))
		if err != nil {
			return Restored{}, errors.New("this is not a backup key: one starts with AGE-SECRET-KEY-PQ-1")
		}
		b.key = key
	}
	database, err := b.one(r.App, r.Database)
	if err != nil {
		return Restored{}, err
	}
	request := protocol.BackupRestore{ID: newRestoreID(), App: r.App, Database: database.Path}
	if undo, ok := strings.CutPrefix(r.To, undoPrefix); ok {
		if !protocol.ValidCopyID(undo) {
			return Restored{}, fmt.Errorf("%q is not an undo. See them with `%s`", r.To, appCommand(r.App, "backups"))
		}
		request.Undo = undo
	} else {
		request.Copy, err = b.copyFor(ctx, r.App, database, r.To)
	}
	if err != nil {
		return Restored{}, err
	}
	fmt.Fprintf(out, "restoring %s to %s\n", database.Path, cmp.Or(request.Copy, r.To))
	undo, err := b.restore(ctx, request, out)
	if (errors.Is(err, errWrongKey) || errors.Is(err, errNoServerKey)) && r.Key == "" {
		return Restored{}, ErrNeedsYourKey
	}
	if err != nil {
		return Restored{}, err
	}
	return Restored{Database: database.Path, To: cmp.Or(request.Copy, r.To), Undo: undoPrefix + undo}, nil
}

func newRestoreID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var timeLayouts = []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04"}

func (b *backups) copyFor(ctx context.Context, app string, database protocol.Database, to string) (string, error) {
	if protocol.ValidCopyID(to) {
		return to, nil
	}
	var at time.Time
	var err error
	for _, layout := range timeLayouts {
		if at, err = time.Parse(layout, to); err == nil {
			break
		}
	}
	if err != nil {
		return "", fmt.Errorf("%q is not a copy, a time like 2026-11-27T14:07 (UTC) or an undo. See them with `%s`", to, appCommand(app, "backups"))
	}
	copies, err := b.copies(ctx, app, database)
	if err != nil {
		return "", err
	}
	for _, copy := range copies {
		if !copy.At.After(at) {
			return copy.ID, nil
		}
	}
	return "", fmt.Errorf("%s has no copy from %s or before", database.Path, at.UTC().Format("Jan 2 15:04 UTC"))
}

func BucketHere() (*Bucket, error) {
	config, err := LoadConfig()
	if err != nil || config.Bucket == nil {
		return nil, err
	}
	bucket := *config.Bucket
	bucket.SecretKey = ""
	return &bucket, nil
}

func SetBucketHere(ctx context.Context, bucket Bucket) (*Bucket, error) {
	config, err := readConfig()
	if err != nil {
		return nil, err
	}
	config.Bucket = &bucket
	if err := config.check(); err != nil {
		return nil, err
	}
	if bucket.Locked, err = checkBucket(ctx, named(config)); err != nil {
		return nil, fmt.Errorf("%s could not write to the bucket with these keys: %s", build.Name, shortS3(err))
	}
	err = changeConfig(func(config *Config) error {
		config.Bucket = &bucket
		return nil
	})
	if err != nil {
		return nil, err
	}
	return BucketHere()
}

type BucketCheck struct {
	*Bucket
	Error    string     `json:"error,omitempty"`
	CopiesTo []string   `json:"copies_to"`
	Checked  *time.Time `json:"checked,omitempty"`
}

func CheckBucketHere(ctx context.Context, dir string) (BucketCheck, error) {
	config, err := readConfig()
	if err != nil {
		return BucketCheck{}, err
	}
	check := BucketCheck{CopiesTo: []string{}}
	for _, watcher := range config.Watchers {
		if takesCopies(ctx, watcher) {
			check.CopiesTo = append(check.CopiesTo, watcher.URL)
		}
	}
	check.Checked = lastChecked(newApps(dir).backups.statuses(ctx))
	if config.Bucket == nil {
		return check, nil
	}
	locked, err := checkBucket(ctx, named(config))
	if err != nil {
		check.Bucket, _ = BucketHere()
		check.Error = shortS3(err)
		return check, nil
	}
	if locked != config.Bucket.Locked {
		checked := *config.Bucket
		err := changeConfig(func(config *Config) error {
			if config.Bucket != nil && *config.Bucket == checked {
				config.Bucket.Locked = locked
			}
			return nil
		})
		if err != nil {
			return BucketCheck{}, err
		}
	}
	check.Bucket, err = BucketHere()
	return check, err
}

func lastChecked(statuses map[string][]protocol.DatabaseBackup) *time.Time {
	var oldest *time.Time
	for _, databases := range statuses {
		for _, database := range databases {
			if database.CopiedAt == nil {
				continue
			}
			if database.CheckedAt == nil || database.CheckError != "" {
				return nil
			}
			if oldest == nil || database.CheckedAt.Before(*oldest) {
				oldest = database.CheckedAt
			}
		}
	}
	return oldest
}

func BackupKeyHere() (*BackupKey, error) {
	config, err := readConfig()
	return config.BackupKey, err
}

func SetBackupKeyHere(public string) error {
	return changeConfig(func(config *Config) error {
		if config.BackupKey == nil || config.BackupKey.Public != public {
			config.BackupKey = &BackupKey{Public: public}
		}
		return nil
	})
}

func ConfirmBackupKeyHere(public string) error {
	return changeConfig(func(config *Config) error {
		if config.BackupKey == nil || config.BackupKey.Public != public {
			return errors.New("the server has another backup key by now: confirm that one")
		}
		config.BackupKey.Confirmed = true
		return nil
	})
}

type KeyCopy struct {
	App      string `json:"app"`
	Database string `json:"database"`
	Kind     string `json:"kind"`
	Copy     string `json:"copy"`
}

func KeyCopyHere(ctx context.Context, dir string, out io.Writer) (*KeyCopy, error) {
	b := newApps(dir).backups
	var smallest *KeyCopy
	var smallestDatabase protocol.Database
	smallestSize := int64(0)
	for app, databases := range b.running(ctx) {
		for _, database := range databases {
			size, err := b.engine(app, database).Size(ctx)
			if err == nil && (smallest == nil || size < smallestSize) {
				smallest, smallestDatabase, smallestSize = &KeyCopy{App: app, Database: database.Path, Kind: database.Kind}, database, size
			}
		}
	}
	if smallest == nil || !b.on() {
		return smallest, nil
	}
	fmt.Fprintf(out, "copying %s of %s\n", smallest.Database, smallest.App)
	id, err := b.copyNow(ctx, smallest.App, smallestDatabase)
	smallest.Copy = id
	return smallest, err
}

func SendCopyHere(ctx context.Context, dir string, copy KeyCopy, out io.Writer) error {
	b := newApps(dir).backups
	database, err := b.one(copy.App, copy.Database)
	if err != nil {
		return err
	}
	if copy.Copy == "" {
		return b.copyEncrypted(ctx, b.engine(copy.App, database), out)
	}
	copies, err := b.copies(ctx, copy.App, database)
	if err != nil {
		return err
	}
	found := slices.IndexFunc(copies, func(each protocol.Copy) bool { return each.ID == copy.Copy })
	if found < 0 {
		return fmt.Errorf("the copy %s of %s %w", copy.Copy, database.Path, errNoCopy)
	}
	body, _, err := b.readCopy(ctx, copy.App, database, copies[found])
	if err != nil {
		return err
	}
	defer body.Close()
	_, err = io.Copy(out, body)
	return err
}

func AlertsHere() ([]string, error) {
	config, err := LoadConfig()
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, destination := range config.Alerts {
		names = append(names, alertName(destination))
	}
	return names, nil
}

func alertName(d alert.Destination) string {
	if d.Kind == "telegram" {
		return "telegram chat " + d.ChatID
	}
	if d.Kind == "email" {
		return "email " + d.To
	}
	if link, err := url.Parse(d.URL); err == nil && link.Host != "" {
		return d.Kind + " " + link.Host
	}
	return d.Kind
}

func AddAlertHere(ctx context.Context, destination alert.Destination) error {
	config, err := readConfig()
	if err != nil {
		return err
	}
	if err := alert.Send(ctx, destination, testAlert(named(config))); err != nil {
		return fmt.Errorf("the test alert did not go out, so nothing changed: %w", err)
	}
	return changeConfig(func(config *Config) error {
		config.Alerts = append(config.Alerts, destination)
		return nil
	})
}

func RemoveAlertHere(number int) error {
	return changeConfig(func(config *Config) error {
		if number < 1 || number > len(config.Alerts) {
			return fmt.Errorf("there is no alert %d: the server has %d", number, len(config.Alerts))
		}
		config.Alerts = slices.Delete(config.Alerts, number-1, number)
		return nil
	})
}

func SendTestAlertHere(ctx context.Context) error {
	config, err := LoadConfig()
	if err != nil {
		return err
	}
	if len(config.Alerts) == 0 {
		return errors.New("the server has no alerts yet: add one with `" + serverCommand(config.Name, "alerts", "add", "<kind>") + "`")
	}
	var failed error
	for _, destination := range config.Alerts {
		if err := alert.Send(ctx, destination, testAlert(config)); err != nil {
			failed = errors.Join(failed, fmt.Errorf("%s: %w", alertName(destination), err))
		}
	}
	return failed
}

func testAlert(config Config) alert.Message {
	return alert.Message{Event: "test", Server: config.Name, Title: "a test alert from " + config.Name, Text: "Alerts from this server reach you here.", OK: true}
}

func WatchersHere() ([]string, error) {
	config, err := LoadConfig()
	if err != nil {
		return nil, err
	}
	addresses := []string{}
	for _, watcher := range config.Watchers {
		addresses = append(addresses, watcher.URL)
	}
	return addresses, nil
}

func ConnectWatcherHere(ctx context.Context, dir string, watcher Watcher) error {
	if watcher.Token == "" {
		return errors.New("a watcher needs its token for this server: get it with `" + build.Name + " watcher token --server <server>` on the watcher")
	}
	config, err := readConfig()
	if err != nil {
		return err
	}
	if err := newWatch(newApps(dir)).send(ctx, config, watcher); err != nil {
		return fmt.Errorf("the watcher did not take a report, so the server does not report there: %w", err)
	}
	return changeConfig(func(config *Config) error {
		config.Watchers = slices.DeleteFunc(config.Watchers, func(w Watcher) bool { return w.URL == watcher.URL })
		config.Watchers = append(config.Watchers, watcher)
		return nil
	})
}

func DisconnectWatcherHere(address string) error {
	return changeConfig(func(config *Config) error {
		kept := slices.DeleteFunc(slices.Clone(config.Watchers), func(w Watcher) bool { return w.URL == address })
		if len(kept) == len(config.Watchers) {
			return fmt.Errorf("the server reports to no watcher at %s", address)
		}
		config.Watchers = kept
		return nil
	})
}

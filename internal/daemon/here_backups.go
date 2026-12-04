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

// What the CLI asks about backups, and the parts of the config it changes:
// the bucket, the alerts and the watchers. Each runs on the server as
// `moin here …`, as root. The daemon reads the config again every minute,
// so nothing here has to tell it.

// undoPrefix is what the CLI writes before the ID of an undo: restore
// --to undo-20261127T140000Z-482913.
const undoPrefix = "undo-"

// BackupsHere says how the databases of app are backed up: the copies in
// the bucket, the undos of earlier restores, and the last daily check with
// the copy it proved. from names another server, to see the copies that
// one left in the bucket; "" is this server.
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

// Copied is one copy BackupHere took.
type Copied struct {
	Database string `json:"database"`
	Copy     string `json:"copy"`
}

// BackupHere copies every database of app into the bucket now.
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
		return nil, fmt.Errorf("%s has no database moin can copy", app)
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

// copyNow copies one database into the bucket now. Like every copy it
// shares the app's restore lock: during a restore there is none.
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

// Restore is one restore the CLI asks for. To is a copy by its ID, the
// newest copy at or before a time like 2026-11-27T14:07 (UTC),
// undo-<id>, the state before an earlier restore, or before-sql, the copy
// before the last `moin sql --write`. Database names the database, "" for
// an app that has one.
//
// From and Key are for the day a server is gone: From names that server,
// whose copies in the bucket are restored here, and Key is your backup
// key, its private half, which opens them. The key is used for this one
// restore and written nowhere.
type Restore struct {
	App      string
	To       string
	Database string
	From     string
	Key      string
}

// ErrNeedsYourKey is a restore without your key of a copy another server
// made: the key of this one does not open it, and nothing changed. The
// CLI says the command that opens it, which it knows as you typed it.
var ErrNeedsYourKey = errors.New("the key of this server does not open the copy: another server made it. Nothing changed")

// Restored is how a restore ended: what the database went back to, and the
// undo that brings back what it was before.
type Restored struct {
	Database string `json:"database"`
	To       string `json:"to"`
	Undo     string `json:"undo"`
}

// RestoreHere puts a database of an app back.
func RestoreHere(ctx context.Context, dir string, r Restore, out io.Writer) (Restored, error) {
	return restoreHere(ctx, newApps(dir), r, out)
}

func restoreHere(ctx context.Context, a *apps, r Restore, out io.Writer) (Restored, error) {
	if err := a.mustHave(r.App); err != nil {
		return Restored{}, err
	}
	if r.To == BeforeSQL {
		// The copy before the last `moin sql --write`, and its database.
		var err error
		if r.Database, r.To, err = a.beforeSQLCopy(r.App); err != nil {
			return Restored{}, err
		}
	}
	b := a.backups
	b.other = r.From
	if r.Key != "" {
		keys, err := ParseBackupKeys(r.Key)
		if err != nil {
			return Restored{}, err
		}
		b.keys = keys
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
	if errors.Is(err, errWrongKey) && r.Key == "" {
		return Restored{}, ErrNeedsYourKey
	}
	if err != nil {
		return Restored{}, err
	}
	return Restored{Database: database.Path, To: cmp.Or(request.Copy, r.To), Undo: undoPrefix + undo}, nil
}

// newRestoreID names one restore in the daemon's notes.
func newRestoreID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// timeLayouts are how a restore names a moment, in UTC.
var timeLayouts = []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04"}

// copyFor is the copy a restore names: its ID, or the newest copy at or
// before a time.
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

// BucketHere is the server's bucket without its secret key, nil for none.
func BucketHere() (*Bucket, error) {
	config, err := LoadConfig()
	if err != nil || config.Bucket == nil {
		return nil, err
	}
	bucket := *config.Bucket
	bucket.SecretKey = ""
	return &bucket, nil
}

// SetBucketHere makes bucket the server's bucket, once a test file went in
// with its keys, and answers it without its secret key. Whether the bucket
// is locked is written down with it, and never stops the setup.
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
		return nil, fmt.Errorf("moin could not write to the bucket with these keys: %s", shortS3(err))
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

// BucketCheck is where the server's copies go, checked now: its bucket
// without the secret key, and the watchers that take copies, like moin
// cloud. Error is why the server could not write to the bucket, "" when
// it could. Checked is when the daily check last restored a copy of
// every database (lastChecked).
type BucketCheck struct {
	*Bucket
	Error    string     `json:"error,omitempty"`
	CopiesTo []string   `json:"copies_to"`
	Checked  *time.Time `json:"checked,omitempty"`
}

// CheckBucketHere checks where the server's copies go now: whether the
// server can write to its bucket, and whether that is locked, which it
// writes down, and which watchers take copies. Bucket is nil for none.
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
			// Only when it is still the bucket that was checked.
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

// lastChecked is when the daily check last restored a copy of every
// database that has copies: the oldest of their newest checks. nil when
// there is none, or when one has no check yet or its last one failed.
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

// BackupKeyHere is the public half of your backup key as the server has
// it, and whether you confirmed it; nil for none.
func BackupKeyHere() (*BackupKey, error) {
	config, err := readConfig()
	return config.BackupKey, err
}

// SetBackupKeyHere makes public the public half of your backup key: every
// copy from now on is encrypted for it. A new key is not confirmed.
func SetBackupKeyHere(public string) error {
	if _, err := age.ParseHybridRecipient(public); err != nil {
		return errors.New("this is not the public half of a post-quantum backup key, like age1pq1…")
	}
	return changeConfig(func(config *Config) error {
		if config.BackupKey == nil || config.BackupKey.Public != public {
			config.BackupKey = &BackupKey{Public: public}
		}
		return nil
	})
}

// ConfirmBackupKeyHere writes down that you have the private half of the
// key public: the CLI opened a copy with it on your laptop.
func ConfirmBackupKeyHere(public string) error {
	return changeConfig(func(config *Config) error {
		if config.BackupKey == nil || config.BackupKey.Public != public {
			return errors.New("the server has another backup key by now: confirm that one")
		}
		config.BackupKey.Confirmed = true
		return nil
	})
}

// KeyCopy is the copy the CLI opens on your laptop to prove your key.
type KeyCopy struct {
	App      string `json:"app"`
	Database string `json:"database"`
	Kind     string `json:"kind"`
	Copy     string `json:"copy"`
}

// KeyCopyHere takes a copy of the smallest database on the server now,
// encrypted for your key as it is in the config, and names it. A server
// without a bucket only names the database: its copy is made when it is
// sent (SendCopyHere). A server without a database answers nil: there is
// nothing to open yet.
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

// SendCopyHere writes a copy to out as it lies in the bucket: encrypted.
// A copy without an ID is made now and written as it would leave the
// server, for one that has no bucket.
func SendCopyHere(ctx context.Context, dir string, copy KeyCopy, out io.Writer) error {
	b := newApps(dir).backups
	database, err := b.one(copy.App, copy.Database)
	if err != nil {
		return err
	}
	if copy.Copy == "" {
		return b.copyEncrypted(ctx, b.engine(copy.App, database), out)
	}
	// The copy may be in the folder of a former name.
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

// AlertsHere names where the server's alerts go, without a token or the
// secret part of a URL.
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

// alertName names a destination for people: its kind and where it goes.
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

// AddAlertHere adds a destination for alerts, once a test alert reached it.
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

// RemoveAlertHere removes destination number, counted from 1 as
// AlertsHere lists them.
func RemoveAlertHere(number int) error {
	return changeConfig(func(config *Config) error {
		if number < 1 || number > len(config.Alerts) {
			return fmt.Errorf("there is no alert %d: the server has %d", number, len(config.Alerts))
		}
		config.Alerts = slices.Delete(config.Alerts, number-1, number)
		return nil
	})
}

// SendTestAlertHere sends a test alert to every destination and says which
// did not take it.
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

// testAlert is the alert that shows a destination works.
func testAlert(config Config) alert.Message {
	return alert.Message{Event: "test", Server: config.Name, Title: "a test alert from " + config.Name, Text: "Alerts from this server reach you here.", OK: true}
}

// WatchersHere lists the addresses of the watchers the server reports to.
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

// ConnectWatcherHere has the server report to one more watcher, or gives a
// watcher it has a new token. It sends the first report now: an address
// the daemon cannot report to, a wrong token or a watcher that is away is
// the error, and nothing is saved.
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

// DisconnectWatcherHere stops the reports to the watcher at address.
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

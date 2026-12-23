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
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/protocol"
)

const undoPrefix = "undo-"

func BackupsHere(ctx context.Context, dir, app, from string) ([]protocol.DatabaseBackup, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return nil, err
	}
	if from != "" {
		if err := protocol.CheckName(from); err != nil {
			return nil, err
		}
	}
	b := newBackups(a)
	b.other = from
	statuses := []protocol.DatabaseBackup{}
	for _, database := range b.databases(ctx, app) {
		statuses = append(statuses, b.status(ctx, app, database, true))
	}
	statuses = append(statuses, b.cannotBackUp(app)...)
	return statuses, nil
}

type BackedUp struct {
	Database string `json:"database"`
	Backup   string `json:"backup"`
}

func BackupHere(ctx context.Context, dir, app string, out io.Writer) ([]BackedUp, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return nil, err
	}
	b := newBackups(a)
	if !b.on() {
		name := b.config().Name
		return nil, fmt.Errorf("`%s backup add` backs up into a bucket, and %s has none: set one with `%s`. Without one, the backups on its schedule go to %s cloud, when it watches %s", build.Name, name, serverCommand(name, "backup", "set", "--bucket", "<name>"), build.Name, name)
	}
	databases := b.databases(ctx, app)
	if len(databases) == 0 {
		return nil, fmt.Errorf("%s has no database %s can back up", app, build.Name)
	}
	backedUp := []BackedUp{}
	for _, database := range databases {
		fmt.Fprintf(out, "backing up %s\n", database.Path)
		id, err := b.backupNow(ctx, app, database)
		if err != nil {
			return backedUp, err
		}
		backedUp = append(backedUp, BackedUp{Database: database.Path, Backup: id})
	}
	return backedUp, nil
}

func (b *backups) backupNow(ctx context.Context, app string, database protocol.Database) (string, error) {
	unlock, ok := tryLock(b.restoreLock(app), syscall.LOCK_SH)
	if !ok || b.restoring(app) {
		if ok {
			unlock()
		}
		return "", fmt.Errorf("a restore of %s runs: back it up when it is done", app)
	}
	defer unlock()
	return b.backup(ctx, app, database, protocol.NewBackupID(time.Now()))
}

type Restore struct {
	App      string
	To       string
	Database string
	From     string
	Key      string
}

var ErrNeedsYourKey = errors.New("the server's key does not open this backup")

type Restored struct {
	Database string `json:"database"`
	To       string `json:"to"`
	Undo     string `json:"undo"`
}

func RestoreHere(ctx context.Context, dir string, r Restore, out io.Writer) (Restored, error) {
	return restoreHere(ctx, newBackups(newApps(dir)), r, out)
}

func restoreHere(ctx context.Context, b *backups, r Restore, out io.Writer) (Restored, error) {
	if err := b.apps.mustHave(r.App); err != nil {
		return Restored{}, err
	}
	if r.From != "" {
		if err := protocol.CheckName(r.From); err != nil {
			return Restored{}, err
		}
	}
	if r.To == BeforeSQL {
		var err error
		if r.Database, r.To, err = b.apps.beforeSQLBackup(r.App); err != nil {
			return Restored{}, err
		}
	}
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
		if !protocol.ValidBackupID(undo) {
			return Restored{}, fmt.Errorf("%q is not an undo. See them with `%s`", r.To, appCommand(r.App, "backup"))
		}
		request.Undo = undo
	} else {
		request.Backup, err = b.backupFor(ctx, r.App, database, r.To)
	}
	if err != nil {
		return Restored{}, err
	}
	fmt.Fprintf(out, "restoring %s to %s\n", database.Path, cmp.Or(request.Backup, r.To))
	undo, err := b.restore(ctx, request, out)
	if (errors.Is(err, errWrongKey) || errors.Is(err, errNoServerKey)) && r.Key == "" {
		return Restored{}, ErrNeedsYourKey
	}
	if err != nil {
		return Restored{}, err
	}
	return Restored{Database: database.Path, To: cmp.Or(request.Backup, r.To), Undo: undoPrefix + undo}, nil
}

func newRestoreID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var timeLayouts = []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04"}

func (b *backups) backupFor(ctx context.Context, app string, database protocol.Database, to string) (string, error) {
	if protocol.ValidBackupID(to) {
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
		return "", fmt.Errorf("%q is not a backup, a time like 2026-11-27T14:07 (UTC) or an undo. See them with `%s`", to, appCommand(app, "backup"))
	}
	list, err := b.list(ctx, app, database)
	if err != nil {
		return "", err
	}
	for _, backup := range list {
		if !backup.At.After(at) {
			return backup.ID, nil
		}
	}
	return "", fmt.Errorf("%s has no backup from %s or before", database.Path, human.Date(at))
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
	Error   string     `json:"error,omitempty"`
	Cloud   bool       `json:"cloud"`
	Checked *time.Time `json:"checked,omitempty"`
}

func CheckBucketHere(ctx context.Context, dir string) (BucketCheck, error) {
	config, err := readConfig()
	if err != nil {
		return BucketCheck{}, err
	}
	check := BucketCheck{}
	if cloud := config.Cloud; cloud != nil {
		check.Cloud = takesBackups(ctx, *cloud)
	}
	check.Checked = lastChecked(newBackups(newApps(dir)).statuses(ctx))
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
			if database.BackedUpAt == nil {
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

type KeyBackup struct {
	App      string `json:"app"`
	Database string `json:"database"`
	Kind     string `json:"kind"`
	Backup   string `json:"backup"`
}

func KeyBackupHere(ctx context.Context, dir string, out io.Writer) (*KeyBackup, error) {
	b := newBackups(newApps(dir))
	var smallest *KeyBackup
	var smallestDatabase protocol.Database
	smallestSize := int64(0)
	for app, databases := range b.running(ctx) {
		for _, database := range databases {
			size, err := b.engine(app, database).Size(ctx)
			if err == nil && (smallest == nil || size < smallestSize) {
				smallest, smallestDatabase, smallestSize = &KeyBackup{App: app, Database: database.Path, Kind: database.Kind}, database, size
			}
		}
	}
	if smallest == nil || !b.on() {
		return smallest, nil
	}
	fmt.Fprintf(out, "backing up %s of %s\n", smallest.Database, smallest.App)
	id, err := b.backupNow(ctx, smallest.App, smallestDatabase)
	smallest.Backup = id
	return smallest, err
}

func SendBackupHere(ctx context.Context, dir string, backup KeyBackup, out io.Writer) error {
	a := newApps(dir)
	if err := a.mustHave(backup.App); err != nil {
		return err
	}
	b := newBackups(a)
	database, err := b.one(backup.App, backup.Database)
	if err != nil {
		return err
	}
	if backup.Backup == "" {
		return b.backupEncrypted(ctx, b.engine(backup.App, database), out)
	}
	list, err := b.list(ctx, backup.App, database)
	if err != nil {
		return err
	}
	found := slices.IndexFunc(list, func(each protocol.Backup) bool { return each.ID == backup.Backup })
	if found < 0 {
		return fmt.Errorf("the backup %s of %s %w", backup.Backup, database.Path, errNoBackup)
	}
	body, _, err := b.readBackup(ctx, backup.App, database, list[found])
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

func testAlert(config Config) alert.Message {
	return alert.Message{Event: "test", Server: config.Name, Title: "a test alert from " + config.Name, Text: "Alerts from this server reach you here.", OK: true}
}

func ConnectCloudHere(ctx context.Context, dir string, cloud Cloud) error {
	if cloud.Token == "" {
		return errors.New("no token of " + build.Name + " cloud for this server")
	}
	if strings.TrimRight(cloud.URL, "/") != build.CloudURL() {
		return fmt.Errorf("this server reports only to %s cloud at %s, not to %s", build.Name, build.CloudURL(), cloud.URL)
	}
	config, err := readConfig()
	if err != nil {
		return err
	}
	a := newApps(dir)
	if err := newWatch(a, newBackups(a)).send(ctx, config, cloud); err != nil {
		return fmt.Errorf("%s cloud did not take a report, so the server does not report there: %w", build.Name, err)
	}
	return changeConfig(func(config *Config) error {
		config.Cloud = &cloud
		return nil
	})
}

func DisconnectCloudHere() error {
	return changeConfig(func(config *Config) error {
		config.Cloud = nil
		return nil
	})
}

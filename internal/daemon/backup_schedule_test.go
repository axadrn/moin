package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/protocol"
)

func changeBackupState(b *backups, database protocol.Database, change func(*state)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	change(b.state("shop", database))
}

func backupAge(b *backups, database protocol.Database, age time.Duration) {
	at := time.Now().Add(-age)
	changeBackupState(b, database, func(s *state) { s.LastBackup, s.CloudTried = at, at })
}

func backupProblems(t *testing.T, b *backups, database protocol.Database) map[string]bool {
	t.Helper()
	status := b.status(context.Background(), "shop", database, false)
	open := map[string]bool{}
	for key := range newWatch(b.apps, b).problems(b.config(), nil, map[string][]protocol.DatabaseBackup{"shop": {status}}) {
		open[key] = true
	}
	return open
}

func shopWithPostgres(t *testing.T) (*backups, protocol.Database) {
	t.Helper()
	b, _ := shopWithSQLite(t)
	fakeCommand(t, "docker", "exit 0")
	database := protocol.Database{Path: protocol.ServiceKey(protocol.DatabasePostgres, "db"), Kind: protocol.DatabasePostgres, Service: "db"}
	writeDeploy(t, b.apps.deployDir("shop", 1), deployJSON{Detected: protocol.Detected{Databases: []protocol.Database{database}}})
	return b, database
}

func stopShop(t *testing.T, b *backups) {
	t.Helper()
	if err := b.apps.change("shop", func(state *App) error { state.Stopped = true; return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestBackupBeforeADeployDoesNotDelayTheCloudCopy(t *testing.T) {
	journal(t)
	b, database := shopWithSQLite(t)
	cloud := newFakeCloud(t)
	bucket := withFakeBucket(t, b, Config{Cloud: &cloud.config, Backups: Backups{Apps: map[string]Schedule{"shop": {Every: "1d"}}}})
	ctx := context.Background()
	b.backupIfDue(ctx, "shop", database)
	for range 3 {
		backupAge(b, database, day)
		if _, err := b.backupBefore(ctx, "shop", t.Logf); err != nil {
			t.Fatal(err)
		}
		b.backupIfDue(ctx, "shop", database)
	}
	if len(cloud.started) != 4 || len(bucket.objects) != 7 {
		t.Fatalf("moin cloud got %d backups, want 4; the bucket %d, want 7", len(cloud.started), len(bucket.objects))
	}
	b.backupIfDue(ctx, "shop", database)
	if len(cloud.started) != 4 || len(bucket.objects) != 7 {
		t.Fatalf("a backup that was not due: cloud %d, bucket %d", len(cloud.started), len(bucket.objects))
	}
}

func TestBackupBeforeADeployStillPrunesOldBackups(t *testing.T) {
	journal(t)
	b, database := shopWithSQLite(t)
	bucket := withFakeBucket(t, b, Config{Backups: Backups{Apps: map[string]Schedule{"shop": {Every: "1d", Keep: "1d"}}}})
	for _, age := range []time.Duration{25 * time.Hour, 2 * day, 9 * day} {
		bucket.put(b, database, protocol.NewBackupID(time.Now().Add(-age)), []byte("x"))
	}
	backupAge(b, database, 25*time.Hour)
	if _, err := b.backupBefore(context.Background(), "shop", t.Logf); err != nil {
		t.Fatal(err)
	}
	b.backupIfDue(context.Background(), "shop", database)
	if len(bucket.objects) != 3 || len(bucket.deleted) != 1 {
		t.Fatalf("%d backups in the bucket, %d deleted, want 3 and 1", len(bucket.objects), len(bucket.deleted))
	}
}

func TestCloudGetsAtMostOneBackupAnHour(t *testing.T) {
	journal(t)
	b, database := shopWithSQLite(t)
	cloud := newFakeCloud(t)
	bucket := withFakeBucket(t, b, Config{Cloud: &cloud.config, Backups: Backups{Apps: map[string]Schedule{"shop": {Every: "15m"}}}})
	backupAge(b, database, 20*time.Minute)
	b.backupIfDue(context.Background(), "shop", database)
	if len(cloud.started) != 0 || len(bucket.objects) != 1 {
		t.Fatalf("20 minutes after the last: cloud %d, bucket %d, want 0 and 1", len(cloud.started), len(bucket.objects))
	}

	b.configure(Config{Name: "prod", Cloud: &cloud.config, Backups: Backups{Apps: map[string]Schedule{"shop": {Every: "15m"}}}})
	cloud.tooSoon = true
	changeBackupState(b, database, func(s *state) { s.LastBackup, s.CloudTried = time.Now().Add(-40*time.Minute), time.Time{} })
	b.backupIfDue(context.Background(), "shop", database)
	changeBackupState(b, database, func(s *state) {
		if s.BackupError != "" {
			t.Errorf("asked moin cloud 40 minutes after the last backup: %s", s.BackupError)
		}
	})
	backupAge(b, database, 90*time.Minute)
	if open := backupProblems(t, b, database); len(open) != 0 {
		t.Fatalf("a cloud-only server with 15m has problems: %v", open)
	}
	cloud.tooSoon = false
	backupAge(b, database, time.Hour)
	b.backupIfDue(context.Background(), "shop", database)
	if len(cloud.started) != 1 {
		t.Fatalf("an hour after the last: %d backups, want 1", len(cloud.started))
	}
	backupAge(b, database, 3*time.Hour)
	if open := backupProblems(t, b, database); !open["backup/shop/"+database.Path] {
		t.Fatalf("no problem when the cloud backups are 3 hours old: %v", open)
	}
}

func TestBackupsOffClosesEveryBackupProblem(t *testing.T) {
	journal(t)
	b, database := shopWithSQLite(t)
	config := Config{Name: "prod", Bucket: &Bucket{Bucket: "b"}, Cloud: &Cloud{}}
	b.configure(config)
	long := time.Now().Add(-80 * time.Hour)
	changeBackupState(b, database, func(s *state) {
		s.LastBackup, s.BackupError, s.FailingSince = long, "disk full", long
		s.CheckedAt, s.CheckError = long, "did not restore"
		s.CloudError, s.CloudFailingSince = "no answer", long
	})
	if open := backupProblems(t, b, database); len(open) != 4 {
		t.Fatalf("problems with backups on: %v, want 4", open)
	}
	config.Backups = Backups{Apps: map[string]Schedule{"shop": {Off: true}}}
	b.configure(config)
	if open := backupProblems(t, b, database); len(open) != 0 {
		t.Fatalf("problems with backups off: %v", open)
	}
}

func TestBackupsOffHidesDatabasesMoinCannotBackUp(t *testing.T) {
	b, _ := shopWithSQLite(t)
	writeDeploy(t, b.apps.deployDir("shop", 1), deployJSON{Detected: protocol.Detected{NoBackup: []protocol.Database{{Path: "mysql:db", Kind: protocol.DatabaseMySQL}}}})
	b.configure(Config{Name: "prod"})
	if list := b.cannotBackUp("shop"); len(list) != 1 || list[0].Error != noBackupText {
		t.Fatalf("backups on: %+v", list)
	}
	off := Config{Name: "prod", Backups: Backups{Apps: map[string]Schedule{"shop": {Off: true}}}}
	b.configure(off)
	list := b.cannotBackUp("shop")
	if len(list) != 1 || list[0].Error != "" {
		t.Fatalf("backups off: %+v", list)
	}
	if needs := backupNeeds(off, map[string][]protocol.DatabaseBackup{"shop": list}); len(needs) != 0 {
		t.Fatalf("needs with backups off: %+v", needs)
	}
	if needs := backupNeeds(Config{Name: "prod"}, map[string][]protocol.DatabaseBackup{"shop": list}); len(needs) != 1 {
		t.Fatalf("needs with backups on: %+v", needs)
	}
}

func TestDeployBacksUpFirstOnlyWhenItsManifestWantsBackups(t *testing.T) {
	journal(t)
	b, _ := shopWithSQLite(t)
	bucket := withFakeBucket(t, b, Config{})
	on, off := Config{}, Config{Backups: Backups{Apps: map[string]Schedule{"shop": {Off: true}}}}
	for _, test := range []struct {
		name     string
		server   Config
		manifest *preparedManifest
		want     int
	}{
		{"rollback with backups off", off, nil, 0},
		{"deploy that turns backups off", on, &preparedManifest{schedule: Schedule{Off: true}}, 0},
		{"deploy that turns backups on", off, &preparedManifest{}, 1},
		{"deploy with backups on", on, &preparedManifest{}, 1},
	} {
		clear(bucket.objects)
		d := &deployRun{start: protocol.DeployStart{App: "shop", Number: 2}, server: test.server, manifest: test.manifest, logf: t.Logf, record: &recorder{}}
		if err := b.apps.backupDataBefore(context.Background(), b, d); err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		if len(bucket.objects) != test.want {
			t.Errorf("%s: %d backups, want %d", test.name, len(bucket.objects), test.want)
		}
	}
}

func TestStoppedAppRaisesNoBackupProblem(t *testing.T) {
	journal(t)
	b, database := shopWithPostgres(t)
	withFakeBucket(t, b, Config{})
	ctx := context.Background()
	long := time.Now().Add(-80 * time.Hour)
	b.backupIfDue(ctx, "shop", database)
	changeBackupState(b, database, func(s *state) { s.FailingSince = long })
	if open := backupProblems(t, b, database); !open["backup/shop/"+database.Path] {
		t.Fatalf("no problem while the database of a running app is down: %v", open)
	}
	if _, err := b.backupBefore(ctx, "shop", t.Logf); err == nil {
		t.Fatal("a running app without its database passed the backup before a deploy")
	}

	stopShop(t, b)
	changeBackupState(b, database, func(s *state) { *s = state{LastBackup: long} })
	b.backupIfDue(ctx, "shop", database)
	changeBackupState(b, database, func(s *state) {
		if s.BackupError != "" {
			t.Errorf("a stopped app tried a backup: %s", s.BackupError)
		}
		s.BackupError, s.FailingSince = "not running", long
	})
	if open := backupProblems(t, b, database); len(open) != 0 {
		t.Fatalf("problems of a stopped app: %v", open)
	}
	var log strings.Builder
	ids, err := b.backupBefore(ctx, "shop", func(text string, _ ...any) { log.WriteString(text) })
	if err != nil || len(ids) != 0 || !strings.Contains(log.String(), "is stopped") {
		t.Fatalf("the deploy of a stopped app: %v, %v, log %q", ids, err, log.String())
	}
}

func TestStoppedAppStillBacksUpSQLite(t *testing.T) {
	journal(t)
	b, database := shopWithSQLite(t)
	bucket := withFakeBucket(t, b, Config{})
	stopShop(t, b)
	b.backupIfDue(context.Background(), "shop", database)
	if len(bucket.objects) != 1 {
		t.Fatalf("%d backups of a stopped app with SQLite, want 1", len(bucket.objects))
	}
}

func TestLockedOldBackupsDoNotFailANewBackup(t *testing.T) {
	log := journal(t)
	b, database := shopWithSQLite(t)
	bucket := withFakeBucket(t, b, Config{Backups: Backups{Apps: map[string]Schedule{"shop": {Keep: "1d"}}}})
	for days := range 5 {
		bucket.put(b, database, protocol.NewBackupID(time.Now().Add(-time.Duration(days+2)*day)), []byte("x"))
	}
	bucket.locked = true
	b.backupIfDue(context.Background(), "shop", database)
	changeBackupState(b, database, func(s *state) {
		if s.BackupError != "" || s.LastBackup.IsZero() {
			t.Errorf("a backup that is in the bucket counts as failed: %+v", s)
		}
	})
	if len(bucket.objects) != 6 || !strings.Contains(log.String(), "prune old backups failed") {
		t.Fatalf("%d backups, log %s", len(bucket.objects), log)
	}
	if err := os.Remove(filepath.Join(database.HostFolder, filepath.Base(database.HostPath))); err != nil {
		t.Fatal(err)
	}
	clear(bucket.objects)
	backupAge(b, database, 2*day)
	b.backupIfDue(context.Background(), "shop", database)
	changeBackupState(b, database, func(s *state) {
		if s.BackupError == "" {
			t.Error("a backup that failed counts as done")
		}
	})
}

func TestStoppedAppRaisesNoCheckProblemAndGetsTimeAfterItsStart(t *testing.T) {
	journal(t)
	b, database := shopWithPostgres(t)
	withFakeBucket(t, b, Config{})
	ctx := context.Background()
	long := time.Now().Add(-80 * time.Hour)
	stopShop(t, b)
	changeBackupState(b, database, func(s *state) {
		*s = state{LastBackup: long, CheckedAt: long, CheckError: "not running", BackupError: "not running", FailingSince: long}
	})
	b.backupIfDue(ctx, "shop", database)
	b.checkIfDue(ctx, "shop", database)
	if open := backupProblems(t, b, database); len(open) != 0 {
		t.Fatalf("problems of a stopped app: %v", open)
	}
	if err := b.apps.change("shop", func(state *App) error { state.Stopped = false; return nil }); err != nil {
		t.Fatal(err)
	}
	if open := backupProblems(t, b, database); len(open) != 0 {
		t.Fatalf("problems right after the start: %v", open)
	}
	if !b.isBackupDue("shop", database, time.Hour) {
		t.Fatal("the first backup after the start waits")
	}
	changeBackupState(b, database, func(s *state) { s.pausedAt = time.Now().Add(-failGrace) })
	if open := backupProblems(t, b, database); len(open) == 0 {
		t.Fatal("an app without a backup long after its start raises no problem")
	}
}

func TestBackupsOffRunsNoRestoreCheck(t *testing.T) {
	journal(t)
	b, database := shopWithSQLite(t)
	bucket := withFakeBucket(t, b, Config{})
	ctx := context.Background()
	b.backupIfDue(ctx, "shop", database)
	if len(bucket.objects) != 1 {
		t.Fatalf("%d backups, want 1", len(bucket.objects))
	}
	withFakeBucket(t, b, Config{Backups: Backups{Apps: map[string]Schedule{"shop": {Off: true}}}})
	changeBackupState(b, database, func(s *state) { s.CheckedAt = time.Time{} })
	b.checkIfDue(ctx, "shop", database)
	changeBackupState(b, database, func(s *state) {
		if !s.CheckedAt.IsZero() {
			t.Error("an app with backups: off ran a restore check")
		}
	})
}

func TestEndedCloudPlanSaysWhyThereIsNoBackup(t *testing.T) {
	journal(t)
	b, database := shopWithSQLite(t)
	cloud := newFakeCloud(t)
	b.load = func() (Config, error) { return Config{Name: "prod-1", Cloud: &cloud.config}, nil }
	b.configure(Config{Name: "prod-1", Cloud: &cloud.config})
	ctx := t.Context()
	b.backupIfDue(ctx, "shop", database)
	if status := b.status(ctx, "shop", database, false); status.Error != "" || status.BackedUpAt == nil {
		t.Fatalf("status with a plan = %+v, want a backup and no error", status)
	}
	backupAge(b, database, 2*time.Hour)
	cloud.taking = false
	b.backupIfDue(ctx, "shop", database)
	if status := b.status(ctx, "shop", database, false); status.Error != refusedByCloud("prod-1") {
		t.Fatalf("status without a plan = %q, want the reason", status.Error)
	}
	cloud.taking = true
	backupAge(b, database, 2*time.Hour)
	b.backupIfDue(ctx, "shop", database)
	if status := b.status(ctx, "shop", database, false); status.Error != "" {
		t.Fatalf("status after paying = %q, want no error", status.Error)
	}
}

package cli

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"filippo.io/age"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/docsurl"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
	"golang.org/x/term"
)

var backupThing = Thing{Name: "backup", Does: "Encrypted database and file backups, tested daily", Actions: []Action{
	{Reads: true, Does: "Show backup storage, schedule, backups, and daily test results", Flags: []Flag{
		{"from", "<server>", "view backups made by another server (for example, one that is gone)"},
		flagApp, flagServer, flagJSON,
	}, Run: backups},
	{Name: "add", Needs: []string{"app", "server"}, Does: "Take a backup right now", Flags: []Flag{flagApp, flagServer, flagJSON}, Run: backupsAdd},
	{Name: "restore", Needs: []string{"app", "server"}, Confirm: "type", Does: "Restore a database or files backup (can be undone)", Flags: []Flag{
		{"to", "<backup>", "backup ID, UTC timestamp, or undo ID (see `" + build.Name + " backup`)"},
		{"db", "<name>", "database name, when the app has more than one"},
		{"from", "<server>", "restore a backup made by another server (for example, one that is gone)"},
		flagKeyFile, flagApp, flagServer, flagYes, flagJSON,
	}, Run: backupsRestore},
	{Name: "download", Reads: true, Needs: []string{"app", "server"}, Does: "Download and decrypt a backup to a local file", Flags: []Flag{
		{"backup", "<backup>", "backup ID (see `" + build.Name + " backup`)"},
		{"db", "<name>", "database name, when the app has more than one"},
		{"out", "<file|->", "output file path, or - for stdout (defaults to <app>-<backup>.<ext>, or <app>-<db>-<backup>.<ext>)"},
		flagKeyFile, flagApp, flagServer,
	}, Run: backupsDownload},
	{Name: "set", Does: "Set backup schedule (--every/--keep), S3 bucket (--bucket), or backup key (--new-key)", Flags: []Flag{
		{"every", "<1h>", "how often to back up this app, like 15m, 1h, or 1d"},
		{"keep", "<7d>", "how long to keep each backup, like 7d or 30d"},
		{"bucket", "<name>", "S3 bucket name (secret key is asked or read from stdin)"},
		{"endpoint", "<url>", "S3 endpoint URL, like https://s3.example.com (omit for AWS)"},
		{"region", "<region>", "S3 region (default us-east-1)"},
		{"path", "<folder>", "folder prefix inside the bucket for " + build.Name},
		{"access-key", "<key>", "S3 access key ID"},
		{"new-key", "", "generate a new backup key (shown once in a terminal)"},
		{"public-key", "<age1pq1…>", "use the public half of an existing backup key instead of generating one"},
		flagApp, flagServer, flagYes,
	}, Run: backupsSet},
	{Name: "files", Args: "<on|off>", Asks: []Ask{{"Back up app files and volumes? (on or off)", "on"}}, Needs: []string{"app", "server"}, Does: "Turn encrypted app file and volume backups on or off", Flags: []Flag{flagApp, flagServer}, Run: backupsFiles},
	{Name: "confirm", Needs: []string{"server"}, Does: "Verify you have saved your backup key", Flags: []Flag{flagKeyFile, flagServer}, Run: backupsConfirm},
}}

func sendJSON(ctx context.Context, server string, value any, args ...string) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = sshOutput(ctx, server, onServerLine(args...), bytes.NewReader(body))
	return err
}

const shownBackups = 10

func backups(ctx context.Context, c *Call) error {
	from := c.Flag("from")
	if from != "" {
		if _, err := needApp(ctx, c); err != nil {
			return err
		}
	}
	return printBackups(ctx, c, from, c.Stdout)
}

func backupsSet(ctx context.Context, c *Call) error {
	stdin, stdout := c.Stdin, c.Stdout
	set := daemon.Schedule{Every: c.Flag("every"), Keep: c.Flag("keep")}
	bucket := daemon.Bucket{Bucket: c.Flag("bucket"), Endpoint: c.Flag("endpoint"), Region: c.Flag("region"), Path: c.Flag("path"), AccessKey: c.Flag("access-key")}
	newKey := c.On("new-key")
	public := c.Flag("public-key")
	schedule, setsBucket, setsKey := set != (daemon.Schedule{}), bucket != (daemon.Bucket{}), newKey || public != ""
	switch {
	case schedule && (setsBucket || setsKey), setsBucket && newKey, newKey && public != "":
		return fmt.Errorf("%s backup set changes one thing at a time: an app's schedule, the bucket or the backup key. Only --public-key may come with --bucket. Type them one after the other", build.Name)
	case c.App() != "" && (setsBucket || setsKey):
		return fmt.Errorf("the bucket and the backup key are the server's, not an app's. Leave --app out: `%s backup set --server %s …`", build.Name, cmp.Or(c.Server(), "<server>"))
	case schedule || c.App() != "":
		return setSchedule(ctx, c, set, stdout)
	}
	server, err := needServer(ctx, c)
	if err != nil {
		return err
	}
	switch {
	case setsBucket:
		return setBucket(ctx, c, server, bucket, public, stdin, stdout)
	case setsKey:
		return setBackupKey(ctx, c, server, public, stdin, stdout)
	}
	return fmt.Errorf("%s backup set needs what to set. An app's schedule: `%s backup set --app <app> --server %s --every <1h> --keep <7d>`. The bucket: `%s backup set --server %s --bucket <name>`. Your backup key: `%s backup set --server %s --new-key`", build.Name, build.Name, server, build.Name, server, build.Name, server)
}

func setSchedule(ctx context.Context, c *Call, set daemon.Schedule, stdout io.Writer) error {
	app, err := needApp(ctx, c)
	if err != nil {
		return err
	}
	if set == (daemon.Schedule{}) {
		return fmt.Errorf("%s backup set needs --every or --keep, or both. Type: `%s`", build.Name, c.lineWith(app, c.Server(), "every", "keep"))
	}
	return onApp(ctx, c, app, func(server string) error {
		schedule, err := backupSchedule(ctx, server, app, set)
		if err != nil {
			return err
		}
		done(stdout, "%s: a backup every %s, each kept %s. It counts within a minute", app, schedule.Every, schedule.Keep)
		return nil
	})
}

func backupsFiles(ctx context.Context, c *Call) error {
	if len(c.Args) != 1 || (c.Args[0] != "on" && c.Args[0] != "off") {
		return c.wrong()
	}
	want := c.Args[0]
	app := c.App()
	return onApp(ctx, c, app, func(server string) error {
		var schedule daemon.BackupSchedule
		if err := sshJSON(ctx, server, []string{"schedule", "--files", want, app}, nil, &schedule); err != nil {
			return err
		}
		if schedule.Files {
			done(c.Stdout, "%s: app files and volumes are backed up every %s, each kept %s. It counts within a minute", app, schedule.Every, schedule.Keep)
			return nil
		}
		done(c.Stdout, "%s: app files and volumes are no longer backed up", app)
		return nil
	})
}

func restoreLine(app, server, from, to string) string {
	line := build.Name + " backup restore --app " + app + " --server " + server
	if from != "" {
		line += " --from " + from
	}
	return line + " --to " + to
}

type appBackup struct {
	Server    string                `json:"server"`
	App       string                `json:"app"`
	Schedule  daemon.BackupSchedule `json:"schedule"`
	Databases []databaseBackups     `json:"databases"`
}

func loadAppBackups(ctx context.Context, server, app, from string) (appBackup, error) {
	backup := appBackup{Server: server, App: app}
	var err error
	if backup.Schedule, err = backupSchedule(ctx, server, app, daemon.Schedule{}); err != nil {
		printError(os.Stderr, fmt.Errorf("%s on %s: %w", app, server, err))
	}
	backup.Databases, err = listBackups(ctx, server, app, from, os.Stderr)
	return backup, err
}

func printAppBackups(stdout io.Writer, backup appBackup) {
	filesState := "off"
	if backup.Schedule.Files {
		filesState = "on"
	}
	if len(backup.Databases) == 0 {
		if backup.Schedule.Files {
			fmt.Fprintln(stdout, backup.App+" has no database or app files volume "+build.Name+" can back up yet. App files and volumes: on.")
			return
		}
		fmt.Fprintln(stdout, backup.App+" has no database "+build.Name+" can back up: no SQLite file on a volume, no Postgres, MySQL, MariaDB, MongoDB or ClickHouse service. App files and volumes: off.")
		return
	}
	if backup.Schedule.Every != "" {
		fmt.Fprintln(stdout, "A backup every "+backup.Schedule.Every+", each kept "+backup.Schedule.Keep+". App files and volumes: "+filesState+".")
		fmt.Fprintln(stdout)
	}
	for _, database := range backup.Databases {
		printBackup(stdout, database, time.Now())
	}
}

func printBackups(ctx context.Context, c *Call, from string, stdout io.Writer) error {
	all := []appBackup{}
	var servers []string
	if server := c.Server(); server != "" {
		servers = append(servers, server)
	}
	err := eachApp(ctx, c, func(server, app string) error {
		backup, err := loadAppBackups(ctx, server, app, from)
		if err != nil {
			return err
		}
		all = append(all, backup)
		if !slices.Contains(servers, server) {
			servers = append(servers, server)
		}
		return nil
	})
	if err != nil {
		return err
	}
	tops := loadAllServerBackups(ctx, servers)
	if len(servers) > 0 && len(tops) == 0 && len(all) == 0 {
		return errReported
	}
	if c.JSON() {
		return printJSON(stdout, struct {
			Servers []serverBackups `json:"servers"`
			Apps    []appBackup     `json:"apps"`
		}{tops, all})
	}
	for _, each := range tops {
		printServerBackups(stdout, each)
		fmt.Fprintln(stdout)
	}
	if len(all) == 0 {
		fmt.Fprintln(stdout, noApps(c, "backups"))
		hint(stdout, "Deploy one with", build.Name+" app deploy --app <app> --server <server>")
		return nil
	}
	for _, backup := range all {
		fmt.Fprintln(stdout, terminal.Heading(backup.App, " on "+backup.Server))
		printAppBackups(stdout, backup)
		fmt.Fprintln(stdout)
	}
	if len(all) > 1 {
		hint(stdout, "One app, and how to go back:", build.Name+" backup --app <app> --server <server>")
		return nil
	}
	backup := all[0]
	if slices.ContainsFunc(backup.Databases, func(database databaseBackups) bool { return len(database.Backups) > 0 }) {
		hint(stdout, "Go back to one with", restoreLine(backup.App, backup.Server, from, "<backup>"))
	}
	return nil
}

func loadAllServerBackups(ctx context.Context, servers []string) []serverBackups {
	tops := []serverBackups{}
	for _, server := range servers {
		each, err := loadServerBackups(ctx, server)
		if err != nil {
			printError(os.Stderr, fmt.Errorf("%s: %w", server, err))
			continue
		}
		tops = append(tops, each)
	}
	return tops
}

func backupSchedule(ctx context.Context, server, app string, set daemon.Schedule) (daemon.BackupSchedule, error) {
	var schedule daemon.BackupSchedule
	err := sshJSON(ctx, server, []string{"schedule", "--every", set.Every, "--keep", set.Keep, app}, nil, &schedule)
	return schedule, err
}

func backupsFrom(ctx context.Context, server, app, from string, stderr io.Writer) ([]protocol.DatabaseBackup, error) {
	var databases []protocol.DatabaseBackup
	err := sshAnswer(ctx, server, []string{"backups", app, "--from", from}, nil, stderr, &databases)
	return databases, err
}

func printBackup(stdout io.Writer, database databaseBackups, now time.Time) {
	fmt.Fprintln(stdout, terminal.Heading(database.Database, ""))
	if database.Error != "" {
		fmt.Fprintln(stdout, "  "+terminal.Failed(commands(stdout, database.Error)))
	}
	fmt.Fprintln(stdout, "  "+checkLine(database.DatabaseBackup, now))
	if database.CloudError != "" {
		fmt.Fprintln(stdout, "  "+terminal.Failed(cloudName+" did not take the last backup: "+database.CloudError))
	}
	if rows := backupRows(stdout, database, now); len(rows) > 0 {
		fmt.Fprintln(stdout)
		table(stdout, []string{"BACKUP", "WHERE", "TAKEN", "SIZE", ""}, rows)
	}
	if checks := backupCheckRows(stdout, database.Checks, now); len(checks) > 0 {
		fmt.Fprintln(stdout)
		table(stdout, []string{"CHECKED", "BACKUP", "RESULT"}, checks)
	}
	fmt.Fprintln(stdout)
}

func backupRows(stdout io.Writer, database databaseBackups, now time.Time) [][]string {
	var rows [][]string
	for index, backup := range database.Backups {
		if index == shownBackups {
			rows = append(rows, []string{terminal.Muted.Render(fmt.Sprintf("and %d older, see --json", len(database.Backups)-shownBackups)), "", "", "", ""})
			break
		}
		note := ""
		if backup.ID == database.CheckedBackup && database.CheckError == "" {
			note = badge(stdout, terminal.Badge(terminal.StatusOK, "checked"), "checked")
		}
		rows = append(rows, []string{backup.ID, backup.Where, human.Ago(backup.At, now), human.Size(float64(backup.Size)), note})
	}
	for _, undo := range database.Undos {
		rows = append(rows, []string{"undo-" + undo.ID, "server", human.Ago(undo.At, now), "", terminal.Muted.Render("before a restore")})
	}
	return rows
}

func backupCheckRows(stdout io.Writer, checks []protocol.Check, now time.Time) [][]string {
	rows := make([][]string, 0, len(checks))
	for _, c := range checks {
		result := badge(stdout, terminal.Badge(terminal.StatusOK, "restored"), "restored")
		if c.Error != "" {
			result = badge(stdout, terminal.Badge(terminal.StatusFailed, c.Error), c.Error)
		}
		rows = append(rows, []string{human.Ago(c.At, now), c.Backup, result})
	}
	return rows
}

func checkLine(database protocol.DatabaseBackup, now time.Time) string {
	switch {
	case database.CheckedAt == nil:
		return terminal.Muted.Render("No check yet. Once a day the newest backup is restored and read.")
	case database.CheckError != "" && database.CheckedBackup != "":
		return terminal.Failed("Checked " + human.Ago(*database.CheckedAt, now) + ": " + database.CheckError + ". The last backup that restored fine: " + database.CheckedBackup)
	case database.CheckError != "":
		return terminal.Failed("Checked " + human.Ago(*database.CheckedAt, now) + ": " + database.CheckError + ". No backup restored fine yet")
	}
	return terminal.Done("Checked " + human.Ago(*database.CheckedAt, now) + ". It restored and read fine.")
}

func backupsAdd(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	app := c.App()
	return onApp(ctx, c, app, func(server string) error {
		var backedUp []daemon.BackedUp
		if err := sshAnswer(ctx, server, []string{"backup", app}, nil, os.Stderr, &backedUp); err != nil {
			return err
		}
		if c.JSON() {
			return printJSON(stdout, backedUp)
		}
		for _, backup := range backedUp {
			done(stdout, "Backed up %s of %s: %s", backup.Database, app, backup.Backup)
		}
		return nil
	})
}

func askBackupKey(ctx context.Context, stdin io.Reader, question string) (*age.HybridIdentity, error) {
	secret, err := readSecret(ctx, stdin, question)
	if err != nil {
		return nil, err
	}
	key, err := age.ParseHybridIdentity(secret)
	if err != nil {
		return nil, errors.New("that is not a backup key: one starts with AGE-SECRET-KEY-PQ-1")
	}
	return key, nil
}

type serverBackups struct {
	Server string `json:"server"`
	daemon.BucketCheck
	BackupKey *daemon.BackupKey `json:"backup_key"`
}

func loadServerBackups(ctx context.Context, server string) (serverBackups, error) {
	each := serverBackups{Server: server}
	if err := sshJSON(ctx, server, []string{"bucket", "check"}, nil, &each.BucketCheck); err != nil {
		return each, err
	}
	var err error
	each.BackupKey, err = backupKey(ctx, server)
	return each, err
}

func printServerBackups(stdout io.Writer, each serverBackups) {
	server, key := each.Server, each.BackupKey
	fmt.Fprintln(stdout, terminal.Heading(server, ""))
	printBackupsGo(stdout, server, each.BucketCheck)
	if each.Bucket == nil && !each.Cloud {
		return
	}
	switch {
	case key == nil:
		fmt.Fprintln(stdout, terminal.Failed("No backup key of yours: when "+server+" is gone, nobody can read its backups."))
		hint(stdout, "Make one with", build.Name+" backup set --server "+server+" --new-key")
	case !key.Confirmed:
		fmt.Fprintln(stdout, terminal.Warn("You did not confirm your backup key yet: "+shortKey(key.Public)))
		hint(stdout, "Confirm it with", build.Name+" backup confirm --server "+server)
	default:
		fmt.Fprintln(stdout, terminal.Done("New backups are encrypted for your backup key, which you confirmed: "+shortKey(key.Public)))
	}
}

func shortKey(public string) string {
	if len(public) <= 35 {
		return public
	}
	return public[:20] + "…" + public[len(public)-12:]
}

func printBackupsGo(stdout io.Writer, server string, check daemon.BucketCheck) {
	if check.Bucket == nil && !check.Cloud {
		fmt.Fprintln(stdout, server+" has no bucket yet, and "+cloudName+" does not keep its backups. Nothing is backed up.")
		hint(stdout, "Set one with", build.Name+" backup set --server "+server+" --bucket <name>")
		hint(stdout, "Or let "+cloudName+" keep them:", build.Name+" cloud connect --server "+server)
		return
	}
	if bucket := check.Bucket; bucket != nil {
		table(stdout, []string{"BUCKET", "ENDPOINT", "REGION", "PATH", "ACCESS KEY"}, [][]string{{bucket.Bucket, bucket.Endpoint, bucket.Region, bucket.Path, bucket.AccessKey}})
		if check.Error != "" {
			fmt.Fprintln(stdout, terminal.Failed(server+" could not write to the bucket just now: "+check.Error))
		} else {
			printLock(stdout, bucket.Locked)
		}
	}
	switch {
	case check.Bucket == nil:
		fmt.Fprintln(stdout, "The backups of "+server+" go to "+cloudName+". It has no bucket of its own.")
	case check.Cloud:
		fmt.Fprintln(stdout, "The backups also go to "+cloudName+".")
	}
	if check.Checked != nil {
		fmt.Fprintln(stdout, terminal.Done("The daily check last restored a backup of every database "+human.Ago(*check.Checked, time.Now())+"."))
	}
}

func backupKey(ctx context.Context, server string) (*daemon.BackupKey, error) {
	var key *daemon.BackupKey
	err := sshJSON(ctx, server, []string{"bucket", "key"}, nil, &key)
	return key, err
}

func setBackupKey(ctx context.Context, c *Call, server, public string, stdin io.Reader, stdout io.Writer) error {
	if public == "" && !shows(ctx, stdin, stdout) {
		return fmt.Errorf("a new backup key is shown only on a terminal. Or give one you have: `%s backup set --server %s --public-key <age1pq1…>`", build.Name, server)
	}
	if err := checkPublicKey(server, public); err != nil {
		return err
	}
	has, err := backupKey(ctx, server)
	if err != nil {
		return err
	}
	if has != nil {
		if err := confirm(ctx, c.Yes(), replaceKey(server)); err != nil {
			return err
		}
	}
	return newBackupKey(ctx, server, public, stdin, stdout)
}

func checkPublicKey(server, public string) error {
	if _, err := age.ParseHybridRecipient(public); public != "" && err != nil {
		return fmt.Errorf("--public-key is not the public half of a post-quantum backup key, which starts with age1pq1. Make one with `%s backup set --server %s --new-key`, or with `age-keygen -pq`", build.Name, server)
	}
	return nil
}

func replaceKey(server string) string {
	return server + " has a backup key of yours. Take another from now on? The backups made so far only open with the old one."
}

func shows(ctx context.Context, stdin io.Reader, stdout io.Writer) bool {
	on, _ := onTerminal(ctx)
	file, ok := raw(stdout).(*os.File)
	return on.wire != nil || (isTerminal(stdin) && ok && term.IsTerminal(int(file.Fd())))
}

func newBackupKey(ctx context.Context, server, public string, stdin io.Reader, stdout io.Writer) error {
	if public == "" {
		var err error
		if public, err = makeBackupKey(server, stdout); err != nil {
			return err
		}
	}
	if err := sendJSON(ctx, server, daemon.BackupKey{Public: public}, "bucket", "key", "set"); err != nil {
		return err
	}
	if _, ok := onTerminal(ctx); !ok {
		hint(stdout, "Confirm that you have it with", build.Name+" backup confirm --server "+server)
		return nil
	}
	return confirmBackupKey(ctx, server, "", stdin, stdout)
}

func makeBackupKey(server string, stdout io.Writer) (string, error) {
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		return "", err
	}
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, terminal.Bold.Render("Your backup key for "+server+". It is shown once."))
	fmt.Fprintln(stdout, "Every backup is encrypted before it leaves the server. When the server is gone,")
	fmt.Fprintln(stdout, "only this key reads the backups. Keep it in your password manager.")
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, "  "+key.String())
	fmt.Fprintln(stdout)
	return key.Recipient().String(), nil
}

func backupsConfirm(ctx context.Context, c *Call) error {
	server := c.Server()
	return confirmBackupKey(ctx, server, c.Flag("key-file"), c.Stdin, c.Stdout)
}

func confirmBackupKey(ctx context.Context, server, keyFile string, stdin io.Reader, stdout io.Writer) error {
	has, err := backupKey(ctx, server)
	if err != nil {
		return err
	}
	if has == nil {
		return fmt.Errorf("%s has no backup key of yours yet: make one with `%s backup set --server %s --new-key`", server, build.Name, server)
	}
	var key *age.HybridIdentity
	if keyFile == "" {
		key, err = askBackupKey(ctx, stdin, "Paste your backup key, to confirm that you have it:")
	} else {
		key, err = yourKey(ctx, keyFile, stdin)
	}
	if err != nil {
		return err
	}
	if key.Recipient().String() != has.Public {
		return fmt.Errorf("this is not the backup key of %s. Its public half is %s", server, shortKey(has.Public))
	}
	var backup *daemon.KeyBackup
	if err := sshJSON(ctx, server, []string{"bucket", "key", "backup"}, nil, &backup); err != nil {
		return err
	}
	if backup != nil {
		if err := fetchAndOpen(ctx, server, *backup, key); err != nil {
			return fmt.Errorf("your key did not open the backup of %s: %w", backup.Database, err)
		}
	}
	if err := sendJSON(ctx, server, daemon.BackupKey{Public: has.Public}, "bucket", "key", "confirm"); err != nil {
		return err
	}
	if backup == nil {
		done(stdout, "This is the backup key of %s. It has no database to back up yet", server)
		return nil
	}
	done(stdout, "Your key opens backups of %s made with it", server)
	return nil
}

func fetchAndOpen(ctx context.Context, server string, backup daemon.KeyBackup, key age.Identity) error {
	runCtx, cancel := context.WithCancel(ctx)
	reader, writer := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		line := onServerLine("bucket", "key", "send", backup.App, "--db", backup.Database, "--backup", backup.Backup)
		writer.CloseWithError(sshRun(runCtx, server, line, nil, writer, os.Stderr))
	}()
	err := openBackup(reader, backup.Kind, key)
	reader.Close()
	cancel()
	<-done
	return err
}

const (
	sqliteStart   = "SQLite format 3\x00"
	postgresStart = "PGDMP"
)

var backupStarts = map[string][]string{
	"":                          {sqliteStart},
	protocol.DatabasePostgres:   {postgresStart},
	protocol.DatabaseMySQL:      {"-- ", "/*"},
	protocol.DatabaseMongo:      {"\x6d\xe2\x99\x81"},
	protocol.DatabaseClickHouse: {"PK\x03\x04"},
}

var notGzipped = []string{protocol.DatabasePostgres, protocol.DatabaseClickHouse}

func openBackup(encrypted io.Reader, kind string, key age.Identity) error {
	plain, err := daemon.DecryptBackup(encrypted, key)
	if err != nil {
		return err
	}
	if !slices.Contains(notGzipped, kind) {
		if plain, err = gzip.NewReader(plain); err != nil {
			return fmt.Errorf("what it holds is not a database: %w", err)
		}
	}
	if kind == protocol.DatabaseFiles {
		return openFilesBackup(plain)
	}
	first := make([]byte, 16)
	read, err := io.ReadFull(plain, first)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("it ends before a database starts: %w", err)
	}
	starts := func(start string) bool { return strings.HasPrefix(string(first[:read]), start) }
	if !slices.ContainsFunc(backupStarts[kind], starts) {
		return errors.New("what it holds is not a database")
	}
	_, err = io.Copy(io.Discard, plain)
	return err
}

func openFilesBackup(plain io.Reader) error {
	tr := tar.NewReader(plain)
	entries := 0
	for {
		_, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("what it holds is not a files backup: %w", err)
		}
		entries++
		if _, err := io.Copy(io.Discard, tr); err != nil {
			return fmt.Errorf("what it holds is not a files backup: %w", err)
		}
	}
	if entries == 0 {
		return errors.New("what it holds is not a files backup")
	}
	_, err := io.Copy(io.Discard, plain)
	return err
}

func onServerBucketKey(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	verb := ""
	if len(args) > 0 {
		verb = args[0]
	}
	switch verb {
	case "":
		key, err := daemon.BackupKeyOnServer()
		return respond(stdout, key, err)
	case "set", "confirm":
		var key daemon.BackupKey
		if err := json.NewDecoder(io.LimitReader(stdin, 64<<10)).Decode(&key); err != nil {
			return fmt.Errorf("read the key: %w", err)
		}
		if verb == "confirm" {
			return daemon.ConfirmBackupKeyOnServer(key.Public)
		}
		return daemon.SetBackupKeyOnServer(key.Public)
	case "backup":
		backup, err := daemon.KeyBackupOnServer(ctx, daemon.StateDir(), os.Stderr)
		return respond(stdout, backup, err)
	case "send":
		flags := newOnServerFlags("on-server bucket key send", "on-server bucket key send <app> --db <name> [--backup <id>]")
		database := flags.String("db", "", "the database")
		backup := flags.String("backup", "", "the backup")
		app, err := onServerApp(flags, args[1:])
		if err != nil {
			return err
		}
		return daemon.SendBackupOnServer(ctx, daemon.StateDir(), daemon.KeyBackup{App: app, Database: *database, Backup: *backup}, stdout)
	}
	return usageError("usage: on-server bucket key [set|confirm|backup|send]")
}

func currentBucket(ctx context.Context, server string) (*daemon.Bucket, error) {
	var existing *daemon.Bucket
	err := sshJSON(ctx, server, []string{"bucket"}, nil, &existing)
	return existing, err
}

func keepBucketSettings(c *Call, bucket, existing *daemon.Bucket) bool {
	if existing == nil || bucket.Bucket == "" || existing.Bucket != bucket.Bucket {
		return false
	}
	if !c.given("endpoint") && bucket.Endpoint == "" {
		bucket.Endpoint = existing.Endpoint
	}
	if !c.given("region") && bucket.Region == "" {
		bucket.Region = existing.Region
	}
	if !c.given("path") && bucket.Path == "" {
		bucket.Path = existing.Path
	}
	return true
}

func setBucket(ctx context.Context, c *Call, server string, bucket daemon.Bucket, public string, stdin io.Reader, stdout io.Writer) error {
	if err := checkPublicKey(server, public); err != nil {
		return err
	}
	has, err := backupKey(ctx, server)
	if err != nil {
		return err
	}
	if public != "" && has != nil {
		if err := confirm(ctx, c.Yes(), replaceKey(server)); err != nil {
			return err
		}
	}
	existing, err := currentBucket(ctx, server)
	if err != nil {
		return err
	}
	sameBucket := keepBucketSettings(c, &bucket, existing)
	if on, ok := onTerminal(ctx); ok {
		err = askBucket(ctx, on, &bucket, !sameBucket && !c.given("endpoint"))
	} else {
		bucket.SecretKey, err = readSecret(ctx, stdin, "")
	}
	if err != nil {
		return err
	}
	keepBucketSettings(c, &bucket, existing)
	if bucket.Bucket == "" || bucket.AccessKey == "" || bucket.SecretKey == "" {
		return errors.New("a bucket needs its name, an access key and a secret key: pass --bucket and --access-key, and pipe the secret key in")
	}
	body, err := json.Marshal(bucket)
	if err != nil {
		return err
	}
	var saved daemon.Bucket
	if err := sshJSON(ctx, server, []string{"bucket", "set"}, bytes.NewReader(body), &saved); err != nil {
		return err
	}
	done(stdout, "%s backs up to %s. The first backups come within a minute", server, bucket.Bucket)
	hint(stdout, "See them with", build.Name+" backup --server "+server)
	printLock(stdout, saved.Locked)
	if public != "" {
		return newBackupKey(ctx, server, public, stdin, stdout)
	}
	if has != nil {
		return nil
	}
	if !shows(ctx, stdin, stdout) {
		fmt.Fprintln(stdout, terminal.Warn("No backup key of yours yet: when "+server+" is gone, nobody can read its backups."))
		hint(stdout, "Make one on a terminal with", build.Name+" backup set --server "+server+" --new-key")
		hint(stdout, "Or give one you have:", build.Name+" backup set --server "+server+" --public-key <age1pq1…>")
		return nil
	}
	return newBackupKey(ctx, server, "", stdin, stdout)
}

func printLock(w io.Writer, locked bool) {
	if locked {
		fmt.Fprintln(w, terminal.Done("Locked: a hacked server can't delete your backups."))
		return
	}
	fmt.Fprintln(w, terminal.Warn("Not locked: a hacked server could delete your backups."))
	note(w, "Turn on a lock: "+docsurl.URL("lock-your-bucket"))
}

func askBucket(ctx context.Context, on tty, bucket *daemon.Bucket, askEndpoint bool) error {
	questions := []struct {
		value    *string
		question string
		ask      bool
	}{
		{&bucket.Endpoint, "Endpoint, like https://s3.example.com (empty for AWS):", askEndpoint},
		{&bucket.Bucket, "Bucket name:", true},
		{&bucket.AccessKey, "Access key:", true},
	}
	for _, q := range questions {
		if !q.ask || *q.value != "" {
			continue
		}
		answer, err := on.input(ctx, q.question, "")
		if err != nil {
			return err
		}
		*q.value = answer
	}
	secret, err := on.secret(ctx, "Secret key:")
	bucket.SecretKey = secret
	return err
}

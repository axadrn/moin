package cli

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"filippo.io/age"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
	"golang.org/x/term"
)

func sendJSON(ctx context.Context, server string, value any, args ...string) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = sshOutput(ctx, server, hereLine(args...), bytes.NewReader(body))
	return err
}

const shownCopies = 10

func backups(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) > 0 {
		switch args[0] {
		case "add":
			return backupsAdd(ctx, args[1:], stdout)
		case "download":
			return backupsDownload(ctx, args[1:], stdin, stdout)
		case "restore":
			return backupsRestore(ctx, args[1:], stdin, stdout)
		case "set":
			return backupsSet(ctx, args[1:], stdin, stdout)
		case "confirm":
			return backupsConfirm(ctx, args[1:], stdin, stdout)
		}
	}
	flags := newFlags("backups", "backups [--app <app>] [--server <server>] [--from <server>] [--json], or backups add|download|restore|set|confirm").withApp().withJSON()
	from := flags.String("from", "", flags.does("from"))
	if err := flags.parse(args); err != nil {
		return err
	}
	if *from != "" {
		if _, _, err := appFlags(ctx, flags, 0); err != nil {
			return err
		}
	}
	return printBackups(ctx, flags, *from, stdout)
}

func backupsSet(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("backups set", "backups set --app <app> --server <server> [--every <1h>] [--keep <7d>], or backups set --server <server> --bucket <name> [--endpoint <url>] [--region <region>] [--path <folder>] [--access-key <key>], or backups set --server <server> --new-key|--public-key <age1pq1…> [--yes]").withApp().withYes()
	var set daemon.Schedule
	flags.StringVar(&set.Every, "every", "", flags.does("every"))
	flags.StringVar(&set.Keep, "keep", "", flags.does("keep"))
	var bucket daemon.Bucket
	flags.StringVar(&bucket.Bucket, "bucket", "", flags.does("bucket"))
	flags.StringVar(&bucket.Endpoint, "endpoint", "", flags.does("endpoint"))
	flags.StringVar(&bucket.Region, "region", "", flags.does("region"))
	flags.StringVar(&bucket.Path, "path", "", flags.does("path"))
	flags.StringVar(&bucket.AccessKey, "access-key", "", flags.does("access-key"))
	newKey := flags.Bool("new-key", false, flags.does("new-key"))
	public := flags.String("public-key", "", flags.does("public-key"))
	if err := flags.parse(args); err != nil {
		return err
	}
	schedule, setsBucket, setsKey := set != (daemon.Schedule{}), bucket != (daemon.Bucket{}), *newKey || *public != ""
	switch {
	case schedule && (setsBucket || setsKey), setsBucket && *newKey, *newKey && *public != "":
		return fmt.Errorf("%s backups set changes one thing at a time: an app's schedule, the bucket or the backup key. Only --public-key may come with --bucket. Type them one after the other", build.Name)
	case flags.appNamed() != "" && (setsBucket || setsKey):
		return fmt.Errorf("the bucket and the backup key are the server's, not an app's. Leave --app out: `%s backups set --server %s …`", build.Name, cmp.Or(flags.serverNamed(), "<server>"))
	case schedule || flags.appNamed() != "":
		return setSchedule(ctx, flags, set, stdout)
	}
	server, _, err := serverFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	switch {
	case setsBucket:
		return setBucket(ctx, flags, server, bucket, *public, stdin, stdout)
	case setsKey:
		return setBackupKey(ctx, flags, server, *public, stdin, stdout)
	}
	return fmt.Errorf("%s backups set needs what to set. An app's schedule: `%s backups set --app <app> --server %s --every <1h> --keep <7d>`. The bucket: `%s backups set --server %s --bucket <name>`. Your backup key: `%s backups set --server %s --new-key`", build.Name, build.Name, server, build.Name, server, build.Name, server)
}

func setSchedule(ctx context.Context, flags *flagSet, set daemon.Schedule, stdout io.Writer) error {
	app, _, err := appFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	if set == (daemon.Schedule{}) {
		return fmt.Errorf("%s backups set needs --every or --keep, or both. Type: `%s`", build.Name, flags.lineWith(app, flags.serverNamed(), "every", "keep"))
	}
	return onApp(ctx, flags, app, func(server string) error {
		schedule, err := backupSchedule(ctx, server, app, set)
		if err != nil {
			return err
		}
		done(stdout, "%s: a copy every %s, each kept %s. It counts within a minute", app, schedule.Every, schedule.Keep)
		return nil
	})
}

func restoreLine(app, server, from, to string) string {
	line := build.Name + " backups restore --app " + app + " --server " + server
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
	if len(backup.Databases) == 0 {
		fmt.Fprintln(stdout, backup.App+" has no database "+build.Name+" can copy: no SQLite file on a volume, no Postgres, MySQL, MariaDB, MongoDB, ClickHouse or Redis service.")
		return
	}
	if backup.Schedule.Every != "" {
		fmt.Fprintln(stdout, "A copy every "+backup.Schedule.Every+", each kept "+backup.Schedule.Keep+".")
		fmt.Fprintln(stdout)
	}
	for _, database := range backup.Databases {
		printBackup(stdout, database, time.Now())
	}
}

func printBackups(ctx context.Context, flags *flagSet, from string, stdout io.Writer) error {
	all := []appBackup{}
	var servers []string
	if server := flags.serverNamed(); server != "" {
		servers = append(servers, server)
	}
	err := eachApp(ctx, flags, func(server, app string) error {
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
	tops := []serverBackups{}
	for _, server := range servers {
		each, err := loadServerBackups(ctx, server)
		if err != nil {
			printError(os.Stderr, fmt.Errorf("%s: %w", server, err))
			continue
		}
		tops = append(tops, each)
	}
	if len(servers) > 0 && len(tops) == 0 && len(all) == 0 {
		return errReported
	}
	if flags.json() {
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
		fmt.Fprintln(stdout, noApps(flags, "backups"))
		hint(stdout, "Deploy one with", build.Name+" deploy --app <app> --server <server>")
		return nil
	}
	for _, backup := range all {
		fmt.Fprintln(stdout, terminal.Heading(backup.App, " on "+backup.Server))
		printAppBackups(stdout, backup)
		fmt.Fprintln(stdout)
	}
	if len(all) > 1 {
		hint(stdout, "One app, and how to go back:", build.Name+" backups --app <app> --server <server>")
		return nil
	}
	backup := all[0]
	if slices.ContainsFunc(backup.Databases, func(database databaseBackups) bool { return len(database.Copies) > 0 }) {
		hint(stdout, "Go back to one with", restoreLine(backup.App, backup.Server, from, "<copy>"))
	}
	return nil
}

func backupSchedule(ctx context.Context, server, app string, set daemon.Schedule) (daemon.BackupSchedule, error) {
	var schedule daemon.BackupSchedule
	err := sshJSON(ctx, server, []string{"schedule", "--every", set.Every, "--keep", set.Keep, app}, nil, &schedule)
	return schedule, err
}

func appBackups(ctx context.Context, server, app string, stderr io.Writer) ([]protocol.DatabaseBackup, error) {
	databases, err := backupsFrom(ctx, server, app, "", stderr)
	return slices.DeleteFunc(databases, func(database protocol.DatabaseBackup) bool { return database.Note != "" }), err
}

func backupsFrom(ctx context.Context, server, app, from string, stderr io.Writer) ([]protocol.DatabaseBackup, error) {
	var databases []protocol.DatabaseBackup
	err := sshAnswer(ctx, server, []string{"backups", app, "--from", from}, nil, stderr, &databases)
	return databases, err
}

func printBackup(stdout io.Writer, database databaseBackups, now time.Time) {
	fmt.Fprintln(stdout, terminal.Heading(database.Database, ""))
	if database.Note != "" {
		note(stdout, database.Note)
		fmt.Fprintln(stdout)
		return
	}
	if database.Error != "" {
		fmt.Fprintln(stdout, "  "+terminal.Failed(commands(stdout, database.Error)))
	}
	fmt.Fprintln(stdout, "  "+checkLine(database.DatabaseBackup, now))
	if database.CloudError != "" {
		fmt.Fprintln(stdout, "  "+terminal.Failed("No watcher took the last copy: "+database.CloudError))
	}
	rows := [][]string{}
	for index, copy := range database.Copies {
		if index == shownCopies {
			rows = append(rows, []string{terminal.Muted.Render(fmt.Sprintf("and %d older, see --json", len(database.Copies)-shownCopies)), "", "", "", ""})
			break
		}
		size := human.Size(float64(copy.Size))
		if copy.Plain {
			size += ", not encrypted"
		}
		note := ""
		if copy.ID == database.CheckedCopy && database.CheckError == "" {
			note = badge(stdout, terminal.Badge(terminal.StatusOK, "checked"), "checked")
		}
		rows = append(rows, []string{copy.ID, copy.Where, human.Ago(copy.At, now), size, note})
	}
	for _, undo := range database.Undos {
		rows = append(rows, []string{"undo-" + undo.ID, "server", human.Ago(undo.At, now), "", terminal.Muted.Render("before a restore")})
	}
	if len(rows) > 0 {
		fmt.Fprintln(stdout)
		table(stdout, []string{"COPY", "WHERE", "TAKEN", "SIZE", ""}, rows)
	}
	if len(database.Checks) > 0 {
		checks := make([][]string, 0, len(database.Checks))
		for _, c := range database.Checks {
			checks = append(checks, []string{human.Ago(c.At, now), c.Copy, checkResult(stdout, c)})
		}
		fmt.Fprintln(stdout)
		table(stdout, []string{"CHECKED", "COPY", "RESULT"}, checks)
	}
	fmt.Fprintln(stdout)
}

func checkResult(w io.Writer, c protocol.Check) string {
	if c.Error == "" {
		return badge(w, terminal.Badge(terminal.StatusOK, "restored"), "restored")
	}
	return badge(w, terminal.Badge(terminal.StatusFailed, c.Error), c.Error)
}

func checkLine(database protocol.DatabaseBackup, now time.Time) string {
	switch {
	case database.CheckedAt == nil:
		return terminal.Muted.Render("No check yet. Once a day the newest copy is restored and read.")
	case database.CheckError != "" && database.CheckedCopy != "":
		return terminal.Failed("Checked " + human.Ago(*database.CheckedAt, now) + ": " + database.CheckError + ". The last copy that restored fine: " + database.CheckedCopy)
	case database.CheckError != "":
		return terminal.Failed("Checked " + human.Ago(*database.CheckedAt, now) + ": " + database.CheckError + ". No copy restored fine yet")
	}
	return terminal.Done("Checked " + human.Ago(*database.CheckedAt, now) + ": the copy marked checked restored and read fine")
}

func backupsAdd(ctx context.Context, args []string, stdout io.Writer) error {
	flags := newFlags("backups add", "backups add --app <app> --server <server> [--json]").withApp().withJSON()
	if err := flags.parse(args); err != nil {
		return err
	}
	app, _, err := appFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	return onApp(ctx, flags, app, func(server string) error {
		copied, err := backupNow(ctx, server, app, os.Stderr)
		if err != nil {
			return err
		}
		if flags.json() {
			return printJSON(stdout, copied)
		}
		for _, copy := range copied {
			done(stdout, "Copied %s of %s: %s", copy.Database, app, copy.Copy)
		}
		return nil
	})
}

func backupNow(ctx context.Context, server, app string, said io.Writer) ([]daemon.Copied, error) {
	var copied []daemon.Copied
	err := sshAnswer(ctx, server, []string{"backup", app}, nil, said, &copied)
	return copied, err
}

func askBackupKey(ctx context.Context, stdin io.Reader, question string) (*age.HybridIdentity, error) {
	secret, err := readSecret(ctx, stdin, question)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(secret, "AGE-SECRET-KEY-1") {
		return nil, fmt.Errorf("that is your old key. %s needs the new one, it starts with AGE-SECRET-KEY-PQ-1", build.Name)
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
	printCopiesGo(stdout, server, each.BucketCheck)
	if each.Bucket == nil && len(each.CopiesTo) == 0 {
		return
	}
	switch {
	case key == nil:
		fmt.Fprintln(stdout, terminal.Failed("No backup key of yours: when "+server+" is gone, nobody can read its copies."))
		hint(stdout, "Make one with", build.Name+" backups set --server "+server+" --new-key")
	case !key.Confirmed:
		fmt.Fprintln(stdout, terminal.Warn("You did not confirm your backup key yet: "+shortKey(key.Public)))
		hint(stdout, "Confirm it with", build.Name+" backups confirm --server "+server)
	default:
		fmt.Fprintln(stdout, terminal.Done("Every copy is encrypted for your backup key, which you confirmed: "+shortKey(key.Public)))
	}
}

func shortKey(public string) string {
	if len(public) <= 40 {
		return public
	}
	return public[:20] + "…" + public[len(public)-12:]
}

func printCopiesGo(stdout io.Writer, server string, check daemon.BucketCheck) {
	takers := []string{}
	for _, address := range check.CopiesTo {
		if address == cloudURL() {
			address = cloudName
		}
		takers = append(takers, address)
	}
	if check.Bucket == nil && len(takers) == 0 {
		fmt.Fprintln(stdout, server+" has no bucket yet, and no watcher takes its copies. Nothing is backed up.")
		hint(stdout, "Set one with", build.Name+" backups set --server "+server+" --bucket <name>")
		hint(stdout, "Or let "+cloudName+" keep them:", build.Name+" watcher connect --server "+server)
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
		fmt.Fprintln(stdout, "The copies of "+server+" go to "+strings.Join(takers, " and ")+". It has no bucket of its own.")
	case len(takers) > 0:
		fmt.Fprintln(stdout, "The copies also go to "+strings.Join(takers, " and ")+".")
	}
	if check.Checked != nil {
		fmt.Fprintln(stdout, terminal.Done("The daily check last restored a copy of every database "+human.Ago(*check.Checked, time.Now())+"."))
	}
}

func backupKey(ctx context.Context, server string) (*daemon.BackupKey, error) {
	var key *daemon.BackupKey
	err := sshJSON(ctx, server, []string{"bucket", "key"}, nil, &key)
	return key, err
}

func setBackupKey(ctx context.Context, flags *flagSet, server, public string, stdin io.Reader, stdout io.Writer) error {
	if public == "" && !shows(stdin, stdout) {
		return fmt.Errorf("a new backup key is shown only on a terminal. Or give one you have: `%s backups set --server %s --public-key <age1pq1…>`", build.Name, server)
	}
	if err := checkPublicKey(server, public); err != nil {
		return err
	}
	has, err := backupKey(ctx, server)
	if err != nil {
		return err
	}
	if has != nil {
		if err := confirm(ctx, flags.yes(), replaceKey(server)); err != nil {
			return err
		}
	}
	return newBackupKey(ctx, server, public, stdin, stdout)
}

func checkPublicKey(server, public string) error {
	if _, err := age.ParseHybridRecipient(public); public != "" && err != nil {
		return fmt.Errorf("--public-key is not the public half of a post-quantum backup key, which starts with age1pq1. Make one with `%s backups set --server %s --new-key`, or with `age-keygen -pq`", build.Name, server)
	}
	return nil
}

func replaceKey(server string) string {
	return server + " has a backup key of yours. Take another from now on? The copies made so far only open with the old one."
}

func shows(stdin io.Reader, stdout io.Writer) bool {
	file, ok := raw(stdout).(*os.File)
	return isTerminal(stdin) && ok && term.IsTerminal(int(file.Fd()))
}

func newBackupKey(ctx context.Context, server, public string, stdin io.Reader, stdout io.Writer) error {
	if public == "" {
		key, err := age.GenerateHybridIdentity()
		if err != nil {
			return err
		}
		public = key.Recipient().String()
		fmt.Fprintln(stdout)
		fmt.Fprintln(stdout, terminal.Bold.Render("Your backup key for "+server+". It is shown once."))
		fmt.Fprintln(stdout, "Every copy is encrypted before it leaves the server. When the server is gone,")
		fmt.Fprintln(stdout, "only this key reads the copies. Keep it in your password manager.")
		fmt.Fprintln(stdout)
		fmt.Fprintln(stdout, "  "+key.String())
		fmt.Fprintln(stdout)
	}
	if err := sendJSON(ctx, server, daemon.BackupKey{Public: public}, "bucket", "key", "set"); err != nil {
		return err
	}
	if _, ok := onTerminal(ctx); !ok {
		hint(stdout, "Confirm that you have it with", build.Name+" backups confirm --server "+server)
		return nil
	}
	return confirmBackupKey(ctx, server, "", stdin, stdout)
}

func backupsConfirm(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("backups confirm", "backups confirm --server <server> [--key-file <file|->]").withServer()
	keyFile := flags.String("key-file", "", flags.does("key-file"))
	if err := flags.parse(args); err != nil {
		return err
	}
	server, _, err := serverFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	return confirmBackupKey(ctx, server, *keyFile, stdin, stdout)
}

func confirmBackupKey(ctx context.Context, server, keyFile string, stdin io.Reader, stdout io.Writer) error {
	has, err := backupKey(ctx, server)
	if err != nil {
		return err
	}
	if has == nil {
		return fmt.Errorf("%s has no backup key of yours yet: make one with `%s backups set --server %s --new-key`", server, build.Name, server)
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
	copy, err := keyCopy(ctx, server)
	if err != nil {
		return err
	}
	if copy != nil {
		if err := fetchAndOpen(ctx, server, *copy, key); err != nil {
			return fmt.Errorf("your key did not open the copy of %s: %w", copy.Database, err)
		}
	}
	if err := sendJSON(ctx, server, daemon.BackupKey{Public: has.Public}, "bucket", "key", "confirm"); err != nil {
		return err
	}
	if copy == nil {
		done(stdout, "This is the backup key of %s. It has no database to copy yet", server)
		return nil
	}
	done(stdout, "Your key opens every copy of %s", server)
	return nil
}

func keyCopy(ctx context.Context, server string) (*daemon.KeyCopy, error) {
	var answer *struct {
		daemon.KeyCopy
		Postgres *bool `json:"postgres"`
	}
	if err := sshJSON(ctx, server, []string{"bucket", "key", "copy"}, nil, &answer); err != nil || answer == nil {
		return nil, err
	}
	if answer.Postgres != nil {
		return nil, fmt.Errorf("%s runs an older %s than this one. Put this version there with `%s update --server %s`, then confirm the key again", server, build.Name, build.Name, server)
	}
	return &answer.KeyCopy, nil
}

func fetchAndOpen(ctx context.Context, server string, copy daemon.KeyCopy, key age.Identity) error {
	reader, writer := io.Pipe()
	defer reader.Close()
	go func() {
		line := hereLine("bucket", "key", "send", copy.App, "--db", copy.Database, "--copy", copy.Copy)
		writer.CloseWithError(sshRun(ctx, server, line, nil, writer, os.Stderr))
	}()
	return openCopy(reader, copy.Kind, key)
}

const (
	sqliteStart   = "SQLite format 3\x00"
	postgresStart = "PGDMP"
)

var copyStarts = map[string][]string{
	"":                          {sqliteStart},
	protocol.DatabasePostgres:   {postgresStart},
	protocol.DatabaseMySQL:      {"-- ", "/*"},
	protocol.DatabaseMongo:      {"\x6d\xe2\x99\x81"},
	protocol.DatabaseClickHouse: {"PK\x03\x04"},
	protocol.DatabaseRedis:      {"REDIS", "VALKEY"},
}

var notGzipped = []string{protocol.DatabasePostgres, protocol.DatabaseClickHouse}

func openCopy(encrypted io.Reader, kind string, key age.Identity) error {
	plain, err := daemon.DecryptCopy(encrypted, key)
	if err != nil {
		return err
	}
	if !slices.Contains(notGzipped, kind) {
		if plain, err = gzip.NewReader(plain); err != nil {
			return fmt.Errorf("what it holds is not a database: %w", err)
		}
	}
	first := make([]byte, 16)
	read, err := io.ReadFull(plain, first)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("it ends before a database starts: %w", err)
	}
	starts := func(start string) bool { return strings.HasPrefix(string(first[:read]), start) }
	if !slices.ContainsFunc(copyStarts[kind], starts) {
		return errors.New("what it holds is not a database")
	}
	_, err = io.Copy(io.Discard, plain)
	return err
}

func hereBucketKey(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	verb := ""
	if len(args) > 0 {
		verb = args[0]
	}
	switch verb {
	case "":
		key, err := daemon.BackupKeyHere()
		return respond(stdout, key, err)
	case "set", "confirm":
		var key daemon.BackupKey
		if err := json.NewDecoder(stdin).Decode(&key); err != nil {
			return fmt.Errorf("read the key: %w", err)
		}
		if verb == "confirm" {
			return daemon.ConfirmBackupKeyHere(key.Public)
		}
		return daemon.SetBackupKeyHere(key.Public)
	case "copy":
		copy, err := daemon.KeyCopyHere(ctx, daemon.StateDir(), os.Stderr)
		return respond(stdout, copy, err)
	case "send":
		flags := newFlags("here bucket key send", "here bucket key send <app> --db <name> [--copy <id>]")
		database := flags.String("db", "", "the database")
		copy := flags.String("copy", "", "the copy")
		app, err := hereApp(flags, args[1:])
		if err != nil {
			return err
		}
		return daemon.SendCopyHere(ctx, daemon.StateDir(), daemon.KeyCopy{App: app, Database: *database, Copy: *copy}, stdout)
	}
	return usageError("usage: here bucket key [set|confirm|copy|send]")
}

func setBucket(ctx context.Context, flags *flagSet, server string, bucket daemon.Bucket, public string, stdin io.Reader, stdout io.Writer) error {
	if err := checkPublicKey(server, public); err != nil {
		return err
	}
	has, err := backupKey(ctx, server)
	if err != nil {
		return err
	}
	if public != "" && has != nil {
		if err := confirm(ctx, flags.yes(), replaceKey(server)); err != nil {
			return err
		}
	}
	if on, ok := onTerminal(ctx); ok {
		err = askBucket(ctx, on, &bucket)
	} else {
		bucket.SecretKey, err = readSecret(ctx, stdin, "")
	}
	if err != nil {
		return err
	}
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
	done(stdout, "%s backs up to %s. The first copies come within a minute", server, bucket.Bucket)
	hint(stdout, "See them with", build.Name+" backups --server "+server)
	printLock(stdout, saved.Locked)
	if public != "" {
		return newBackupKey(ctx, server, public, stdin, stdout)
	}
	if has != nil {
		return nil
	}
	if !shows(stdin, stdout) {
		fmt.Fprintln(stdout, terminal.Warn("No backup key of yours yet: when "+server+" is gone, nobody can read its copies."))
		hint(stdout, "Make one on a terminal with", build.Name+" backups set --server "+server+" --new-key")
		hint(stdout, "Or give one you have:", build.Name+" backups set --server "+server+" --public-key <age1pq1…>")
		return nil
	}
	return newBackupKey(ctx, server, "", stdin, stdout)
}

func printLock(w io.Writer, locked bool) {
	if locked {
		fmt.Fprintln(w, terminal.Done("Locked: a hacked server can't delete your copies."))
		return
	}
	fmt.Fprintln(w, terminal.Warn("Not locked: a hacked server could delete your copies."))
	note(w, "Turn on a lock: https://moin.run/docs/backups#lock-your-bucket")
}

func askBucket(ctx context.Context, on tty, bucket *daemon.Bucket) error {
	questions := []struct {
		value    *string
		question string
	}{
		{&bucket.Endpoint, "Endpoint, like https://s3.example.com (empty for AWS):"},
		{&bucket.Bucket, "Bucket name:"},
		{&bucket.AccessKey, "Access key:"},
	}
	for _, q := range questions {
		if *q.value != "" {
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

func alerts(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	verb := ""
	if len(args) > 0 {
		verb = args[0]
	}
	switch verb {
	case "add":
		return addAlert(ctx, args[1:], stdin, stdout)
	case "rm":
		return removeAlert(ctx, args[1:], stdin, stdout)
	case "test":
		return testAlerts(ctx, args[1:], stdin, stdout)
	}
	flags := newFlags("alerts", "alerts [--server <server>] [--json]").withServer().withJSON()
	if err := flags.parse(args); err != nil {
		return err
	}
	list := []serverAlerts{}
	err := eachServer(ctx, flags, []string{"alerts"}, func(server string, names []string) {
		if names == nil {
			names = []string{}
		}
		list = append(list, serverAlerts{Server: server, Alerts: names})
	})
	if err != nil {
		return err
	}
	if flags.json() {
		return printJSON(stdout, list)
	}
	if len(list) == 0 {
		noServers(stdout)
		return nil
	}
	for _, each := range list {
		fmt.Fprintln(stdout, terminal.Heading(each.Server, ""))
		if len(each.Alerts) == 0 {
			note(stdout, "Alerts nobody yet: what goes wrong only shows in its log.")
		}
		for index, name := range each.Alerts {
			fmt.Fprintln(stdout, terminal.Item(strconv.Itoa(index+1)+"  "+name, ""))
		}
	}
	hint(stdout, "Add one with", build.Name+" alerts add telegram --server "+listedServer(list[0].Server, len(list)))
	return nil
}

type serverAlerts struct {
	Server string   `json:"server"`
	Alerts []string `json:"alerts"`
}

func addAlert(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("alerts add", "alerts add <kind> --server <server>: telegram [--token <bot-token>] [--chat-id <id>], or slack|discord|webhook [--url <url>], or email [--to <address>] [--smtp <host:port>] [--user <user>] [--from <address>], the password is asked or read from stdin").withServer()
	var destination alert.Destination
	flags.StringVar(&destination.Token, "token", "", flags.does("token"))
	flags.StringVar(&destination.ChatID, "chat-id", "", flags.does("chat-id"))
	flags.StringVar(&destination.URL, "url", "", flags.does("url"))
	flags.StringVar(&destination.To, "to", "", flags.does("to"))
	flags.StringVar(&destination.SMTP, "smtp", "", flags.does("smtp"))
	flags.StringVar(&destination.User, "user", "", flags.does("user"))
	flags.StringVar(&destination.From, "from", "", flags.does("from"))
	if err := flags.parse(args); err != nil {
		return err
	}
	server, rest, err := serverFlags(ctx, flags, 1)
	if err != nil {
		return err
	}
	if len(rest) == 1 {
		destination.Kind = rest[0]
	}
	if on, ok := onTerminal(ctx); ok {
		err = askAlert(ctx, on, &destination)
	} else {
		err = checkAlert(destination)
	}
	if err != nil {
		return err
	}
	if destination.Kind == "email" {
		password, err := readSecret(ctx, stdin, "Password of "+destination.User+" at "+destination.SMTP+":")
		if err != nil {
			return err
		}
		if password == "" {
			return errors.New("no password, nothing changed. Type it when asked, or pipe it in")
		}
		destination.Password = password
	}
	if destination.Kind == "webhook" {
		destination.Secret = rand.Text()
	}
	if err := sendJSON(ctx, server, destination, "alerts", "add"); err != nil {
		return err
	}
	done(stdout, "A test alert went out. %s alerts %s from now on", server, destination.Kind)
	if destination.Secret != "" {
		fmt.Fprintln(stdout, "Its signing secret, shown only now: "+destination.Secret)
		fmt.Fprintln(stdout, "Every post carries "+alert.SignatureHeader+": sha256= and the hex HMAC-SHA256 of the body with it.")
	}
	return nil
}

var alertKinds = []string{"telegram", "slack", "discord", "webhook", "email"}

type alertValue struct {
	flag  string
	value *string
}

func alertValues(destination *alert.Destination) []alertValue {
	switch destination.Kind {
	case "telegram":
		return []alertValue{{"token", &destination.Token}, {"chat-id", &destination.ChatID}}
	case "email":
		return []alertValue{{"to", &destination.To}, {"smtp", &destination.SMTP}, {"user", &destination.User}}
	}
	return []alertValue{{"url", &destination.URL}}
}

func checkAlert(destination alert.Destination) error {
	if !slices.Contains(alertKinds, destination.Kind) {
		return fmt.Errorf("name where alerts go: %s, like `%s alerts add telegram --server my-server`", strings.Join(alertKinds, ", "), build.Name)
	}
	for _, each := range alertValues(&destination) {
		if *each.value == "" {
			return fmt.Errorf("%s alerts need --%s", destination.Kind, each.flag)
		}
	}
	return nil
}

func askAlert(ctx context.Context, on tty, destination *alert.Destination) error {
	if destination.Kind == "" {
		var kinds []terminal.Choice
		for _, kind := range alertKinds {
			kinds = append(kinds, terminal.Choice{Name: kind})
		}
		index, err := on.pick(ctx, "Where do alerts go?", kinds, 0)
		if err != nil {
			return err
		}
		destination.Kind = alertKinds[index]
	}
	if !slices.Contains(alertKinds, destination.Kind) {
		return fmt.Errorf("alerts go to %s, not %s", strings.Join(alertKinds, ", "), destination.Kind)
	}
	for _, each := range alertValues(destination) {
		if *each.value != "" {
			continue
		}
		question := "The " + each.flag + " for " + destination.Kind + ":"
		var answer string
		var err error
		if each.flag == "token" {
			answer, err = on.secret(ctx, question)
		} else {
			answer, err = on.input(ctx, question, "")
		}
		if err != nil {
			return err
		}
		if answer == "" {
			return fmt.Errorf("no %s, nothing changed", each.flag)
		}
		*each.value = answer
	}
	if destination.Kind == "email" && destination.From == "" {
		from, err := on.input(ctx, "From address, Enter skips:", "")
		if err != nil {
			return err
		}
		destination.From = from
	}
	return nil
}

func removeAlert(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("alerts rm", "alerts rm <n> --server <server> [--yes]").withServer().withYes()
	if err := flags.parse(args); err != nil {
		return err
	}
	server, rest, err := serverFlags(ctx, flags, 1)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return flags.wrong()
	}
	number := rest[0]
	if err := confirm(ctx, flags.yes(), fmt.Sprintf("Remove alert %s from %s?", number, server)); err != nil {
		return err
	}
	if err := sshRun(ctx, server, hereLine("alerts", "rm", number), nil, io.Discard, os.Stderr); err != nil {
		return err
	}
	done(stdout, "Removed alert %s from %s", number, server)
	return nil
}

func testAlerts(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("alerts test", "alerts test --server <server>").withServer()
	if err := flags.parse(args); err != nil {
		return err
	}
	server, _, err := serverFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	if err := sshRun(ctx, server, hereLine("alerts", "test"), nil, io.Discard, os.Stderr); err != nil {
		return err
	}
	done(stdout, "A test alert went out from %s", server)
	return nil
}

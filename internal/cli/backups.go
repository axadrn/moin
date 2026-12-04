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
	"github.com/axadrn/moin/internal/style"
	"github.com/axadrn/moin/protocol"
	"golang.org/x/term"
)

// Backups, and the parts of a server's config the CLI changes: the bucket,
// the alerts and the watchers. Each command runs `moin here …` on the
// server over SSH. What it sends, like a secret key, goes as JSON on
// stdin, never on the command line; what comes back is JSON on stdout.

// sendJSON runs `moin here args…` on server with value as JSON on stdin,
// for a command that answers nothing.
func sendJSON(ctx context.Context, server string, value any, args ...string) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = sshOutput(ctx, server, hereLine(args...), bytes.NewReader(body))
	return err
}

// shownCopies is how many copies of a database `moin backups` lists.
const shownCopies = 10

// backups is `moin backups`: on top, where the copies of each server go
// and whether your backup key is confirmed. Then how often each app is
// copied, the copies of its databases, in the bucket and at the watchers
// that take copies (restore.go), the last daily check and the copy it
// proved. --app and --server narrow it. A list changes no setting:
// `moin backups add`, `restore`, `download`, `set` and `confirm` do.
func backups(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	switch verb, rest := verbOf(args, "app", "server", "from", "to", "db", "copy", "out", "key-file", "every", "keep", "endpoint", "region", "bucket", "path", "access-key", "public-key"); verb {
	case "add":
		return backupsAdd(ctx, rest, stdout)
	case "download":
		return backupsDownload(ctx, rest, stdin, stdout)
	case "restore":
		return backupsRestore(ctx, rest, stdin, stdout)
	case "set":
		return backupsSet(ctx, rest, stdin, stdout)
	case "confirm":
		return backupsConfirm(ctx, rest, stdin, stdout)
	}
	if hasFlag(args, "every", "keep") {
		if !hasFlag(args, "app") {
			return fmt.Errorf("%s backups only shows now, and a server has no schedule of its own any more: each app has its own. Set one: `%s backups set --app <app> --server <server> --every <1h> --keep <7d>`", build.Name, build.Name)
		}
		return fmt.Errorf("%s backups only shows now. Set the schedule: `%s backups set --app <app> --server <server> --every <1h> --keep <7d>`", build.Name, build.Name)
	}
	flags := newFlags("backups", "backups [--app <app>] [--server <server>] [--from <server>] [--json], or backups add|download|restore|set|confirm").withApp().withJSON()
	from := flags.String("from", "", flags.does("from"))
	if err := flags.parse(args); err != nil {
		return err
	}
	if *from != "" {
		// The copies of another server are of one app.
		if _, _, err := appFlags(ctx, flags, 0); err != nil {
			return err
		}
	}
	return printBackups(ctx, flags, *from, stdout)
}

// backupsSet is `moin backups set`, every backup setting in one place.
// Each call changes one thing: how often an app is copied and how long
// each copy is kept, with --app; the server's bucket; or your backup key
// for the server.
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
	server, _, err := serverFlags(flags, 0)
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

// setSchedule is `moin backups set --app <app> --server <server> --every
// 1h --keep 30d`: how often the app is copied, and how long each copy is
// kept. Each app has its own. What is not given stays.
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

// restoreLine is the restore of app on server to the copy to, with
// --from for a copy another server made. A hint with it works as it is
// printed.
func restoreLine(app, server, from, to string) string {
	line := build.Name + " backups restore --app " + app + " --server " + server
	if from != "" {
		line += " --from " + from
	}
	return line + " --to " + to
}

// appBackup is the backups of one app on one server, for `moin backups`.
type appBackup struct {
	Server    string                `json:"server"`
	App       string                `json:"app"`
	Schedule  daemon.BackupSchedule `json:"schedule"`
	Databases []databaseBackups     `json:"databases"`
}

// loadAppBackups asks server for the schedule and the backups of app.
func loadAppBackups(ctx context.Context, server, app, from string) (appBackup, error) {
	backup := appBackup{Server: server, App: app}
	var err error
	// A server that cannot read its config, like one with a typo in it,
	// still lists the copies: you may need one just then.
	if backup.Schedule, err = backupSchedule(ctx, server, app, daemon.Schedule{}); err != nil {
		printError(os.Stderr, fmt.Errorf("%s on %s: %w", app, server, err))
	}
	backup.Databases, err = listBackups(ctx, server, app, from, os.Stderr)
	return backup, err
}

// printAppBackups shows the schedule and the backups of one app.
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

// printBackups shows the backups of every app, or of those --app and
// --server narrow it to, each under its name and server. On top, where
// the copies of each of their servers go, or of the one --server names.
// from names another server whose copies to list, like one that is gone.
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
		// Nothing to show at all: why is said above. A server that could
		// not say where its copies go, like one with a typo in its
		// config, still shows its copies.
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
		fmt.Fprintln(stdout, style.Bold.Render(backup.App)+style.Muted.Render(" on "+backup.Server))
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

// backupSchedule is how often app is copied on server and how long each
// copy is kept. What set names changes first.
func backupSchedule(ctx context.Context, server, app string, set daemon.Schedule) (daemon.BackupSchedule, error) {
	var schedule daemon.BackupSchedule
	err := sshJSON(ctx, server, []string{"schedule", "--every", set.Every, "--keep", set.Keep, app}, nil, &schedule)
	return schedule, err
}

// appBackups is how the databases of app are backed up: the copies, the
// undos and the last check of each.
func appBackups(ctx context.Context, server, app string, stderr io.Writer) ([]protocol.DatabaseBackup, error) {
	databases, err := backupsFrom(ctx, server, app, "", stderr)
	// A cache is listed with a note only: it is no database to pick.
	return slices.DeleteFunc(databases, func(database protocol.DatabaseBackup) bool { return database.Note != "" }), err
}

// backupsFrom is appBackups with the copies another server left in the
// bucket, like one that is gone; "" is this server.
func backupsFrom(ctx context.Context, server, app, from string, stderr io.Writer) ([]protocol.DatabaseBackup, error) {
	var databases []protocol.DatabaseBackup
	err := sshAnswer(ctx, server, []string{"backups", app, "--from", from}, nil, stderr, &databases)
	return databases, err
}

// printBackup shows how one database is backed up: the last check and
// the copies, where each is, the one the check restored marked.
func printBackup(stdout io.Writer, database databaseBackups, now time.Time) {
	fmt.Fprintln(stdout, style.Bold.Render(database.Database))
	if database.Note != "" {
		fmt.Fprintln(stdout, "  "+style.Muted.Render(database.Note))
		fmt.Fprintln(stdout)
		return
	}
	if database.Error != "" {
		fmt.Fprintln(stdout, "  "+style.Danger.Render(style.SymbolFailed)+" "+commands(stdout, database.Error))
	}
	fmt.Fprintln(stdout, "  "+checkLine(database.DatabaseBackup, now))
	if database.CloudError != "" {
		fmt.Fprintln(stdout, "  "+style.Danger.Render(style.SymbolFailed)+" No watcher took the last copy: "+database.CloudError)
	}
	rows := [][]string{}
	for index, copy := range database.Copies {
		if index == shownCopies {
			rows = append(rows, []string{style.Muted.Render(fmt.Sprintf("and %d older, see --json", len(database.Copies)-shownCopies)), "", "", "", ""})
			break
		}
		size := human.Size(float64(copy.Size))
		if copy.Plain {
			size += ", not encrypted"
		}
		note := ""
		if copy.ID == database.CheckedCopy && database.CheckError == "" {
			note = badge(stdout, style.Success.Render(style.SymbolDone+" checked"), "checked")
		}
		rows = append(rows, []string{copy.ID, copy.Where, human.Ago(copy.At, now), size, note})
	}
	for _, undo := range database.Undos {
		rows = append(rows, []string{"undo-" + undo.ID, "server", human.Ago(undo.At, now), "", style.Muted.Render("before a restore")})
	}
	if len(rows) > 0 {
		fmt.Fprintln(stdout)
		table(stdout, []string{"COPY", "WHERE", "TAKEN", "SIZE", ""}, rows)
	}
	fmt.Fprintln(stdout)
}

// checkLine says how the last daily check of a database went.
func checkLine(database protocol.DatabaseBackup, now time.Time) string {
	switch {
	case database.CheckedAt == nil:
		return style.Muted.Render("No check yet. Once a day the newest copy is restored and read.")
	case database.CheckError != "" && database.CheckedCopy != "":
		return style.Danger.Render(style.SymbolFailed) + " Checked " + human.Ago(*database.CheckedAt, now) + ": " + database.CheckError + ". The last copy that restored fine: " + database.CheckedCopy
	case database.CheckError != "":
		return style.Danger.Render(style.SymbolFailed) + " Checked " + human.Ago(*database.CheckedAt, now) + ": " + database.CheckError + ". No copy restored fine yet"
	}
	return style.Success.Render(style.SymbolDone) + " Checked " + human.Ago(*database.CheckedAt, now) + ": the copy marked checked restored and read fine"
}

// backupsAdd is `moin backups add`: a copy of the app's databases now.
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

// backupNow copies every database of app into the bucket now.
func backupNow(ctx context.Context, server, app string, said io.Writer) ([]daemon.Copied, error) {
	var copied []daemon.Copied
	err := sshAnswer(ctx, server, []string{"backup", app}, nil, said, &copied)
	return copied, err
}

// askBackupKey reads your backup key: typed or pasted on a terminal,
// without showing it, or one line from a pipe. It answers it checked.
func askBackupKey(stdin io.Reader, stdout io.Writer, question string) (string, error) {
	if isTerminal(stdin) {
		fmt.Fprint(stdout, style.Warning.Render("?")+" "+question+" ")
	}
	secret, err := readSecret(stdin)
	if isTerminal(stdin) {
		fmt.Fprintln(stdout)
	}
	if err != nil {
		return "", err
	}
	if _, err := daemon.ParseBackupKeys(secret); err != nil {
		return "", err
	}
	return secret, nil
}

// ask asks one question on a terminal. Enter takes suggested, when there
// is one.
func ask(stdin io.Reader, stdout io.Writer, question, suggested string) (string, error) {
	fmt.Fprint(stdout, style.Warning.Render("?")+" "+question+" ")
	if suggested != "" {
		fmt.Fprint(stdout, style.Muted.Render("["+suggested+"]")+" ")
	}
	answer, err := readLine(stdin)
	if err != nil {
		return "", err
	}
	if answer == "" {
		return suggested, nil
	}
	return answer, nil
}

// serverBackups is where the copies of one server go and your backup
// key for it, on top of `moin backups`.
type serverBackups struct {
	Server string `json:"server"`
	daemon.BucketCheck
	BackupKey *daemon.BackupKey `json:"backup_key"`
}

// loadServerBackups asks server where its copies go: it checks the bucket
// and its lock now. And for the public half of your backup key.
func loadServerBackups(ctx context.Context, server string) (serverBackups, error) {
	each := serverBackups{Server: server}
	if err := sshJSON(ctx, server, []string{"bucket", "check"}, nil, &each.BucketCheck); err != nil {
		return each, err
	}
	var err error
	each.BackupKey, err = backupKey(ctx, server)
	return each, err
}

// printServerBackups says where the copies of one server go, and whether
// every copy is encrypted for a backup key of yours that you confirmed.
func printServerBackups(stdout io.Writer, each serverBackups) {
	server, key := each.Server, each.BackupKey
	fmt.Fprintln(stdout, style.Bold.Render(server))
	printCopiesGo(stdout, server, each.BucketCheck)
	if each.Bucket == nil && len(each.CopiesTo) == 0 {
		return
	}
	switch {
	case key == nil:
		fmt.Fprintln(stdout, style.Danger.Render("✗")+" No backup key of yours: when "+server+" is gone, nobody can read its copies.")
		hint(stdout, "Make one with", build.Name+" backups set --server "+server+" --new-key")
	case key.Old():
		fmt.Fprintln(stdout, style.Danger.Render("✗")+" Your backup key is of the old kind: new copies open only with the server's key.")
		hint(stdout, "Make a new one with", build.Name+" update --server "+server)
	case !key.Confirmed:
		fmt.Fprintln(stdout, style.Warning.Render("!")+" You did not confirm your backup key yet: "+shortKey(key.Public))
		hint(stdout, "Confirm it with", build.Name+" backups confirm --server "+server)
	default:
		fmt.Fprintln(stdout, style.Success.Render("✓")+" Every copy is encrypted for your backup key, which you confirmed: "+shortKey(key.Public))
	}
}

// shortKey is the start and the end of the public half of a backup key:
// a post-quantum one is near 2,000 characters long. --json has it whole.
func shortKey(public string) string {
	if len(public) <= 40 {
		return public
	}
	return public[:20] + "…" + public[len(public)-12:]
}

// printCopiesGo says where the copies of server go, the bucket and the
// watchers that take copies, and when the daily check last restored
// them.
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
			fmt.Fprintln(stdout, style.Danger.Render(style.SymbolFailed)+" "+server+" could not write to the bucket just now: "+check.Error)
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
		fmt.Fprintln(stdout, style.Success.Render("✓")+" The daily check last restored a copy of every database "+human.Ago(*check.Checked, time.Now())+".")
	}
}

// backupKey asks server for the public half of your backup key, nil when
// it has none.
func backupKey(ctx context.Context, server string) (*daemon.BackupKey, error) {
	var key *daemon.BackupKey
	err := sshJSON(ctx, server, []string{"bucket", "key"}, nil, &key)
	return key, err
}

// setBackupKey is `moin backups set --server <server> --new-key`: a new
// backup key of yours for the server, made here on your laptop and shown
// once, only on a terminal. The server gets only its public half.
// --public-key takes a key you already have, like the one of another
// server, instead. A server that has a key asks first.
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
		if err := confirm(stdin, stdout, flags.yes(), replaceKey(server)); err != nil {
			return err
		}
	}
	return newBackupKey(ctx, server, public, stdin, stdout)
}

// checkPublicKey checks a key from --public-key: the public half of a
// post-quantum backup key, or none.
func checkPublicKey(server, public string) error {
	if _, err := age.ParseHybridRecipient(public); public != "" && err != nil {
		return fmt.Errorf("--public-key is not the public half of a post-quantum backup key, which starts with age1pq1. Make one with `%s backups set --server %s --new-key`, or with `age-keygen -pq`", build.Name, server)
	}
	return nil
}

// replaceKey is the question before a server takes another backup key.
func replaceKey(server string) string {
	return server + " has a backup key of yours. Take another from now on? The copies made so far only open with the old one."
}

// shows reports whether a new backup key may be shown: only to a person
// at a terminal, never into a script's log or a file. stdout is asked
// itself, not its colors, which CLICOLOR_FORCE turns on for a pipe too.
func shows(stdin io.Reader, stdout io.Writer) bool {
	file, ok := raw(stdout).(*os.File)
	return isTerminal(stdin) && ok && term.IsTerminal(int(file.Fd()))
}

// newBackupKey gives server a backup key of yours: public, or a new one
// that is shown once. On a terminal you confirm it right away.
func newBackupKey(ctx context.Context, server, public string, stdin io.Reader, stdout io.Writer) error {
	if public == "" {
		key, err := age.GenerateHybridIdentity()
		if err != nil {
			return err
		}
		public = key.Recipient().String()
		fmt.Fprintln(stdout)
		fmt.Fprintln(stdout, style.Bold.Render("Your backup key for "+server+". It is shown once."))
		fmt.Fprintln(stdout, "Every copy is encrypted before it leaves the server. When the server is gone,")
		fmt.Fprintln(stdout, "only this key reads the copies. Keep it in your password manager.")
		fmt.Fprintln(stdout)
		fmt.Fprintln(stdout, "  "+key.String())
		fmt.Fprintln(stdout)
	}
	if err := sendJSON(ctx, server, daemon.BackupKey{Public: public}, "bucket", "key", "set"); err != nil {
		return err
	}
	if !isTerminal(stdin) {
		hint(stdout, "Confirm that you have it with", build.Name+" backups confirm --server "+server)
		return nil
	}
	return confirmBackupKey(ctx, server, "", stdin, stdout)
}

// backupsConfirm is `moin backups confirm --server <server>`: you paste
// your backup key, or give it with --key-file, and moin opens a fresh
// copy with it, here on your laptop. Until that worked, `moin` shows a !
// line.
func backupsConfirm(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("backups confirm", "backups confirm --server <server> [--key-file <file|->]").withServer()
	keyFile := flags.String("key-file", "", flags.does("key-file"))
	if err := flags.parse(args); err != nil {
		return err
	}
	server, _, err := serverFlags(flags, 0)
	if err != nil {
		return err
	}
	return confirmBackupKey(ctx, server, *keyFile, stdin, stdout)
}

// confirmBackupKey asks for your backup key and proves it: the server
// takes a copy of its smallest database now, moin fetches it as it lies
// in the bucket, and opens and reads it here with your key. A server
// without a bucket sends that copy straight from the database. Then the
// server writes down that the key is confirmed.
func confirmBackupKey(ctx context.Context, server, keyFile string, stdin io.Reader, stdout io.Writer) error {
	has, err := backupKey(ctx, server)
	if err != nil {
		return err
	}
	switch {
	case has == nil:
		return fmt.Errorf("%s has no backup key of yours yet: make one with `%s backups set --server %s --new-key`", server, build.Name, server)
	case has.Old():
		return fmt.Errorf("%s has a backup key of the old kind. Make a new one with `%s update --server %s`", server, build.Name, server)
	}
	text := ""
	if keyFile == "" {
		text, err = askBackupKey(stdin, stdout, "Paste your backup key, to confirm that you have it:")
	} else {
		text, err = yourKey(keyFile, stdin, stdout)
	}
	if err != nil {
		return err
	}
	keys, _ := daemon.ParseBackupKeys(text)
	var key age.Identity
	for _, each := range keys {
		if hybrid, ok := each.(*age.HybridIdentity); ok && hybrid.Recipient().String() == has.Public {
			key = hybrid
		}
	}
	if key == nil {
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
	if copy.Copy == "" {
		done(stdout, "Your key opens the copies of %s: it read a fresh copy of %s to the end", server, copy.Database)
		return nil
	}
	done(stdout, "Your key opens the copies of %s: it read the copy %s of %s from the bucket to the end", server, copy.Copy, copy.Database)
	return nil
}

// keyCopy asks the server for the copy that proves your key, nil for a
// server without a database. A server with an older version names no
// kind of database, so the copy could not be read: it says to update.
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

// fetchAndOpen fetches a copy from the server as it lies in the bucket,
// or a fresh one from a server without a bucket, and opens it here with
// key.
func fetchAndOpen(ctx context.Context, server string, copy daemon.KeyCopy, key age.Identity) error {
	reader, writer := io.Pipe()
	defer reader.Close()
	go func() {
		line := hereLine("bucket", "key", "send", copy.App, "--db", copy.Database, "--copy", copy.Copy)
		writer.CloseWithError(sshRun(ctx, server, line, nil, writer, os.Stderr))
	}()
	return openCopy(reader, copy.Kind, key)
}

// The first bytes of a SQLite file and of a pg_dump in its custom format.
const (
	sqliteStart   = "SQLite format 3\x00"
	postgresStart = "PGDMP"
)

// copyStarts are the first bytes of what a copy of each kind holds, once
// it is decrypted and unzipped: a SQLite file, a pg_dump, a dump of MySQL
// or MariaDB, which starts with a comment, an archive of mongodump, a zip
// of ClickHouse, or a dump of Redis or Valkey. notGzipped are the kinds
// whose copies are not gzipped on top.
var copyStarts = map[string][]string{
	"":                          {sqliteStart},
	protocol.DatabasePostgres:   {postgresStart},
	protocol.DatabaseMySQL:      {"-- ", "/*"},
	protocol.DatabaseMongo:      {"\x6d\xe2\x99\x81"},
	protocol.DatabaseClickHouse: {"PK\x03\x04"},
	protocol.DatabaseRedis:      {"REDIS", "VALKEY"},
}

var notGzipped = []string{protocol.DatabasePostgres, protocol.DatabaseClickHouse}

// openCopy decrypts a copy of a database of kind with key and reads it to
// its end. Every part of it is checked on the way, so a copy that is cut
// short or changed does not pass.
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

// hereBucketKey is `moin here bucket key …`, the server's side of your
// backup key: `key` answers its public half, `key set` and `key confirm`
// read one from stdin, `key copy` takes the copy that proves it, and
// `key send` writes that copy to stdout as it lies in the bucket, or a
// fresh one when --copy names none.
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
		// stdout is raw here (see here): the copy leaves byte for byte.
		return daemon.SendCopyHere(ctx, daemon.StateDir(), daemon.KeyCopy{App: app, Database: *database, Copy: *copy}, stdout)
	}
	return usageError("usage: here bucket key [set|confirm|copy|send]")
}

// setBucket is `moin backups set --server <server> --bucket <name>`. On
// a terminal it asks for what no flag gave, and always for the secret
// key, which a script pipes in. The server keeps the bucket only when a
// test file went in and out. public, from --public-key, is your backup
// key for it, so a script sets both in one call. Else a server without a
// backup key of yours gets one, shown once on a terminal (newBackupKey).
func setBucket(ctx context.Context, flags *flagSet, server string, bucket daemon.Bucket, public string, stdin io.Reader, stdout io.Writer) error {
	if err := checkPublicKey(server, public); err != nil {
		return err
	}
	has, err := backupKey(ctx, server)
	if err != nil {
		return err
	}
	if public != "" && has != nil {
		// Asked before anything changes: no is no, for the bucket too.
		if err := confirm(stdin, stdout, flags.yes(), replaceKey(server)); err != nil {
			return err
		}
	}
	if isTerminal(stdin) {
		err = askBucket(&bucket, stdin, stdout)
	} else {
		bucket.SecretKey, err = readLine(stdin)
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
	// Every copy is encrypted: a server that has no backup key of yours
	// gets one now. A new key is shown only on a terminal.
	if has != nil {
		return nil
	}
	if !shows(stdin, stdout) {
		fmt.Fprintln(stdout, style.Warning.Render("!")+" No backup key of yours yet: when "+server+" is gone, nobody can read its copies.")
		hint(stdout, "Make one on a terminal with", build.Name+" backups set --server "+server+" --new-key")
		hint(stdout, "Or give one you have:", build.Name+" backups set --server "+server+" --public-key <age1pq1…>")
		return nil
	}
	return newBackupKey(ctx, server, "", stdin, stdout)
}

// printLock says whether the bucket refused to delete a fresh object: a
// locked bucket keeps the copies, also from a hacked server. An unlocked
// one is no failure, only less safe.
func printLock(w io.Writer, locked bool) {
	if locked {
		fmt.Fprintln(w, style.Success.Render(style.SymbolDone)+" Locked: a hacked server can't delete your copies.")
		return
	}
	fmt.Fprintln(w, style.Warning.Render("!")+" Not locked: a hacked server could delete your copies.")
	fmt.Fprintln(w, "  "+style.Muted.Render("Turn on a lock: https://moin.run/docs/backups#lock-your-bucket"))
}

// askBucket asks on a terminal for what the flags left empty, and for the
// secret key without showing it.
func askBucket(bucket *daemon.Bucket, stdin io.Reader, stdout io.Writer) error {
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
		answer, err := ask(stdin, stdout, q.question, "")
		if err != nil {
			return err
		}
		*q.value = answer
	}
	fmt.Fprint(stdout, style.Warning.Render("?")+" Secret key: ")
	secret, err := readSecret(stdin)
	fmt.Fprintln(stdout)
	bucket.SecretKey = secret
	return err
}

// alerts is `moin alerts`, where each server sends its alerts, --server
// narrows it to one, and `moin alerts add|rm|test --server <server>`.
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
			// JSON says [] for none, never null.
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
		fmt.Fprintln(stdout, "No servers yet.")
		hint(stdout, "Add one:", build.Name+" servers add <user@host>")
		return nil
	}
	for _, each := range list {
		fmt.Fprintln(stdout, style.Bold.Render(each.Server))
		if len(each.Alerts) == 0 {
			fmt.Fprintln(stdout, "  "+style.Muted.Render("Alerts nobody yet: what goes wrong only shows in its log."))
		}
		for index, name := range each.Alerts {
			fmt.Fprintln(stdout, "  "+style.Muted.Render(strconv.Itoa(index+1))+"  "+name)
		}
	}
	hint(stdout, "Add one with", build.Name+" alerts add telegram --server "+listedServer(list[0].Server, len(list)))
	return nil
}

// serverAlerts is where one server sends its alerts, numbered from 1 in
// this order, for `moin alerts`.
type serverAlerts struct {
	Server string   `json:"server"`
	Alerts []string `json:"alerts"`
}

// addAlert is `moin alerts add <kind> --server <server>`: telegram with --token and
// --chat-id; slack, discord or webhook with --url; email with --to, --smtp
// and --user. On a terminal it asks for what is missing, the kind too. The
// password of
// an email is asked without showing it, or read from stdin: never a
// flag, which would stay in your shell's history. The server sends a test
// alert first and keeps the destination only when that went out. A
// webhook gets a secret that signs every post, shown here once.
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
	server, rest, err := serverFlags(flags, 1)
	if err != nil {
		return err
	}
	if len(rest) == 1 {
		destination.Kind = rest[0]
	}
	if isTerminal(stdin) {
		err = askAlert(&destination, stdin, stdout)
	} else {
		err = checkAlert(destination)
	}
	if err != nil {
		return err
	}
	if destination.Kind == "email" {
		password, err := askSecret(stdin, stdout, "Password of "+destination.User+" at "+destination.SMTP+":", "password")
		if err != nil {
			return err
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

// alertKinds are where alerts can go.
var alertKinds = []string{"telegram", "slack", "discord", "webhook", "email"}

// alertValue is one value an alert needs, by the name of its flag.
type alertValue struct {
	flag  string
	value *string
}

// alertValues are the values the kind of destination needs.
func alertValues(destination *alert.Destination) []alertValue {
	switch destination.Kind {
	case "telegram":
		return []alertValue{{"token", &destination.Token}, {"chat-id", &destination.ChatID}}
	case "email":
		return []alertValue{{"to", &destination.To}, {"smtp", &destination.SMTP}, {"user", &destination.User}}
	}
	return []alertValue{{"url", &destination.URL}}
}

// checkAlert fails without a terminal for what is missing, naming the
// flag to pass.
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

// askAlert asks on a terminal for the kind and the values the flags left
// out. An email may name who it is from; Enter skips that.
func askAlert(destination *alert.Destination, stdin io.Reader, stdout io.Writer) error {
	if destination.Kind == "" {
		kind, err := pick(stdin, stdout, "Where do alerts go?", alertKinds, "")
		if err != nil {
			return err
		}
		destination.Kind = kind
	}
	if !slices.Contains(alertKinds, destination.Kind) {
		return fmt.Errorf("alerts go to %s, not %s", strings.Join(alertKinds, ", "), destination.Kind)
	}
	for _, each := range alertValues(destination) {
		if *each.value != "" {
			continue
		}
		answer, err := ask(stdin, stdout, "The "+each.flag+" for "+destination.Kind+":", "")
		if err != nil {
			return err
		}
		if answer == "" {
			return fmt.Errorf("no %s, nothing changed", each.flag)
		}
		*each.value = answer
	}
	if destination.Kind == "email" && destination.From == "" {
		from, err := ask(stdin, stdout, "From address, Enter skips:", "")
		if err != nil {
			return err
		}
		destination.From = from
	}
	return nil
}

// askSecret asks for a password or token without showing it on a
// terminal, or reads it as one line from a pipe. name says what it is in
// the error when there is none.
func askSecret(stdin io.Reader, stdout io.Writer, question, name string) (string, error) {
	if isTerminal(stdin) {
		fmt.Fprint(stdout, style.Warning.Render("?")+" "+question+" ")
	}
	secret, err := readSecret(stdin)
	if isTerminal(stdin) {
		fmt.Fprintln(stdout)
	}
	if err != nil {
		return "", err
	}
	if secret == "" {
		return "", fmt.Errorf("no %s, nothing changed. Type it when asked, or pipe it in", name)
	}
	return secret, nil
}

// removeAlert is `moin alerts rm <n> --server <server>`, n as `moin alerts` lists it.
func removeAlert(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("alerts rm", "alerts rm <n> --server <server> [--yes]").withServer().withYes()
	if err := flags.parse(args); err != nil {
		return err
	}
	server, rest, err := serverFlags(flags, 1)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return flags.wrong()
	}
	number := rest[0]
	if err := confirm(stdin, stdout, flags.yes(), fmt.Sprintf("Remove alert %s from %s?", number, server)); err != nil {
		return err
	}
	if err := sshRun(ctx, server, hereLine("alerts", "rm", number), nil, io.Discard, os.Stderr); err != nil {
		return err
	}
	done(stdout, "Removed alert %s from %s", number, server)
	return nil
}

// testAlerts is `moin alerts test --server <server>`: a test alert to everyone.
func testAlerts(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("alerts test", "alerts test --server <server>").withServer()
	if err := flags.parse(args); err != nil {
		return err
	}
	server, _, err := serverFlags(flags, 0)
	if err != nil {
		return err
	}
	if err := sshRun(ctx, server, hereLine("alerts", "test"), nil, io.Discard, os.Stderr); err != nil {
		return err
	}
	done(stdout, "A test alert went out from %s", server)
	return nil
}

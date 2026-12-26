package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"syscall"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
)

type onServerFlags struct {
	*flag.FlagSet
	usage string
}

func newOnServerFlags(name, usage string) *onServerFlags {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	return &onServerFlags{FlagSet: flags, usage: build.Name + " " + usage}
}

func (f *onServerFlags) parse(args []string) error {
	if err := parseAnywhere(f.FlagSet, args); err != nil {
		return usageError(fmt.Sprintf("%s. Usage: `%s`", err, f.usage))
	}
	return nil
}

func (f *onServerFlags) wrong() error {
	return usageError(fmt.Sprintf("usage: `%s`", f.usage))
}

func (f *onServerFlags) oneArg() (string, error) {
	if f.NArg() != 1 {
		return "", f.wrong()
	}
	return f.Arg(0), nil
}

func onServer(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) (err error) {
	if len(args) == 0 {
		return errors.New(build.Name + " on-server runs on a server, for the CLI on your computer")
	}
	signal.Ignore(syscall.SIGPIPE)
	stdout = raw(stdout)
	daemon.LogToJournal()
	dir := daemon.StateDir()
	log := os.Stderr
	verb, args := args[0], args[1:]
	defer func() { recordOnServerAudit(ctx, dir, verb, args, err) }()
	switch verb {
	case "apps":
		return printJSON(stdout, daemon.StatusOnServer(ctx, dir))
	case "top":
		return printJSON(stdout, daemon.TopOnServer(ctx, dir))
	case "history":
		return onServerHistory(dir, args, stdout)
	case "preview":
		return onServerPreview(ctx, dir, args, stdin, stdout)
	case "deploy":
		return onServerDeploy(ctx, dir, args, stdin, stdout)
	case "rollback":
		return onServerRollback(ctx, dir, args, log, stdout)
	case "deploys":
		return onServerDeploys(dir, args, stdout)
	case "rollback-deploys", "restart", "start", "stop", "rm", "compose", "setup", "backup":
		return onServerAppAction(ctx, dir, verb, args, log, stdout)
	case "logs":
		return onServerLogs(ctx, dir, args, stdout)
	case "exec":
		return onServerExec(ctx, dir, args, stdin, stdout)
	case "env":
		return onServerEnv(ctx, dir, args, stdin, stdout)
	case "domains":
		return onServerDomains(dir, args, stdout)
	case "networks":
		return onServerNetworks(ctx, dir, args, stdout)
	case "keys":
		return onServerKeys(args, stdin, stdout)
	case "update-app":
		return onServerUpdateApp(ctx, dir, args, log, stdout)
	case "backups":
		return onServerBackups(ctx, dir, args, stdout)
	case "schedule":
		return onServerSchedule(args, stdout)
	case "restore":
		return onServerRestore(ctx, dir, args, stdin, log, stdout)
	case "cloud-restore":
		return onServerCloudRestore(ctx, dir, args, stdin, stdout)
	case "bucket":
		return onServerBucket(ctx, args, stdin, stdout)
	case "alerts":
		return onServerAlerts(ctx, args, stdin, stdout)
	case "cloud":
		return onServerCloud(ctx, dir, args, stdin, stdout)
	case "tailnet":
		return onServerTailnet(ctx, args, stdin, stdout)
	case "secure":
		return onServerSecure(ctx, args, stdin, stdout)
	case "follow":
		return onServerFollow(ctx, args, stdin, stdout)
	case "registry":
		return onServerRegistry(ctx, args, stdin, stdout)
	case "password":
		return onServerPassword(dir, args, stdin, stdout)
	case "sql":
		return onServerSQL(ctx, dir, args, stdin, stdout)
	}
	return fmt.Errorf("%s on this server does not know `on-server %s`: put the CLI's version here with `%s server update --server <server>`", build.Name, verb, build.Name)
}

func onServerAppAction(ctx context.Context, dir, verb string, args []string, log, stdout io.Writer) error {
	app, err := onServerApp(newOnServerFlags("on-server "+verb, "on-server "+verb+" <name>"), args)
	if err != nil {
		return err
	}
	switch verb {
	case "rollback-deploys":
		value, err := daemon.RollbackDeploysOnServer(dir, app)
		return respond(stdout, value, err)
	case "restart", "start":
		value, err := daemon.ApplyOnServer(ctx, dir, app, log)
		return respond(stdout, value, err)
	case "stop":
		return daemon.StopOnServer(ctx, dir, app)
	case "rm":
		value, err := daemon.RemoveOnServer(ctx, dir, app)
		return respond(stdout, value, err)
	case "compose":
		value, err := daemon.ComposeOnServer(dir, app)
		return respond(stdout, value, err)
	case "setup":
		return daemon.SetUpOnServer(ctx, app)
	case "backup":
		value, err := daemon.BackupOnServer(ctx, dir, app, log)
		return respond(stdout, value, err)
	}
	return nil
}

func onServerRollback(ctx context.Context, dir string, args []string, log, stdout io.Writer) error {
	flags := newOnServerFlags("on-server rollback", "on-server rollback <app> [--to 3]")
	to := flags.Int("to", 0, "the deploy")
	app, err := onServerApp(flags, args)
	if err != nil {
		return err
	}
	value, err := daemon.RollbackOnServer(ctx, dir, app, *to, log)
	return respond(stdout, value, err)
}

func onServerLogs(ctx context.Context, dir string, args []string, stdout io.Writer) error {
	flags := newOnServerFlags("on-server logs", "on-server logs <app> [--tail 200] [--follow]")
	tail := flags.Int("tail", 200, "lines")
	follow := flags.Bool("follow", false, "follow")
	app, err := onServerApp(flags, args)
	if err != nil {
		return err
	}
	return daemon.LogsOnServer(ctx, dir, app, *tail, *follow, stdout)
}

func onServerUpdateApp(ctx context.Context, dir string, args []string, log, stdout io.Writer) error {
	flags := newOnServerFlags("on-server update-app", "on-server update-app <app> [--version <version>]")
	version := flags.String("version", "", "the version, like 2.15.1")
	app, err := onServerApp(flags, args)
	if err != nil {
		return err
	}
	value, err := daemon.UpdateAppOnServer(ctx, dir, app, *version, log)
	return respond(stdout, value, err)
}

func onServerBackups(ctx context.Context, dir string, args []string, stdout io.Writer) error {
	flags := newOnServerFlags("on-server backups", "on-server backups <app> [--from <server>]")
	from := flags.String("from", "", "another server's backups")
	app, err := onServerApp(flags, args)
	if err != nil {
		return err
	}
	value, err := daemon.BackupsOnServer(ctx, dir, app, *from)
	return respond(stdout, value, err)
}

func onServerSchedule(args []string, stdout io.Writer) error {
	flags := newOnServerFlags("on-server schedule", "on-server schedule <app> [--every 1h] [--keep 7d] [--files on|off]")
	var set daemon.Schedule
	flags.StringVar(&set.Every, "every", "", "a backup this often")
	flags.StringVar(&set.Keep, "keep", "", "each kept this long")
	files := flags.String("files", "", "back up app files and volumes")
	app, err := onServerApp(flags, args)
	if err != nil {
		return err
	}
	if *files == "" {
		value, err := daemon.ScheduleOnServer(app, set)
		return respond(stdout, value, err)
	}
	if *files != "on" && *files != "off" {
		return flags.wrong()
	}
	if set.Every != "" || set.Keep != "" {
		if _, err := daemon.ScheduleOnServer(app, set); err != nil {
			return err
		}
	}
	value, err := daemon.SetBackupFilesOnServer(app, *files == "on")
	return respond(stdout, value, err)
}

func onServerRestore(ctx context.Context, dir string, args []string, stdin io.Reader, log, stdout io.Writer) error {
	flags := newOnServerFlags("on-server restore", "on-server restore <app> --to <backup|time|undo-…> [--db <name>] [--from <server>] [--key-stdin]")
	to := flags.String("to", "", "what to go back to")
	database := flags.String("db", "", "the database")
	from := flags.String("from", "", "another server's backups")
	keyOnStdin := flags.Bool("key-stdin", false, "your backup key comes on stdin")
	app, err := onServerApp(flags, args)
	if err != nil {
		return err
	}
	restore := daemon.Restore{App: app, To: *to, Database: *database, From: *from}
	if *keyOnStdin {
		if restore.Key, err = readLine(stdin); err != nil {
			return err
		}
	}
	value, err := daemon.RestoreOnServer(ctx, dir, restore, log)
	return respond(stdout, value, err)
}

func onServerDeploy(ctx context.Context, dir string, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newOnServerFlags("on-server deploy", "on-server deploy <app> [--folder <folder>] [--image <image>] [--catalog <name> [--domain <domain>]] [--no-backup] [--message <message>]")
	noBackup := flags.Bool("no-backup", false, "no backup of the databases before it")
	folder := flags.String("folder", "", "the folder of the repo the source comes from")
	image := flags.String("image", "", "a loaded image")
	catalogApp := flags.String("catalog", "", "an app of the catalog")
	domain := flags.String("domain", "", "the catalog app's domain")
	message := flags.String("message", "", "the first line of the commit's message")
	app, err := onServerApp(flags, args)
	if err != nil {
		return err
	}
	deploy := daemon.Deploy{App: app, Folder: *folder, Message: *message, Image: *image, Catalog: *catalogApp, Domain: *domain, NoBackup: *noBackup}
	if *catalogApp == "" {
		deploy.Source = stdin
	}
	value, err := daemon.DeployOnServer(ctx, dir, deploy, os.Stderr)
	return respond(stdout, value, err)
}

func onServerExec(ctx context.Context, dir string, args []string, stdin io.Reader, stdout io.Writer) error {
	own, command := args, []string(nil)
	if cut := slices.Index(args, "--"); cut >= 0 {
		own, command = args[:cut], args[cut+1:]
	}
	flags := newOnServerFlags("on-server exec", "on-server exec <app> [--service web] [--tty] -- <command>")
	service := flags.String("service", "", "the service")
	tty := flags.Bool("tty", false, "a terminal")
	app, err := onServerApp(flags, own)
	if err != nil {
		return err
	}
	err = daemon.ExecOnServer(ctx, dir, app, *service, *tty, command, stdin, stdout, os.Stderr)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 {
		return exitCode(exit.ExitCode())
	}
	if errors.Is(err, daemon.ErrNoApp) {
		return fmt.Errorf("there is no app %s on this server", app)
	}
	return err
}

func onServerEnv(ctx context.Context, dir string, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 3 && args[0] == "set" {
		value, err := readEnvInput(stdin, "the value of "+args[2])
		if err != nil {
			return err
		}
		saved, err := daemon.SetEnvVarOnServer(dir, args[1], args[2], value)
		return respond(stdout, saved, err)
	}
	if len(args) == 2 && args[0] == "set-file" {
		text, err := readEnvInput(stdin, "the env file")
		if err != nil {
			return err
		}
		saved, err := daemon.SetEnvOnServer(dir, args[1], text)
		return respond(stdout, saved, err)
	}
	if len(args) == 3 && args[0] == "rm" {
		saved, err := daemon.RemoveEnvVarOnServer(dir, args[1], args[2])
		return respond(stdout, saved, err)
	}
	if len(args) != 1 {
		return usageError("usage: on-server env <app> | set <app> <NAME> | set-file <app> | rm <app> <NAME>")
	}
	value, err := daemon.EnvNamesOnServer(dir, args[0])
	return respond(stdout, value, err)
}

func readEnvInput(stdin io.Reader, what string) (string, error) {
	body, err := io.ReadAll(io.LimitReader(stdin, 1<<20+1))
	if err != nil {
		return "", err
	}
	if len(body) > 1<<20 {
		return "", fmt.Errorf("%s is more than 1 MB, nothing changed", what)
	}
	return string(body), nil
}

func onServerDomains(dir string, args []string, stdout io.Writer) error {
	if (len(args) == 3 || len(args) == 4) && args[0] == "add" {
		service := ""
		if len(args) == 4 {
			service = args[3]
		}
		value, err := daemon.AddDomainOnServer(dir, args[1], args[2], service)
		return respond(stdout, value, err)
	}
	if len(args) == 3 && args[0] == "rm" {
		value, err := daemon.RemoveDomainOnServer(dir, args[1], args[2])
		return respond(stdout, value, err)
	}
	if len(args) != 1 {
		return usageError("usage: on-server domains <app> | add <app> <domain> [service] | rm <app> <domain>")
	}
	value, err := daemon.DomainsOnServer(dir, args[0])
	return respond(stdout, value, err)
}

func onServerNetworks(ctx context.Context, dir string, args []string, stdout io.Writer) error {
	if (len(args) == 3 || len(args) == 4) && (args[0] == "add" || args[0] == "rm") {
		service := ""
		if len(args) == 4 {
			service = args[3]
		}
		value, err := daemon.ChangeNetworkOnServer(ctx, dir, args[0] == "add", args[1], args[2], service)
		return respond(stdout, value, err)
	}
	if len(args) != 0 {
		return usageError("usage: on-server networks | add <app> <name> [service] | rm <app> <name> [service]")
	}
	value, err := daemon.NetworksOnServer(dir)
	return respond(stdout, value, err)
}

func onServerKeys(args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		value, err := daemon.KeysOnServer()
		return respond(stdout, value, err)
	}
	switch args[0] {
	case "set":
		return onServerAddKey(args[1:], stdin, stdout)
	case "rm":
		return onServerRemoveKey(args[1:], stdout)
	}
	return usageError("usage: on-server keys | set --name <name> | rm <name|fingerprint>")
}

func onServerAddKey(args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newOnServerFlags("on-server keys set", "on-server keys set --name <name>")
	name := flags.String("name", "", "the key's name")
	if err := flags.parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return flags.wrong()
	}
	line, err := io.ReadAll(io.LimitReader(stdin, 64<<10+1))
	if err != nil {
		return err
	}
	if len(line) > 64<<10 {
		return errors.New("more than 64 KiB on stdin: that is not a public SSH key")
	}
	value, err := daemon.AddKeyOnServer(string(line), *name)
	return respond(stdout, value, err)
}

func onServerRemoveKey(args []string, stdout io.Writer) error {
	flags := newOnServerFlags("on-server keys rm", "on-server keys rm <name|fingerprint>")
	name, err := onServerApp(flags, args)
	if err != nil {
		return err
	}
	value, err := daemon.RemoveKeyOnServer(name)
	return respond(stdout, value, err)
}

func onServerApp(flags *onServerFlags, args []string) (string, error) {
	if err := flags.parse(args); err != nil {
		return "", err
	}
	return flags.oneArg()
}

func respond(stdout io.Writer, value any, err error) error {
	if err != nil {
		return err
	}
	return printJSON(stdout, value)
}

func onServerBucket(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		bucket, err := daemon.BucketOnServer()
		return respond(stdout, bucket, err)
	}
	if args[0] == "key" {
		return onServerBucketKey(ctx, args[1:], stdin, stdout)
	}
	if len(args) == 1 && args[0] == "check" {
		check, err := daemon.CheckBucketOnServer(ctx, daemon.StateDir())
		return respond(stdout, check, err)
	}
	if len(args) != 1 || args[0] != "set" {
		return usageError("usage: on-server bucket [check|set]")
	}
	var bucket daemon.Bucket
	if err := json.NewDecoder(io.LimitReader(stdin, 64<<10)).Decode(&bucket); err != nil {
		return fmt.Errorf("read the bucket: %w", err)
	}
	saved, err := daemon.SetBucketOnServer(ctx, bucket)
	return respond(stdout, saved, err)
}

func onServerAlerts(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	switch {
	case len(args) == 0:
		names, err := daemon.AlertsOnServer()
		return respond(stdout, names, err)
	case len(args) == 1 && args[0] == "add":
		var destination alert.Destination
		if err := json.NewDecoder(io.LimitReader(stdin, 64<<10)).Decode(&destination); err != nil {
			return fmt.Errorf("read the alert: %w", err)
		}
		return daemon.AddAlertOnServer(ctx, destination)
	case len(args) == 2 && args[0] == "rm":
		number, err := strconv.Atoi(args[1])
		if err != nil {
			return fmt.Errorf("%q is not the number of an alert: see them with `%s alert --server <server>`", args[1], build.Name)
		}
		return daemon.RemoveAlertOnServer(number)
	}
	return usageError("usage: on-server alerts [add | rm <n>]")
}

func onServerCloud(ctx context.Context, dir string, args []string, stdin io.Reader, stdout io.Writer) error {
	switch {
	case len(args) == 1 && args[0] == "connect":
		var cloud daemon.Cloud
		if err := json.NewDecoder(io.LimitReader(stdin, 64<<10)).Decode(&cloud); err != nil {
			return fmt.Errorf("read the address and token of %s cloud: %w", build.Name, err)
		}
		return daemon.ConnectCloudOnServer(ctx, dir, cloud)
	case len(args) == 1 && args[0] == "disconnect":
		return daemon.DisconnectCloudOnServer()
	}
	return usageError("usage: on-server cloud [connect | disconnect]")
}

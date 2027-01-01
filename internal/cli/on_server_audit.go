package cli

import (
	"context"
	"errors"
	"flag"
	"io"
	"strconv"
	"strings"

	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/protocol"
)

const auditErrorLimit = 200

func recordOnServerAudit(ctx context.Context, dir, verb string, args []string, err error) {
	app, action, detail, mutates := auditCall(verb, args)
	if !mutates {
		return
	}
	var usage usageError
	if errors.As(err, &usage) {
		return
	}
	daemon.RecordHistory(dir, daemon.ResolveActor(ctx), app, action, detail, auditError(verb, err))
}

func auditError(verb string, err error) error {
	if err == nil {
		return nil
	}
	switch verb {
	case "env", "password", "bucket", "alerts", "registry", "git", "cloud", "cloud-restore", "restore", "tailnet", "secure":
		return errors.New("failed")
	}
	msg := strings.TrimSpace(err.Error())
	runes := []rune(msg)
	if len(runes) > auditErrorLimit {
		msg = string(runes[:auditErrorLimit])
	}
	return errors.New(msg)
}

func auditCall(verb string, args []string) (app, action, detail string, mutates bool) {
	switch verb {
	case "deploy":
		return auditDeploy(args)
	case "rollback":
		return auditRollback(args)
	case "restart", "start", "stop", "rm", "backup":
		return auditSimpleApp(verb, args)
	case "env":
		return auditEnv(args)
	case "password":
		return auditPassword(args)
	case "restore":
		return auditRestore(args)
	case "cloud-restore":
		return auditCloudRestore(args)
	case "bucket":
		return auditBucket(args)
	case "keys":
		return auditKeys(args)
	case "alerts":
		return auditAlerts(args)
	case "registry":
		return auditRegistry(args)
	case "git":
		return auditGit(args)
	case "cloud":
		return auditCloud(args)
	case "secure":
		return auditSecure(args)
	case "tailnet":
		return auditTailnet(args)
	case "setup":
		flags := auditFlags()
		_ = parseAnywhere(flags, args)
		return "", "setup", firstArg(flags), true
	}
	return "", "", "", false
}

func auditDeploy(args []string) (string, string, string, bool) {
	flags := auditFlags()
	flags.Bool("no-backup", false, "")
	folder := flags.String("folder", "", "")
	followed := flags.Bool("followed", false, "")
	flags.String("tree", "", "")
	flags.String("manifest", "", "")
	flags.String("message", "", "")
	flags.String("tag", "", "")
	_ = parseAnywhere(flags, args)
	detail := *folder
	if *followed {
		detail = "followed"
	}
	return firstArg(flags), "deploy", detail, true
}

func auditRollback(args []string) (string, string, string, bool) {
	flags := auditFlags()
	to := flags.Int("to", 0, "")
	_ = parseAnywhere(flags, args)
	detail := ""
	if *to > 0 {
		detail = "to v" + strconv.Itoa(*to)
	}
	return firstArg(flags), "rollback", detail, true
}

func auditSimpleApp(verb string, args []string) (string, string, string, bool) {
	flags := auditFlags()
	_ = parseAnywhere(flags, args)
	return firstArg(flags), verb, "", true
}

func auditEnv(args []string) (string, string, string, bool) {
	switch sub := argAt(args, 0); sub {
	case "set", "rm":
		key, _, _ := strings.Cut(argAt(args, 2), "=")
		return argAt(args, 1), "env " + sub, key, true
	case "set-file":
		return argAt(args, 1), "env set-file", "", true
	}
	return "", "", "", false
}

func auditPassword(args []string) (string, string, string, bool) {
	switch argAt(args, 0) {
	case "set":
		flags := auditFlags()
		user := flags.String("user", "", "")
		_ = parseAnywhere(flags, args[1:])
		return firstArg(flags), "password set", *user, true
	case "rm":
		flags := auditFlags()
		_ = parseAnywhere(flags, args[1:])
		return firstArg(flags), "password rm", "", true
	}
	return "", "", "", false
}

func auditRestore(args []string) (string, string, string, bool) {
	flags := auditFlags()
	to := flags.String("to", "", "")
	database := flags.String("db", "", "")
	from := flags.String("from", "", "")
	flags.Bool("key-stdin", false, "")
	_ = parseAnywhere(flags, args)
	var parts []string
	if *to != "" {
		parts = append(parts, "to "+*to)
	}
	if *database != "" {
		parts = append(parts, "db "+*database)
	}
	if *from != "" {
		parts = append(parts, "from "+*from)
	}
	return firstArg(flags), "restore", strings.Join(parts, " "), true
}

func auditCloudRestore(args []string) (string, string, string, bool) {
	app := argAt(args, 0)
	if !protocol.ValidName(app) {
		app = ""
	}
	return app, "cloud-restore", "", true
}

func auditBucket(args []string) (string, string, string, bool) {
	switch argAt(args, 0) {
	case "set":
		return "", "bucket set", "", true
	case "key":
		sub := argAt(args, 1)
		if sub == "set" || sub == "confirm" || sub == "backup" {
			return "", "bucket key " + sub, "", true
		}
	}
	return "", "", "", false
}

func auditKeys(args []string) (string, string, string, bool) {
	switch argAt(args, 0) {
	case "set":
		flags := auditFlags()
		name := flags.String("name", "", "")
		_ = parseAnywhere(flags, args[1:])
		return "", "key add", *name, true
	case "rm":
		flags := auditFlags()
		_ = parseAnywhere(flags, args[1:])
		return "", "key rm", firstArg(flags), true
	}
	return "", "", "", false
}

func auditAlerts(args []string) (string, string, string, bool) {
	switch argAt(args, 0) {
	case "add":
		return "", "alert add", "", true
	case "rm":
		return "", "alert rm", argAt(args, 1), true
	}
	return "", "", "", false
}

func auditRegistry(args []string) (string, string, string, bool) {
	switch argAt(args, 0) {
	case "set":
		return "", "registry add", "", true
	case "rm":
		return "", "registry rm", argAt(args, 1), true
	}
	return "", "", "", false
}

func auditGit(args []string) (string, string, string, bool) {
	switch argAt(args, 0) {
	case "set":
		return "", "git add", argAt(args, 1), true
	case "rm":
		return "", "git rm", argAt(args, 1), true
	}
	return "", "", "", false
}

func auditCloud(args []string) (string, string, string, bool) {
	sub := argAt(args, 0)
	if sub == "connect" || sub == "disconnect" {
		return "", "cloud " + sub, "", true
	}
	return "", "", "", false
}

func auditSecure(args []string) (string, string, string, bool) {
	if len(args) == 1 && args[0] == "confirm" {
		return "", "secure confirm", "", true
	}
	if len(args) == 0 {
		return "", "secure", "", true
	}
	return "", "", "", false
}

func auditTailnet(args []string) (string, string, string, bool) {
	if argAt(args, 0) == "up" {
		return "", "tailnet join", "", true
	}
	return "", "", "", false
}

func auditFlags() *flag.FlagSet {
	flags := flag.NewFlagSet("audit", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	return flags
}

func argAt(args []string, i int) string {
	if i < len(args) {
		return args[i]
	}
	return ""
}

func firstArg(flags *flag.FlagSet) string {
	if flags.NArg() > 0 {
		return flags.Arg(0)
	}
	return ""
}

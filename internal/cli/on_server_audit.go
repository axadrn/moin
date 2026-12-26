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
	case "sql", "env", "password", "bucket", "alerts", "registry", "cloud", "cloud-restore", "restore", "tailnet", "secure":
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
	case "update-app":
		return auditUpdateApp(args)
	case "env":
		return auditEnv(args)
	case "domains":
		return auditSubTarget("domain", args, "add", "rm")
	case "networks":
		return auditSubTarget("network", args, "add", "rm")
	case "password":
		return auditPassword(args)
	case "follow":
		return auditSubApp("follow", args)
	case "preview":
		return auditPreview(args)
	case "schedule":
		return auditSchedule(args)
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
	case "cloud":
		return auditCloud(args)
	case "secure":
		return auditSecure(args)
	case "tailnet":
		return auditTailnet(args)
	case "sql":
		return auditSQL(args)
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
	image := flags.String("image", "", "")
	catalogApp := flags.String("catalog", "", "")
	domain := flags.String("domain", "", "")
	flags.String("message", "", "")
	_ = parseAnywhere(flags, args)
	detail := deployAuditDetail(*catalogApp, *domain, *image, *folder)
	return firstArg(flags), "deploy", detail, true
}

func deployAuditDetail(catalogApp, domain, image, folder string) string {
	if catalogApp != "" && domain != "" {
		return catalogApp + " " + domain
	}
	if catalogApp != "" {
		return catalogApp
	}
	if image != "" {
		return image
	}
	return folder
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

func auditUpdateApp(args []string) (string, string, string, bool) {
	flags := auditFlags()
	version := flags.String("version", "", "")
	_ = parseAnywhere(flags, args)
	return firstArg(flags), "update-app", *version, true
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

func auditSubTarget(noun string, args []string, allowed ...string) (string, string, string, bool) {
	sub := argAt(args, 0)
	for _, verb := range allowed {
		if sub == verb {
			return argAt(args, 1), noun + " " + sub, argAt(args, 2), true
		}
	}
	return "", "", "", false
}

func auditSubApp(noun string, args []string) (string, string, string, bool) {
	sub := argAt(args, 0)
	if sub == "set" || sub == "rm" {
		return argAt(args, 1), noun + " " + sub, "", true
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

func auditPreview(args []string) (string, string, string, bool) {
	switch argAt(args, 0) {
	case "set":
		return argAt(args, 1), "preview add", "", true
	case "rm":
		return argAt(args, 1), "preview rm", "", true
	}
	return "", "", "", false
}

func auditSchedule(args []string) (string, string, string, bool) {
	flags := auditFlags()
	every := flags.String("every", "", "")
	keep := flags.String("keep", "", "")
	files := flags.String("files", "", "")
	_ = parseAnywhere(flags, args)
	if *every == "" && *keep == "" && *files == "" {
		return "", "", "", false
	}
	var parts []string
	if *every != "" {
		parts = append(parts, "every "+*every)
	}
	if *keep != "" {
		parts = append(parts, "keep "+*keep)
	}
	if *files != "" {
		parts = append(parts, "files "+*files)
	}
	return firstArg(flags), "schedule", strings.Join(parts, " "), true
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

func auditSQL(args []string) (string, string, string, bool) {
	flags := auditFlags()
	database := flags.String("db", "", "")
	flags.Int("limit", 0, "")
	flags.Bool("tables", false, "")
	write := flags.Bool("write", false, "")
	flags.Bool("no-backup", false, "")
	_ = parseAnywhere(flags, args)
	if !*write {
		return "", "", "", false
	}
	return firstArg(flags), "sql write", *database, true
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

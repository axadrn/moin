package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"regexp"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

type clickhouseEngine struct {
	overLive
}

func newClickhouseEngine(b *backups, app string, database protocol.Database) *clickhouseEngine {
	e := &clickhouseEngine{}
	e.overLive = overLive{b: b, app: app, database: database, db: e, ending: ".zip"}
	return e
}

type clickhouseTarget struct {
	container string
}

const clickhouseOwn = `'system', 'INFORMATION_SCHEMA', 'information_schema'`

func (e *clickhouseEngine) target(ctx context.Context) (clickhouseTarget, error) {
	container, err := e.b.apps.serviceContainer(ctx, e.app, e.database.Service, "ClickHouse")
	return clickhouseTarget{container: container}, err
}

func (t clickhouseTarget) sql(ctx context.Context, statements string) (string, error) {
	command := exec.CommandContext(ctx, "docker", "exec", "-i", t.container, "clickhouse-client", "--database", "system", "--max_table_size_to_drop", "0", "--multiquery")
	var stdout, stderr bytes.Buffer
	command.Stdin, command.Stdout, command.Stderr = strings.NewReader(statements), &stdout, &stderr
	if err := command.Run(); err != nil {
		slog.Error("clickhouse: a statement failed", "stderr", stderr.String())
		if message := clickhouseError(stderr.String()); message != "" {
			return "", errors.New(message)
		}
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}

func (t clickhouseTarget) answers(ctx context.Context) bool {
	return exec.CommandContext(ctx, "docker", "exec", t.container, "clickhouse-client", "--database", "system", "-q", "SELECT 1").Run() == nil
}

var clickhouseErrorLine = regexp.MustCompile(`Code: (\d+)\..*\(([A-Z_]+)\)`)

func clickhouseError(stderr string) string {
	found := clickhouseErrorLine.FindStringSubmatch(stderr)
	switch {
	case found == nil:
		return ""
	case found[2] == "AUTHENTICATION_FAILED":
		return "ClickHouse did not let " + build.Name + " in: " + build.Name + " logs in with the CLICKHOUSE_USER and CLICKHOUSE_PASSWORD of the service"
	}
	return "ClickHouse error " + found[1] + " (" + found[2] + ")"
}

func clickhouseQuoted(name string) string {
	return "`" + strings.NewReplacer(`\`, `\\`, "`", "\\`").Replace(name) + "`"
}

func (t clickhouseTarget) backupFile(ctx context.Context) (name, file string, err error) {
	disk, err := t.sql(ctx, `SELECT path FROM system.disks WHERE name = 'default';`)
	if err != nil {
		return "", "", err
	}
	name = tempName(strings.ToLower(rand.Text()) + ".zip")
	return name, strings.TrimSuffix(disk, "/") + "/backups/" + name, nil
}

func (t clickhouseTarget) run(ctx context.Context, stdin io.Reader, stdout io.Writer, args ...string) error {
	command := exec.CommandContext(ctx, "docker", append([]string{"exec", "-i", t.container}, args...)...)
	var stderr bytes.Buffer
	command.Stdin, command.Stdout, command.Stderr = stdin, stdout, &stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("%s in the ClickHouse container: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func (e *clickhouseEngine) Backup(ctx context.Context, w io.Writer) error { return e.dump(ctx, w) }

func (e *clickhouseEngine) dump(ctx context.Context, w io.Writer) error {
	t, err := e.target(ctx)
	if err != nil {
		return err
	}
	name, file, err := t.backupFile(ctx)
	if err != nil {
		return err
	}
	defer t.run(context.WithoutCancel(ctx), nil, io.Discard, "rm", "-f", file)
	if _, err := t.sql(ctx, `BACKUP ALL EXCEPT DATABASES system, INFORMATION_SCHEMA, information_schema TO File('`+name+`');`); err != nil {
		return err
	}
	return t.run(ctx, nil, w, "cat", file)
}

func (t clickhouseTarget) load(ctx context.Context, zip io.Reader) error {
	name, file, err := t.backupFile(ctx)
	if err != nil {
		return err
	}
	defer t.run(context.WithoutCancel(ctx), nil, io.Discard, "rm", "-f", file)
	if err := t.run(ctx, zip, io.Discard, "sh", "-c", `mkdir -p "$(dirname "$1")" && cat > "$1" && chmod a+r "$1"`, "sh", file); err != nil {
		return err
	}
	_, err = t.sql(ctx, `RESTORE ALL FROM File('`+name+`');`)
	return err
}

func (t clickhouseTarget) databases(ctx context.Context) ([]string, error) {
	out, err := t.sql(ctx, `SELECT name FROM system.databases WHERE name NOT IN (`+clickhouseOwn+`) FORMAT TSVRaw;`)
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}

func (e *clickhouseEngine) replace(ctx context.Context, zip io.Reader) error {
	t, err := e.target(ctx)
	if err == nil {
		err = waitFor(ctx, t.container, t.answers)
	}
	if err != nil {
		return err
	}
	databases, err := t.databases(ctx)
	if err != nil {
		return err
	}
	drop := ""
	for _, name := range databases {
		drop += "DROP DATABASE IF EXISTS " + clickhouseQuoted(name) + " SYNC;\n"
	}
	if _, err := t.sql(ctx, drop); err != nil {
		return err
	}
	return t.load(ctx, zip)
}

func (e *clickhouseEngine) Size(ctx context.Context) (int64, error) {
	t, err := e.target(ctx)
	if err != nil {
		return 0, err
	}
	out, err := t.sql(ctx, `SELECT ifNull(sum(total_bytes), 0) FROM system.tables WHERE database NOT IN (`+clickhouseOwn+`);`)
	if err != nil {
		return 0, fmt.Errorf("see how big the database is: %w", err)
	}
	var size int64
	if _, err := fmt.Sscan(out, &size); err != nil {
		return 0, fmt.Errorf("see how big the database is: %w", err)
	}
	return size, nil
}

func (e *clickhouseEngine) Check(ctx context.Context, from source) error {
	t, err := e.target(ctx)
	if err == nil {
		err = e.b.apps.roomForCheck(ctx, 2*from.size)
	}
	if err != nil {
		return notChecked{err}
	}
	name, remove := e.b.apps.throwawayContainer(ctx, "check", e.app, e.database.Service)
	defer remove()
	check := clickhouseTarget{container: name}
	if err := e.b.apps.mirror(ctx, t.container, name, nil, check.answers); err != nil {
		return notChecked{fmt.Errorf("start a ClickHouse for the check: %w", err)}
	}
	if err := check.load(ctx, from.backup); err != nil {
		return err
	}
	return check.read(ctx)
}

func (t clickhouseTarget) read(ctx context.Context) error {
	out, err := t.sql(ctx, `SELECT database, name FROM system.tables WHERE database NOT IN (`+clickhouseOwn+`) AND (engine LIKE '%MergeTree' OR engine LIKE '%Log') FORMAT TSVRaw;`)
	if err != nil || out == "" {
		return err
	}
	read := ""
	for _, line := range strings.Split(out, "\n") {
		database, table, _ := strings.Cut(line, "\t")
		read += "SELECT count() FROM " + clickhouseQuoted(database) + "." + clickhouseQuoted(table) + " WHERE NOT ignore(*) FORMAT Null;\n"
	}
	_, err = t.sql(ctx, read)
	return err
}

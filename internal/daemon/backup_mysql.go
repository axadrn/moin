package daemon

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

type mysqlEngine struct {
	b        *backups
	app      string
	database protocol.Database
}

type mysqlTarget struct {
	container string
	database  string
	host      string
}

var (
	mysqlClient = [2]string{"mariadb", "mysql"}
	mysqlDump   = [2]string{"mariadb-dump", "mysqldump"}
)

const mysqlTool = `password="${MARIADB_ROOT_PASSWORD:-$MYSQL_ROOT_PASSWORD}"
for file in "$MARIADB_ROOT_PASSWORD_FILE" "$MYSQL_ROOT_PASSWORD_FILE"; do
	if [ -f "$file" ]; then password=$(cat "$file"); fi
done
if [ -n "$password" ]; then export MYSQL_PWD="$password"; fi
tool=$1
if ! command -v "$tool" >/dev/null; then tool=$2; fi
shift 2
exec "$tool" "$@"`

var mysqlName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_$-]{0,63}$`)

func (e *mysqlEngine) target(ctx context.Context) (mysqlTarget, error) {
	a, app, service := e.b.apps, e.app, e.database.Service
	container, err := a.serviceContainer(ctx, app, service, "MySQL")
	if err != nil {
		return mysqlTarget{}, err
	}
	envJSON, err := a.output(ctx, "docker", "inspect", "-f", "{{json .Config.Env}}", container)
	if err != nil {
		return mysqlTarget{}, err
	}
	var env []string
	_ = json.Unmarshal([]byte(envJSON), &env)
	name := mysqlDatabase(env)
	if name == "" {
		return mysqlTarget{}, fmt.Errorf("the MySQL service %s of %s names no database: set MYSQL_DATABASE or MARIADB_DATABASE", service, app)
	}
	if !mysqlName.MatchString(name) {
		return mysqlTarget{}, fmt.Errorf("the database name of the MySQL service %s has letters %s does not take", service, build.Name)
	}
	return mysqlTarget{container: container, database: name}, nil
}

func mysqlDatabase(env []string) string {
	names := map[string]string{}
	for _, item := range env {
		key, value, _ := strings.Cut(item, "=")
		names[key] = value
	}
	if name := names["MARIADB_DATABASE"]; name != "" {
		return name
	}
	return names["MYSQL_DATABASE"]
}

func (t mysqlTarget) exec(ctx context.Context, stdin io.Reader, stdout io.Writer, tool [2]string, args ...string) error {
	command := t.command(ctx, tool, args...)
	var stderr bytes.Buffer
	command.Stdin, command.Stdout, command.Stderr = stdin, stdout, &stderr
	err := command.Run()
	if err != nil {
		slog.Error("mysql: a command failed", "command", tool[1], "stderr", stderr.String())
		if message := mysqlError(stderr.String()); message != "" {
			return errors.New(message)
		}
		return err
	}
	return nil
}

func (t mysqlTarget) command(ctx context.Context, tool [2]string, args ...string) *exec.Cmd {
	run := []string{"exec", "-i", t.container, "sh", "-c", mysqlTool, "sh", tool[0], tool[1], "-uroot"}
	if t.host != "" {
		run = append(run, "-h", t.host)
	}
	return exec.CommandContext(ctx, "docker", append(run, args...)...)
}

func (t mysqlTarget) answers(ctx context.Context) bool {
	return t.command(ctx, mysqlClient, "-e", "SELECT 1;", t.database).Run() == nil
}

var mysqlErrorStart = regexp.MustCompile(`^(ERROR \d+ \(\w+\)( at line \d+)?|[a-z-]+: (Got error|Error):? \d+)`)

func mysqlError(stderr string) string {
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		start := mysqlErrorStart.FindString(line)
		if start == "" {
			continue
		}
		if strings.HasPrefix(start, "ERROR 1045 ") || strings.HasSuffix(start, " 1045") {
			return "MySQL did not let root in: " + build.Name + " logs in with the MYSQL_ROOT_PASSWORD or MARIADB_ROOT_PASSWORD of the service"
		}
		return start
	}
	return ""
}

func (t mysqlTarget) sql(ctx context.Context, script string) (string, error) {
	var stdout bytes.Buffer
	err := t.exec(ctx, strings.NewReader(script), &stdout, mysqlClient, "-N", "-B", t.database)
	return strings.TrimSpace(stdout.String()), err
}

func quoted(name string) string { return "`" + strings.ReplaceAll(name, "`", "``") + "`" }

func (e *mysqlEngine) Backup(ctx context.Context, w io.Writer) error {
	t, err := e.target(ctx)
	if err != nil {
		return err
	}
	return t.dump(ctx, w)
}

func (t mysqlTarget) dump(ctx context.Context, w io.Writer) error {
	zipped := gzip.NewWriter(w)
	err := t.exec(ctx, nil, zipped, mysqlDump, "--single-transaction", "--routines", "--triggers", "--events", t.database)
	return errors.Join(err, zipped.Close())
}

func (t mysqlTarget) load(ctx context.Context, dump io.Reader) error {
	unzipped, err := gzip.NewReader(dump)
	if err != nil {
		return fmt.Errorf("the backup is not gzipped: %w", err)
	}
	return t.exec(ctx, unzipped, io.Discard, mysqlClient, t.database)
}

func (t mysqlTarget) replace(ctx context.Context, dump io.Reader) error {
	create := "CREATE DATABASE " + quoted(t.database)
	if out, err := t.sql(ctx, "SHOW CREATE DATABASE "+quoted(t.database)+";"); err == nil {
		if _, statement, ok := strings.Cut(out, "\t"); ok {
			create = statement
		}
	}
	script := "DROP DATABASE IF EXISTS " + quoted(t.database) + ";\n" + create + ";\n"
	if err := t.exec(ctx, strings.NewReader(script), io.Discard, mysqlClient); err != nil {
		return err
	}
	return t.load(ctx, dump)
}

func (e *mysqlEngine) Size(ctx context.Context) (int64, error) {
	t, err := e.target(ctx)
	if err != nil {
		return 0, err
	}
	out, err := t.sql(ctx, `SELECT COALESCE(SUM(data_length + index_length), 0) FROM information_schema.tables WHERE table_schema = DATABASE();`)
	if err != nil {
		return 0, fmt.Errorf("see how big the database is: %w", err)
	}
	var size int64
	if _, err := fmt.Sscan(out, &size); err != nil {
		return 0, fmt.Errorf("see how big the database is: %w", err)
	}
	return size, nil
}

func (e *mysqlEngine) Check(ctx context.Context, from source) error {
	t, err := e.target(ctx)
	if err == nil {
		err = e.b.apps.roomForCheck(ctx, from.size)
	}
	if err != nil {
		return notChecked{err}
	}
	name, remove := e.b.apps.throwawayContainer(ctx, "check", e.app, e.database.Service)
	defer remove()
	check := mysqlTarget{container: name, database: t.database, host: "127.0.0.1"}
	password := rand.Text()
	env := []string{"MYSQL_ROOT_PASSWORD=" + password, "MARIADB_ROOT_PASSWORD=" + password, "MYSQL_DATABASE=" + t.database, "MARIADB_DATABASE=" + t.database}
	if err := e.b.apps.mirror(ctx, t.container, name, env, check.answers); err != nil {
		return notChecked{fmt.Errorf("start a MySQL for the check: %w", err)}
	}
	if err := check.load(ctx, from.backup); err != nil {
		return err
	}
	return check.read(ctx)
}

func (t mysqlTarget) read(ctx context.Context) error {
	out, err := t.sql(ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE';`)
	if err != nil || out == "" {
		return err
	}
	var tables []string
	for _, name := range strings.Split(out, "\n") {
		tables = append(tables, quoted(name))
	}
	sums, err := t.sql(ctx, "CHECKSUM TABLE "+strings.Join(tables, ", ")+";")
	if err != nil {
		return err
	}
	lines := strings.Split(sums, "\n")
	if len(lines) != len(tables) || slices.ContainsFunc(lines, func(line string) bool { return strings.HasSuffix(line, "\tNULL") }) {
		return errors.New("a table of the backup does not read")
	}
	return nil
}

func (e *mysqlEngine) undoFile(id string) string {
	return filepath.Join(e.b.apps.appDir(e.app), "undos", e.database.Service, id+".sql.gz")
}

func (e *mysqlEngine) Restore(ctx context.Context, from source, keepAs string) error {
	t, err := e.target(ctx)
	if err != nil {
		return err
	}
	if from.undo != "" {
		file, err := os.Open(e.undoFile(from.undo))
		if err != nil {
			return fmt.Errorf("there is no state before the restore %s: it is older than the app keeps", from.undo)
		}
		defer file.Close()
		from.backup = file
	}
	size, err := e.Size(ctx)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(e.undoFile(keepAs)), 0o700)
	}
	if err == nil {
		err = room(filepath.Dir(e.undoFile(keepAs)), size)
	}
	if err != nil {
		return fmt.Errorf("%w; nothing changed", err)
	}
	start := func() error { return nil }
	if others := e.b.otherServices(e.app, e.database.Service); len(others) > 0 {
		start, err = e.b.apps.stopServices(ctx, e.app, others...)
		if err != nil {
			return err
		}
	}
	ctx = context.WithoutCancel(ctx)
	if err := e.keep(ctx, t, keepAs); err != nil {
		return errors.Join(fmt.Errorf("keep the state before the restore: %w; nothing changed", err), start())
	}
	if err := t.replace(ctx, from.backup); err != nil {
		return errors.Join(e.back(ctx, t, keepAs, err), start())
	}
	if from.undo != "" {
		_ = os.Remove(e.undoFile(from.undo))
	}
	if err := start(); err != nil {
		return fmt.Errorf("the restored data is in place, but %w", err)
	}
	return nil
}

func (e *mysqlEngine) keep(ctx context.Context, t mysqlTarget, id string) error {
	name := e.undoFile(id)
	file, err := os.OpenFile(name+".new", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	err = errors.Join(t.dump(ctx, file), file.Sync(), file.Close())
	if err == nil {
		err = os.Rename(name+".new", name)
	}
	if err == nil {
		err = syncFile(filepath.Dir(name))
	}
	if err != nil {
		_ = os.Remove(name + ".new")
	}
	return err
}

func (e *mysqlEngine) back(ctx context.Context, t mysqlTarget, id string, why error) error {
	file, err := os.Open(e.undoFile(id))
	if err == nil {
		defer file.Close()
		err = t.replace(ctx, file)
	}
	if err != nil {
		return fmt.Errorf("%w, and going back failed too (%w): the state before is the undo %s", why, err, id)
	}
	_ = os.Remove(e.undoFile(id))
	return fmt.Errorf("%w; the data is as it was before", why)
}

func (e *mysqlEngine) Recover(ctx context.Context, mark restoreMark) (bool, error) {
	t, err := e.waitForMySQL(ctx)
	if err != nil {
		return false, err
	}
	_ = os.Remove(e.undoFile(mark.Undo) + ".new")
	if !exists(e.undoFile(mark.Undo)) {
		return false, nil
	}
	file, err := os.Open(e.undoFile(mark.Undo))
	if err != nil {
		return false, err
	}
	defer file.Close()
	if err := t.replace(ctx, file); err != nil {
		return false, err
	}
	return false, os.Remove(e.undoFile(mark.Undo))
}

func (e *mysqlEngine) waitForMySQL(ctx context.Context) (mysqlTarget, error) {
	var err error
	for try := 0; try <= 60; try++ {
		if try > 0 {
			time.Sleep(2 * time.Second)
		}
		var t mysqlTarget
		t, err = e.target(ctx)
		if err != nil {
			continue
		}
		if t.answers(ctx) {
			return t, nil
		}
		err = fmt.Errorf("the MySQL service %s of %s does not answer", e.database.Service, e.app)
	}
	return mysqlTarget{}, err
}

func (e *mysqlEngine) Undos(ctx context.Context) ([]protocol.Backup, error) {
	files, _ := filepath.Glob(e.undoFile("*"))
	undos := []protocol.Backup{}
	for _, file := range files {
		id := strings.TrimSuffix(filepath.Base(file), ".sql.gz")
		if at, ok := protocol.BackupTime(id); ok {
			undos = append(undos, protocol.Backup{ID: id, At: at, Size: fileSize(file)})
		}
	}
	slices.SortFunc(undos, func(a, b protocol.Backup) int { return strings.Compare(b.ID, a.ID) })
	return undos, nil
}

func (e *mysqlEngine) Drop(ctx context.Context, id string) error {
	err := os.Remove(e.undoFile(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

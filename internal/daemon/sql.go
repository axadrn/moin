package daemon

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

type SQL struct {
	App      string
	Database string
	Query    string
	Tables   bool
	Limit    int
	Write    bool
	NoBackup bool
}

type SQLResult struct {
	Database string      `json:"database,omitempty"`
	Columns  []string    `json:"columns"`
	Rows     [][]*string `json:"rows"`
	More     bool        `json:"more,omitempty"`
	Affected int64       `json:"rows_affected"`
	Backup   string      `json:"backup,omitempty"`
	Choose   []string    `json:"choose,omitempty"`
}

const (
	SQLLimit    = 200
	sqlMaxLimit = 10000
	sqlMaxBytes = 16 << 20
	BeforeSQL   = "before-sql"
)

func SQLHere(ctx context.Context, dir string, request SQL, out io.Writer) (SQLResult, error) {
	return newBackups(newApps(dir)).sql(ctx, request, out)
}

func (b *backups) sql(ctx context.Context, request SQL, out io.Writer) (SQLResult, error) {
	if err := b.apps.mustHave(request.App); err != nil {
		return SQLResult{}, err
	}
	database, choose, err := b.sqlDatabase(request.App, request.Database)
	if err != nil || len(choose) > 0 {
		return SQLResult{Choose: choose}, err
	}
	if request.Tables {
		request.Query, request.Write = tablesQuery(database), false
	}
	if strings.TrimSpace(request.Query) == "" {
		return SQLResult{}, errors.New("no query")
	}
	if request.Limit <= 0 {
		request.Limit = SQLLimit
	}
	request.Limit = min(request.Limit, sqlMaxLimit)

	var result SQLResult
	if !request.Write {
		result, err = b.sqlRead(ctx, request.App, database, request.Query, request.Limit)
		result.Database = database.Path
		if err != nil && readOnly.MatchString(err.Error()) {
			err = fmt.Errorf("%w. `%s app sql` only reads: to change data, add --write", err, build.Name)
		}
		return result, err
	}
	if !request.NoBackup {
		result.Backup, err = b.backupBeforeSQL(ctx, request.App, database, out)
		if err != nil {
			return SQLResult{}, err
		}
	}
	fmt.Fprintf(out, "running the statement\n")
	result.Affected, err = b.sqlWrite(ctx, request.App, database, request.Query)
	result.Database, result.Columns, result.Rows = database.Path, []string{}, [][]*string{}
	if err != nil {
		return SQLResult{}, fmt.Errorf("%w. The transaction was rolled back", err)
	}
	return result, nil
}

var readOnly = regexp.MustCompile(`(?i)read.?only`)

func speaksSQL(database protocol.Database) bool {
	return database.Kind == "" || database.Postgres() || database.MySQL()
}

func (b *backups) sqlDatabase(app, name string) (database protocol.Database, choose []string, err error) {
	if name != "" {
		database, err = b.one(app, name)
		if err == nil && !speaksSQL(database) {
			err = fmt.Errorf("%s is no SQLite, Postgres, MySQL or MariaDB database", name)
		}
		return database, nil, err
	}
	var speaking []protocol.Database
	for _, each := range b.apps.live(app).Databases {
		if speaksSQL(each) {
			speaking = append(speaking, each)
			choose = append(choose, each.Path)
		}
	}
	switch len(speaking) {
	case 0:
		return protocol.Database{}, nil, fmt.Errorf("%s has no SQLite, Postgres, MySQL or MariaDB database %s knows of", app, build.Name)
	case 1:
		return speaking[0], nil, nil
	}
	return protocol.Database{}, choose, nil
}

func tablesQuery(database protocol.Database) string {
	switch {
	case database.Postgres():
		return `SELECT table_schema AS "schema", table_name AS "table" FROM information_schema.tables WHERE table_type = 'BASE TABLE' AND table_schema NOT IN ('pg_catalog', 'information_schema') ORDER BY 1, 2`
	case database.MySQL():
		return "SELECT table_name AS `table` FROM information_schema.tables WHERE table_type = 'BASE TABLE' AND table_schema = DATABASE() ORDER BY 1"
	}
	return `SELECT name AS "table" FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY 1`
}

func (b *backups) sqlRead(ctx context.Context, app string, database protocol.Database, query string, limit int) (SQLResult, error) {
	switch {
	case database.Postgres():
		t, err := (&postgresEngine{b: b, app: app, database: database}).target(ctx)
		if err != nil {
			return SQLResult{}, err
		}
		out, cut, err := runSQL(ctx, query, t.container, []string{"PGOPTIONS=-c default_transaction_read_only=on"},
			"psql", "-X", "-q", "-A", "-F", pgField, "-R", pgRow, "-P", "null="+pgNull, "-P", "footer=off", "-v", "ON_ERROR_STOP=1", "-v", "FETCH_COUNT="+strconv.Itoa(limit+1), "-h", pgSocket, "-U", t.user, "-d", t.database)
		return readPsql(out, limit, cut), err
	case database.MySQL():
		t, err := (&mysqlEngine{b: b, app: app, database: database}).target(ctx)
		if err != nil {
			return SQLResult{}, err
		}
		out, cut, err := runSQL(ctx, query, t.container, nil,
			"sh", "-c", mysqlTool, "sh", mysqlClient[0], mysqlClient[1], "-uroot", "--xml", "--quick", "--init-command=SET SESSION TRANSACTION READ ONLY", t.database)
		if err != nil {
			return SQLResult{}, err
		}
		return readXML(out, limit, cut)
	}
	return sqliteRead(ctx, database, query, limit)
}

func (b *backups) sqlWrite(ctx context.Context, app string, database protocol.Database, statement string) (int64, error) {
	switch {
	case database.Postgres():
		t, err := (&postgresEngine{b: b, app: app, database: database}).target(ctx)
		if err != nil {
			return 0, err
		}
		out, err := runWrite(ctx, statement, t.container,
			"psql", "-X", "-v", "ON_ERROR_STOP=1", "--single-transaction", "-h", pgSocket, "-U", t.user, "-d", t.database)
		return pgAffected(string(out)), err
	case database.MySQL():
		t, err := (&mysqlEngine{b: b, app: app, database: database}).target(ctx)
		if err != nil {
			return 0, err
		}
		script := "START TRANSACTION;\n" + strings.TrimRight(statement, "; \t\r\n") + ";\nSELECT ROW_COUNT();\nCOMMIT;\n"
		out, err := runWrite(ctx, script, t.container,
			"sh", "-c", mysqlTool, "sh", mysqlClient[0], mysqlClient[1], "-uroot", "-N", "-B", t.database)
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		affected, _ := strconv.ParseInt(lines[len(lines)-1], 10, 64)
		return max(affected, 0), err
	}
	return sqliteWrite(ctx, database, statement)
}

func sqliteRead(ctx context.Context, database protocol.Database, query string, limit int) (SQLResult, error) {
	if err := plainDatabase(database); err != nil {
		return SQLResult{}, err
	}
	db, err := sql.Open("sqlite", "file:"+database.HostPath+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return SQLResult{}, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return SQLResult{}, err
	}
	defer rows.Close()
	result := SQLResult{Rows: [][]*string{}}
	if result.Columns, err = rows.Columns(); err != nil {
		return SQLResult{}, err
	}
	for rows.Next() {
		if len(result.Rows) == limit {
			result.More = true
			break
		}
		values := make([]sql.NullString, len(result.Columns))
		targets := make([]any, len(values))
		for index := range values {
			targets[index] = &values[index]
		}
		if err := rows.Scan(targets...); err != nil {
			return SQLResult{}, err
		}
		row := make([]*string, len(values))
		for index, value := range values {
			if value.Valid {
				row[index] = &value.String
			}
		}
		result.Rows = append(result.Rows, row)
	}
	return result, rows.Err()
}

func sqliteWrite(ctx context.Context, database protocol.Database, statement string) (int64, error) {
	if err := plainDatabase(database); err != nil {
		return 0, err
	}
	db, err := sql.Open("sqlite", "file:"+database.HostPath+"?mode=rw&_pragma=busy_timeout(5000)&_txlock=immediate")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	changed, err := tx.ExecContext(ctx, statement)
	if err != nil {
		return 0, errors.Join(err, tx.Rollback())
	}
	affected, _ := changed.RowsAffected()
	return affected, tx.Commit()
}

const sqlCapped = `limit=$1
shift
exec 4>&1
status=$({ { "$@"; echo $? >&3; } | head -c "$limit" >&4; } 3>&1)
exit "$status"`

func runSQL(ctx context.Context, script, container string, env []string, client ...string) (out []byte, cut bool, err error) {
	args := []string{"exec", "-i"}
	for _, each := range env {
		args = append(args, "-e", each)
	}
	args = append(args, container, "sh", "-c", sqlCapped, "sh", strconv.Itoa(sqlMaxBytes))
	command := exec.CommandContext(ctx, "docker", append(args, client...)...)
	var stdout, stderr bytes.Buffer
	command.Stdin, command.Stdout, command.Stderr = strings.NewReader(script), &stdout, &stderr
	err = command.Run()
	if stdout.Len() >= sqlMaxBytes {
		return stdout.Bytes(), true, nil
	}
	if err != nil {
		if said := strings.TrimSpace(stderr.String()); said != "" {
			err = errors.New(said)
		}
		return nil, false, err
	}
	return stdout.Bytes(), false, nil
}

const sqlWriteTail = 1 << 20

type lastBytes struct {
	kept []byte
	max  int
}

func (l *lastBytes) Write(p []byte) (int, error) {
	l.kept = append(l.kept, p...)
	if len(l.kept) > l.max {
		l.kept = l.kept[len(l.kept)-l.max:]
	}
	return len(p), nil
}

func runWrite(ctx context.Context, script, container string, client ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, "docker", append([]string{"exec", "-i", container}, client...)...)
	stdout := &lastBytes{max: sqlWriteTail}
	var stderr bytes.Buffer
	command.Stdin, command.Stdout, command.Stderr = strings.NewReader(script), stdout, &stderr
	if err := command.Run(); err != nil {
		if said := strings.TrimSpace(stderr.String()); said != "" {
			err = errors.New(said)
		}
		return nil, err
	}
	return stdout.kept, nil
}

const (
	pgField = "\x1f"
	pgRow   = "\x1e"
	pgNull  = "\x01null\x01"
)

func readPsql(out []byte, limit int, cut bool) SQLResult {
	result := SQLResult{Columns: []string{}, Rows: [][]*string{}, More: cut}
	records := strings.Split(strings.TrimSuffix(string(out), "\n"), pgRow)
	if cut {
		records = records[:len(records)-1]
	}
	if len(records) == 0 || len(out) == 0 {
		return result
	}
	result.Columns = strings.Split(records[0], pgField)
	for _, record := range records[1:] {
		if len(result.Rows) == limit {
			result.More = true
			break
		}
		values := strings.Split(record, pgField)
		row := make([]*string, len(values))
		for index, value := range values {
			if value != pgNull {
				row[index] = &value
			}
		}
		result.Rows = append(result.Rows, row)
	}
	return result
}

func readXML(out []byte, limit int, cut bool) (SQLResult, error) {
	result := SQLResult{Columns: []string{}, Rows: [][]*string{}, More: cut}
	decoder := xml.NewDecoder(bytes.NewReader(out))
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) || err != nil && cut {
			return result, nil
		}
		if err != nil {
			return SQLResult{}, err
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "row" {
			continue
		}
		var row struct {
			Fields []struct {
				Name  string `xml:"name,attr"`
				Nil   bool   `xml:"nil,attr"`
				Value string `xml:",chardata"`
			} `xml:"field"`
		}
		if err := decoder.DecodeElement(&row, &start); err != nil {
			if cut {
				return result, nil
			}
			return SQLResult{}, err
		}
		if len(result.Rows) == limit {
			result.More = true
			return result, nil
		}
		values := make([]*string, len(row.Fields))
		names := make([]string, len(row.Fields))
		for index, field := range row.Fields {
			names[index] = field.Name
			if !field.Nil {
				values[index] = &field.Value
			}
		}
		if len(result.Rows) == 0 {
			result.Columns = names
		}
		result.Rows = append(result.Rows, values)
	}
}

var pgTag = regexp.MustCompile(`^(?:INSERT \d+|UPDATE|DELETE|MERGE) (\d+)$`)

func pgAffected(out string) int64 {
	var affected int64
	for _, line := range strings.Split(out, "\n") {
		if match := pgTag.FindStringSubmatch(strings.TrimSpace(line)); match != nil {
			count, _ := strconv.ParseInt(match[1], 10, 64)
			affected += count
		}
	}
	return affected
}

type sqlNote struct {
	Database string `json:"database"`
	Backup   string `json:"backup"`
}

func (b *backups) backupBeforeSQL(ctx context.Context, app string, database protocol.Database, out io.Writer) (string, error) {
	if !b.on() {
		return "", fmt.Errorf("a write takes a backup first, and this server has no bucket for it. Set one with `%s backup set --server <server> --bucket <name>`, or write without a backup: --no-backup", build.Name)
	}
	fmt.Fprintf(out, "backing up %s\n", database.Path)
	id, err := b.backupNow(ctx, app, database)
	if err != nil {
		return "", fmt.Errorf("the backup before the write failed, so nothing ran: %w", err)
	}
	defer b.apps.lock(app)()
	return id, b.apps.change(app, func(state *App) error {
		state.BeforeSQL = &sqlNote{Database: database.Path, Backup: id}
		return nil
	})
}

func (a *apps) beforeSQLBackup(app string) (database, backup string, err error) {
	state, _ := a.load(app)
	note := state.BeforeSQL
	if note == nil || !protocol.ValidBackupID(note.Backup) {
		return "", "", fmt.Errorf("%s has no %s: no `%s app sql --write` took a backup of it yet", app, BeforeSQL, build.Name)
	}
	return note.Database, note.Backup, nil
}

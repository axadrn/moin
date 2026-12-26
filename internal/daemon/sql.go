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

func SQLOnServer(ctx context.Context, dir string, request SQL, out io.Writer) (SQLResult, error) {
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
	if err := b.checkNotRestoring(request.App); err != nil {
		return SQLResult{}, err
	}
	if !request.NoBackup {
		result.Backup, err = b.backupBeforeSQL(ctx, request.App, database, out)
		if err != nil {
			return SQLResult{}, err
		}
	}
	fmt.Fprintf(out, "running the statement\n")
	result.Affected, err = b.runSQLWrite(ctx, request.App, database.Path, request.Query, result.Backup)
	result.Database, result.Columns, result.Rows = database.Path, []string{}, [][]*string{}
	if err != nil {
		return SQLResult{}, err
	}
	return result, nil
}

func (b *backups) checkNotRestoring(app string) error {
	if b.restoring(app) {
		return fmt.Errorf("a restore of %s did not finish yet: wait for it to finish, then try again", app)
	}
	return nil
}

func (b *backups) runSQLWrite(ctx context.Context, app, databasePath, statement, backup string) (int64, error) {
	unlock, err := b.apps.lockApp(app)
	if err != nil {
		return 0, err
	}
	defer unlock()
	if err := b.checkNotRestoring(app); err != nil {
		return 0, err
	}
	database, err := b.one(app, databasePath)
	if err == nil && !speaksSQL(database) {
		err = fmt.Errorf("%s is no SQLite, Postgres, MySQL or MariaDB database", databasePath)
	}
	if err != nil {
		return 0, err
	}
	affected, err := b.sqlWrite(ctx, app, database, statement)
	if err != nil {
		return 0, sqlWriteError(app, database, backup, err)
	}
	return affected, nil
}

func sqlWriteError(app string, database protocol.Database, backup string, err error) error {
	if !database.MySQL() {
		return fmt.Errorf("%w. The transaction was rolled back", err)
	}
	if backup != "" {
		return fmt.Errorf("%w. Some statements may have been saved; restore the %s backup with `%s --to %s`", err, BeforeSQL, appCommand(app, "backup", "restore"), BeforeSQL)
	}
	return fmt.Errorf("%w. Some statements may have been saved", err)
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
	if err := rejectReadOnlyBypass(database.Kind, query); err != nil {
		return SQLResult{}, err
	}
	switch {
	case database.Postgres():
		t, err := (&postgresEngine{b: b, app: app, database: database}).target(ctx)
		if err != nil {
			return SQLResult{}, err
		}
		out, cut, err := runSQL(ctx, "", t.container, []string{"PGOPTIONS=-c default_transaction_read_only=on"},
			"psql", "-X", "-q", "-A", "-F", pgField, "-R", pgRow, "-P", "null="+pgNull, "-P", "footer=off", "-v", "ON_ERROR_STOP=1", "-v", "FETCH_COUNT="+strconv.Itoa(limit+1), "-h", pgSocket, "-U", t.user, "-d", t.database, "-c", query)
		return readPsql(out, limit, cut), err
	case database.MySQL():
		t, err := newMySQLEngine(b, app, database).target(ctx)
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
		t, err := newMySQLEngine(b, app, database).target(ctx)
		if err != nil {
			return 0, err
		}
		script := "START TRANSACTION;\n" + strings.TrimRight(statement, "; \t\r\n") + "\n;\nSELECT ROW_COUNT();\nCOMMIT;\n"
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
	db, err := sql.Open("sqlite", sqliteURI(database.HostPath, "mode=ro&_pragma=busy_timeout(5000)"))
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
		row, err := scanSQLiteRow(rows, len(result.Columns))
		if err != nil {
			return SQLResult{}, err
		}
		result.Rows = append(result.Rows, row)
	}
	return result, rows.Err()
}

func scanSQLiteRow(rows *sql.Rows, cols int) ([]*string, error) {
	values := make([]sql.NullString, cols)
	targets := make([]any, cols)
	for index := range values {
		targets[index] = &values[index]
	}
	if err := rows.Scan(targets...); err != nil {
		return nil, err
	}
	row := make([]*string, cols)
	for index, value := range values {
		if value.Valid {
			row[index] = &value.String
		}
	}
	return row, nil
}

func sqliteWrite(ctx context.Context, database protocol.Database, statement string) (int64, error) {
	if err := plainDatabase(database); err != nil {
		return 0, err
	}
	db, err := sql.Open("sqlite", sqliteURI(database.HostPath, "mode=rw&_pragma=busy_timeout(5000)&_txlock=immediate"))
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
		result.Rows = append(result.Rows, parsePsqlRow(record))
	}
	return result
}

func parsePsqlRow(record string) []*string {
	values := strings.Split(record, pgField)
	row := make([]*string, len(values))
	for index, value := range values {
		if value != pgNull {
			row[index] = &value
		}
	}
	return row
}

type xmlSQLField struct {
	Name  string `xml:"name,attr"`
	Nil   bool   `xml:"nil,attr"`
	Value string `xml:",chardata"`
}

type xmlSQLRow struct {
	Fields []xmlSQLField `xml:"field"`
}

func readXML(out []byte, limit int, cut bool) (SQLResult, error) {
	result := SQLResult{Columns: []string{}, Rows: [][]*string{}, More: cut}
	decoder := xml.NewDecoder(bytes.NewReader(out))
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) || (err != nil && cut) {
			return result, nil
		}
		if err != nil {
			return SQLResult{}, err
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "row" {
			continue
		}
		var row xmlSQLRow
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
		names, values := parseXMLRow(row.Fields)
		if len(result.Rows) == 0 {
			result.Columns = names
		}
		result.Rows = append(result.Rows, values)
	}
}

func parseXMLRow(fields []xmlSQLField) ([]string, []*string) {
	names := make([]string, len(fields))
	values := make([]*string, len(fields))
	for index, field := range fields {
		names[index] = field.Name
		if !field.Nil {
			values[index] = &field.Value
		}
	}
	return names, values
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
	unlock, err := b.apps.lockApp(app)
	if err != nil {
		return "", err
	}
	defer unlock()
	return id, b.apps.change(app, func(state *App) error {
		state.BeforeSQL = &sqlNote{Database: database.Path, Backup: id}
		return nil
	})
}

func (a *apps) beforeSQLBackup(app string) (database, backup string, err error) {
	state, err := a.load(app)
	if err != nil {
		return "", "", err
	}
	note := state.BeforeSQL
	if note == nil || !protocol.ValidBackupID(note.Backup) {
		return "", "", fmt.Errorf("%s has no %s: no `%s app sql --write` took a backup of it yet", app, BeforeSQL, build.Name)
	}
	return note.Database, note.Backup, nil
}

var readOnlyVerbs = map[string]bool{
	"SELECT":   true,
	"WITH":     true,
	"SHOW":     true,
	"DESCRIBE": true,
	"DESC":     true,
	"EXPLAIN":  true,
	"VALUES":   true,
	"TABLE":    true,
}

var readOnlyArgPragmas = map[string]bool{
	"TABLE_INFO":        true,
	"TABLE_XINFO":       true,
	"TABLE_LIST":        true,
	"INDEX_LIST":        true,
	"INDEX_INFO":        true,
	"INDEX_XINFO":       true,
	"FOREIGN_KEY_LIST":  true,
	"FOREIGN_KEY_CHECK": true,
	"INTEGRITY_CHECK":   true,
	"QUICK_CHECK":       true,
}

var writeNoArgPragmas = map[string]bool{
	"OPTIMIZE":           true,
	"SHRINK_MEMORY":      true,
	"INCREMENTAL_VACUUM": true,
	"WAL_CHECKPOINT":     true,
}

func rejectReadOnlyBypass(kind, query string) error {
	if err := rejectClientMeta(query); err != nil {
		return err
	}
	if err := checkSingleStatement(kind, query, false); err != nil {
		return err
	}
	if err := checkSingleStatement(kind, query, true); err != nil {
		return err
	}
	return checkReadOnlyVerb(kind, query)
}

func rejectClientMeta(query string) error {
	for line := range strings.Lines(query) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if trimmed[0] == '\\' || isClientMetaLine(trimmed) {
			return errors.New("This only reads data. Leave out commands that start with a backslash")
		}
	}
	return nil
}

func isClientMetaLine(trimmed string) bool {
	lower := strings.ToLower(trimmed)
	for _, word := range []string{"source", "system"} {
		if strings.HasPrefix(lower, word) && len(lower) > len(word) && isSQLSpace(lower[len(word)]) {
			return true
		}
	}
	return false
}

func checkSingleStatement(kind, query string, backslashEscape bool) error {
	seenSemi := false
	for i := 0; i < len(query); {
		next, tok, err := nextSQLToken(kind, query, i, backslashEscape)
		if err != nil {
			return err
		}
		i = next
		if tok == ' ' {
			continue
		}
		if seenSemi {
			return errors.New("read-only mode allows only one SQL statement")
		}
		if tok == ';' {
			seenSemi = true
		}
	}
	return nil
}

var mysqlForbiddenWords = map[string]bool{
	"DELIMITER": true,
	"OUTFILE":   true,
	"DUMPFILE":  true,
}

func nextSQLToken(kind, s string, i int, backslashEscape bool) (int, byte, error) {
	c := s[i]
	switch {
	case isSQLSpace(c):
		return i + 1, ' ', nil
	case isMySQLControlComment(kind, s, i):
		return 0, 0, errors.New("read-only mode rejects control characters after --")
	case isLineComment(kind, s, i):
		return skipLine(kind, s, i+1), ' ', nil
	case c == '/' && i+1 < len(s) && s[i+1] == '*':
		return skipBlockComment(kind, s, i)
	case c == '\'' || c == '"' || (c == '`' && kind != protocol.DatabasePostgres):
		return skipQuoted(s, i, c, backslashEscape && c != '`'), 'q', nil
	case kind == protocol.DatabaseSQLite && c == '[':
		return skipBracketQuoted(s, i)
	case kind == protocol.DatabasePostgres && isDollarQuoteStart(s, i):
		return 0, 0, errors.New("read-only mode rejects dollar-quoted strings")
	case kind == protocol.DatabasePostgres && isEscapeQuoteStart(s, i):
		return 0, 0, errors.New("read-only mode rejects escape strings")
	case c == '\\':
		return 0, 0, errors.New("This only reads data. Leave out commands that start with a backslash")
	case c == ';':
		return i + 1, ';', nil
	case isSQLWordChar(c):
		return scanSQLWord(kind, s, i)
	}
	return i + 1, 'x', nil
}

func scanSQLWord(kind, s string, i int) (int, byte, error) {
	word, _ := cutSQLWord(s[i:])
	if kind == protocol.DatabaseMySQL && mysqlForbiddenWords[strings.ToUpper(word)] {
		return 0, 0, fmt.Errorf("read-only mode rejects %s", strings.ToUpper(word))
	}
	return i + len(word), 'x', nil
}

func isEscapeQuoteStart(s string, i int) bool {
	if (s[i] != 'e' && s[i] != 'E') || i+1 >= len(s) || s[i+1] != '\'' {
		return false
	}
	return i == 0 || !isSQLWordChar(s[i-1])
}

func skipBracketQuoted(s string, i int) (int, byte, error) {
	end := strings.IndexByte(s[i+1:], ']')
	if end < 0 {
		return 0, 0, errors.New("read-only mode rejects unclosed bracket identifier")
	}
	return i + 1 + end + 1, 'q', nil
}

func isSQLSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

func isMySQLControlComment(kind, s string, i int) bool {
	if kind != protocol.DatabaseMySQL || s[i] != '-' || i+2 >= len(s) || s[i+1] != '-' {
		return false
	}
	next := s[i+2]
	return !isSQLSpace(next) && (next < 0x20 || next == 0x7f)
}

func isLineComment(kind, s string, i int) bool {
	if s[i] == '#' {
		return kind == protocol.DatabaseMySQL
	}
	if s[i] != '-' || i+1 >= len(s) || s[i+1] != '-' {
		return false
	}
	if kind != protocol.DatabaseMySQL {
		return true
	}
	return i+2 == len(s) || isSQLSpace(s[i+2])
}

func isDollarQuoteStart(s string, i int) bool {
	if s[i] != '$' || i+1 >= len(s) {
		return false
	}
	if s[i+1] == '$' {
		return true
	}
	if !isDollarTagStart(s[i+1]) {
		return false
	}
	for j := i + 2; j < len(s); j++ {
		if s[j] == '$' {
			return true
		}
		if !isDollarTagChar(s[j]) {
			return false
		}
	}
	return false
}

func isDollarTagStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c >= 0x80
}

func isDollarTagChar(c byte) bool {
	return isDollarTagStart(c) || (c >= '0' && c <= '9')
}

func skipLine(kind, s string, i int) int {
	if kind == protocol.DatabasePostgres {
		if end := strings.IndexAny(s[i:], "\r\n"); end >= 0 {
			return i + end + 1
		}
		return len(s)
	}
	if nl := strings.IndexByte(s[i:], '\n'); nl >= 0 {
		return i + nl + 1
	}
	return len(s)
}

func skipBlockComment(kind, s string, i int) (int, byte, error) {
	if i+2 < len(s) && s[i+2] == '!' {
		return 0, 0, errors.New("read-only mode rejects conditional SQL comments")
	}
	if i+3 < len(s) && (s[i+2] == 'M' || s[i+2] == 'm') && s[i+3] == '!' {
		return 0, 0, errors.New("read-only mode rejects conditional SQL comments")
	}
	if kind == protocol.DatabaseMySQL && i+2 < len(s) && s[i+2] == '+' {
		return 0, 0, errors.New("read-only mode rejects SQL optimizer hints")
	}
	end := strings.Index(s[i+2:], "*/")
	if end < 0 {
		return 0, 0, errors.New("A comment in your query has no end. Add */")
	}
	if strings.Contains(s[i+2:i+2+end], "/*") {
		return 0, 0, errors.New("read-only mode rejects nested SQL comments")
	}
	return i + 2 + end + 2, ' ', nil
}

func skipQuoted(s string, i int, quote byte, backslashEscape bool) int {
	for j := i + 1; j < len(s); j++ {
		if backslashEscape && s[j] == '\\' {
			j++
			continue
		}
		if s[j] != quote {
			continue
		}
		if j+1 < len(s) && s[j+1] == quote {
			j++
			continue
		}
		return j + 1
	}
	return len(s)
}

func checkReadOnlyVerb(kind, query string) error {
	i := skipSQLSpace(kind, query)
	word, rest := cutSQLWord(query[i:])
	upper := strings.ToUpper(word)
	if readOnlyVerbs[upper] {
		return nil
	}
	if upper == "PRAGMA" {
		return checkReadOnlyPragma(kind, rest)
	}
	if upper == "" {
		return errors.New("read-only mode only allows read queries")
	}
	return fmt.Errorf("read-only mode rejects %s statements", upper)
}

func checkReadOnlyPragma(kind, rest string) error {
	name, after := pragmaName(kind, rest)
	if name == "" {
		return errors.New("read-only mode rejects this PRAGMA")
	}
	after = after[skipSQLSpace(kind, after):]
	if strings.HasPrefix(after, "=") {
		return errors.New("read-only mode rejects PRAGMA assignments")
	}
	upper := strings.ToUpper(name)
	if writeNoArgPragmas[upper] {
		return fmt.Errorf("read-only mode rejects PRAGMA %s", name)
	}
	if strings.HasPrefix(after, "(") && !readOnlyArgPragmas[upper] {
		return fmt.Errorf("read-only mode rejects PRAGMA %s write form", name)
	}
	return nil
}

func pragmaName(kind, s string) (string, string) {
	s = s[skipSQLSpace(kind, s):]
	word, rest := cutSQLWord(s)
	rest = rest[skipSQLSpace(kind, rest):]
	if strings.HasPrefix(rest, ".") {
		next := rest[1:]
		next = next[skipSQLSpace(kind, next):]
		return cutSQLWord(next)
	}
	return word, rest
}

func skipSQLSpace(kind, s string) int {
	for i := 0; i < len(s); {
		next, tok, err := nextSQLToken(kind, s, i, false)
		if err != nil || tok != ' ' {
			return i
		}
		i = next
	}
	return len(s)
}

func cutSQLWord(s string) (string, string) {
	end := 0
	for end < len(s) && isSQLWordChar(s[end]) {
		end++
	}
	return s[:end], s[end:]
}

func isSQLWordChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

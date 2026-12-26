package daemon

import (
	"net/url"
	"strings"
	"testing"

	"github.com/axadrn/moin/protocol"
)

var dangerousSQLPrefixes = []string{
	`\!`,
	"SET ",
	"DROP ",
	"DELETE ",
	"INSERT ",
	"UPDATE ",
	"ATTACH ",
}

func FuzzRejectReadOnlyBypassNeverPanicsAndBlocksDangerousVerbs(f *testing.F) {
	seeds := []string{
		"SELECT 1",
		"SELECT 'a; b' FROM notes;",
		"-- comment\nSELECT 1; -- trailing",
		"/* lead */ SELECT 1",
		"PRAGMA table_info(notes)",
		`\! id`,
		"SELECT 1\n\\! id",
		`\i /etc/passwd`,
		"source /etc/passwd",
		"system id",
		"SET default_transaction_read_only = off",
		"set session transaction read write",
		"DROP TABLE notes",
		"drop table notes",
		"DELETE FROM notes",
		"INSERT INTO notes VALUES (1)",
		"UPDATE notes SET body = 'x'",
		"ATTACH DATABASE '/tmp/x' AS x",
		"SELECT 1; SELECT 2",
		"SELECT 1; DROP TABLE notes",
		"SELECT 'a\\''; DROP TABLE notes",
		"/*!50000 DROP TABLE notes */",
		"/* /* */ DROP TABLE notes -- */",
		"/* unterminated",
		"SELECT 'unterminated",
		"SELECT `unterminated",
		"",
		";",
		";;",
		"\\",
		"'\\'",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, query string) {
		for _, kind := range []string{protocol.DatabaseSQLite, protocol.DatabasePostgres, protocol.DatabaseMySQL} {
			err := rejectReadOnlyBypass(kind, query)
			if startsWithDangerousSQLPrefix(query) && err == nil {
				t.Errorf("rejectReadOnlyBypass(%q, %q) = nil, want error for dangerous prefix", kind, query)
			}
			if hasTwoUnquotedStatements(query) && err == nil {
				t.Errorf("rejectReadOnlyBypass(%q, %q) = nil, want error for two statements", kind, query)
			}
			for _, prefix := range dangerousSQLPrefixes {
				if rejectReadOnlyBypass(kind, prefix+query) == nil {
					t.Errorf("rejectReadOnlyBypass(%q, %q) = nil, want error", kind, prefix+query)
				}
			}
			if rejectReadOnlyBypass(kind, "SELECT 1; SELECT "+query) == nil {
				t.Errorf("rejectReadOnlyBypass(%q, %q) = nil, want error for two statements", kind, "SELECT 1; SELECT "+query)
			}
		}
	})
}

func FuzzSQLiteURINeverInjectsQueryParams(f *testing.F) {
	seeds := []string{
		"app.db",
		"my app.db",
		"app.db?mode=rw",
		"app.db?_pragma=writable_schema(1)",
		"app.db?mode=rw&_pragma=busy_timeout(0)&_pragma=writable_schema(1)",
		"app.db#fragment",
		"app.db?a=1#b=2&_pragma=journal_mode(DELETE)",
		"app%3Fmode=rw%26_pragma=1.db",
		"100%_real.db",
		"a&b=c.db",
		"quote'double\"back`tick.db",
		"dir/sub dir/app?.db",
		"../escape?_pragma=1.db",
		"a:b?c=d#e.db",
		"line1\nline2?_pragma=1.db",
		"",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, filename string) {
		checkSQLiteReadOnlyURI(t, "/data/"+filename, true)
		if !strings.HasPrefix(filename, "//") {
			checkSQLiteReadOnlyURI(t, filename, false)
		}
	})
}

func TestRejectReadOnlyBypassBlocksDangerousVerbsAndMultiStatements(t *testing.T) {
	blocked := []string{
		`\! uname -a`,
		"  \\! id",
		"SET default_transaction_read_only = off",
		"set session transaction read write",
		"DROP TABLE notes",
		"drop table notes",
		"DELETE FROM notes",
		"INSERT INTO notes VALUES (1)",
		"UPDATE notes SET body = 'x'",
		"ATTACH DATABASE '/tmp/evil.db' AS evil",
		"/* ok */ DROP TABLE notes",
		"-- ok\nDELETE FROM notes",
		"SELECT 1; SELECT 2",
		"SELECT 1; DROP TABLE notes",
		"SELECT 1;;",
	}
	for _, kind := range []string{protocol.DatabaseSQLite, protocol.DatabasePostgres, protocol.DatabaseMySQL} {
		for _, query := range blocked {
			if err := rejectReadOnlyBypass(kind, query); err == nil {
				t.Errorf("rejectReadOnlyBypass(%q, %q) = nil, want error", kind, query)
			}
		}
	}
}

func TestSQLiteURIEscapesSpecialFilenameChars(t *testing.T) {
	filenames := []string{
		"app.db",
		"app?.db",
		"app.db?mode=rw&_pragma=writable_schema(1)",
		"app.db#?_pragma=writable_schema(1)",
		"app%3F_pragma=1.db",
		"app & 'quoted' \"name\".db",
		"folder with spaces/sub?_pragma=1&mode=rw.db",
	}
	for _, filename := range filenames {
		checkSQLiteReadOnlyURI(t, "/data/"+filename, true)
	}
}

func startsWithDangerousSQLPrefix(query string) bool {
	trimmed := strings.TrimLeft(query, " \t\r\n")
	if strings.HasPrefix(trimmed, `\!`) {
		return true
	}
	for _, prefix := range dangerousSQLPrefixes[1:] {
		if hasASCIIPrefixFold(trimmed, prefix) {
			return true
		}
	}
	return false
}

func hasASCIIPrefixFold(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := range len(prefix) {
		c := s[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c != prefix[i] {
			return false
		}
	}
	return true
}

func hasTwoUnquotedStatements(query string) bool {
	if strings.ContainsAny(query, "'\"`#") || strings.Contains(query, "--") || strings.Contains(query, "/*") {
		return false
	}
	first, rest, ok := strings.Cut(query, ";")
	if !ok {
		return false
	}
	return strings.Trim(first, " \t\r\n") != "" && strings.Trim(rest, " \t\r\n") != ""
}

func checkSQLiteReadOnlyURI(t *testing.T, path string, expectPath bool) {
	t.Helper()
	uri := sqliteURI(path, "mode=ro")
	parsed, err := url.Parse(uri)
	if err != nil {
		t.Fatalf("url.Parse(%q) for path %q failed: %v", uri, path, err)
	}
	if parsed.Scheme != "file" {
		t.Fatalf("sqliteURI(%q) scheme = %q, want file", path, parsed.Scheme)
	}
	if expectPath && parsed.Path != path {
		t.Fatalf("sqliteURI(%q) path = %q, want %q", path, parsed.Path, path)
	}
	if parsed.RawQuery != "mode=ro" {
		t.Fatalf("sqliteURI(%q) raw query = %q, want mode=ro", path, parsed.RawQuery)
	}
	if parsed.Fragment != "" {
		t.Fatalf("sqliteURI(%q) fragment = %q, want empty", path, parsed.Fragment)
	}
	params := parsed.Query()
	if len(params) != 1 || len(params["mode"]) != 1 || params.Get("mode") != "ro" || params.Has("_pragma") {
		t.Fatalf("sqliteURI(%q) query params = %v, want only mode=ro", path, params)
	}
}

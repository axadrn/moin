package daemon

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/axadrn/moin/protocol"
)

func TestMySQLError(t *testing.T) {
	for _, test := range []struct{ stderr, want string }{
		{"ERROR 1062 (23000) at line 41: Duplicate entry 'ada@example.com' for key 'users.email'\n", "ERROR 1062 (23000) at line 41"},
		{"mysqldump: [Warning] something\nmysqldump: Got error: 1049: Unknown database 'shop' when selecting the database\n", "mysqldump: Got error: 1049"},
		{"mariadb-dump: Error 2013: Lost connection to server during query when dumping table `notes` at row: 3\n", "mariadb-dump: Error 2013"},
		{"ERROR 1045 (28000): Access denied for user 'root'@'localhost' (using password: YES)\n", "MySQL did not let root in: moin logs in with the MYSQL_ROOT_PASSWORD or MARIADB_ROOT_PASSWORD of the service"},
		{"sh: 1: mysql: not found\n", ""},
	} {
		if got := mysqlError(test.stderr); got != test.want {
			t.Errorf("mysqlError(%q) = %q, want %q", test.stderr, got, test.want)
		}
	}
}

func TestMySQLDumpPassesGTIDAndUTF8Flags(t *testing.T) {
	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
case "$1" in
ps) echo "mysql-cid" ;;
inspect) echo '["MYSQL_DATABASE=shop"]' ;;
exec) printf '%s\n' "$*" > "$dir/exec.args"; echo "-- dump" ;;
esac
`)
	a := newApps(t.TempDir())
	engine := newMySQLEngine(newBackups(a), "shop", protocol.Database{Kind: protocol.DatabaseMySQL, Service: "db"})
	var out bytes.Buffer
	if err := engine.dump(t.Context(), &out); err != nil {
		t.Fatalf("dump: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(bin, "exec.args"))
	if err != nil {
		t.Fatalf("read exec args: %v", err)
	}
	args := string(raw)
	for _, want := range []string{"--single-transaction", "--default-character-set=utf8mb4", "--loose-set-gtid-purged=OFF", "shop"} {
		if !strings.Contains(args, want) {
			t.Errorf("mysqldump args missing %q: %s", want, args)
		}
	}
}

package daemon

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/protocol"
)

func TestClickhouseError(t *testing.T) {
	for _, test := range []struct{ stderr, want string }{
		{"Received exception from server (version 24.12.6):\nCode: 643. DB::Exception: Received from localhost:9000. DB::Exception: Couldn't open zip archive 'bad.zip'. (CANNOT_UNPACK_ARCHIVE)\n(query: RESTORE ALL FROM File('bad.zip'))\n", "ClickHouse error 643 (CANNOT_UNPACK_ARCHIVE)"},
		{"Code: 608. DB::Exception: Received from localhost:9000. DB::Exception: Cannot restore the table shop.`ada@example.com` because it already contains some data. (CANNOT_RESTORE_TABLE)\n", "ClickHouse error 608 (CANNOT_RESTORE_TABLE)"},
		{"Code: 516. DB::Exception: Received from localhost:9000. DB::Exception: app: Authentication failed: password is incorrect, or there is no user with such name.. (AUTHENTICATION_FAILED)\n", "ClickHouse did not let moin in: moin logs in with the CLICKHOUSE_USER and CLICKHOUSE_PASSWORD of the service"},
		{"sh: clickhouse-client: not found\n", ""},
	} {
		if got := clickhouseError(test.stderr); got != test.want {
			t.Errorf("clickhouseError(%q) = %q, want %q", test.stderr, got, test.want)
		}
	}
	if got := clickhouseQuoted("a`b\\c"); got != "`a\\`b\\\\c`" {
		t.Errorf("clickhouseQuoted = %s", got)
	}
}

func TestClickhouseCheckConfig(t *testing.T) {
	data, err := clickhouseCheckConfig(map[string]string{
		"shard":   "01",
		"replica": "r1 & <a\"b'>",
	})
	if err != nil {
		t.Fatal(err)
	}
	raw := string(data)
	for _, want := range []string{
		`<keeper_server replace="1">`,
		`<tcp_port>9181</tcp_port>`,
		`<hostname>127.0.0.1</hostname>`,
		`<zookeeper replace="1">`,
		`<host>127.0.0.1</host>`,
		`<port>9181</port>`,
		`<macros replace="1">`,
		`<shard>01</shard>`,
		`<replica>r1 &amp; &lt;a&#34;b&#39;&gt;</replica>`,
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("missing %q in:\n%s", want, raw)
		}
	}
	if strings.Index(raw, "<replica>") > strings.Index(raw, "<shard>") {
		t.Errorf("macros not sorted in:\n%s", raw)
	}
	var parsed struct {
		Keeper    clickhouseKeeperServer `xml:"keeper_server"`
		ZooKeeper clickhouseZooKeeper    `xml:"zookeeper"`
		Macros    struct {
			Shard   string `xml:"shard"`
			Replica string `xml:"replica"`
		} `xml:"macros"`
	}
	if err := xml.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("xml.Unmarshal failed: %v\n%s", err, raw)
	}
	if parsed.Keeper.TCPPort != 9181 || parsed.Keeper.RaftConfiguration.Server.Hostname != "127.0.0.1" || parsed.Keeper.RaftConfiguration.Server.Port == 0 {
		t.Errorf("keeper = %+v", parsed.Keeper)
	}
	if parsed.ZooKeeper.Node.Host != "127.0.0.1" || parsed.ZooKeeper.Node.Port != 9181 {
		t.Errorf("zookeeper = %+v", parsed.ZooKeeper)
	}
	if parsed.Macros.Shard != "01" || parsed.Macros.Replica != "r1 & <a\"b'>" {
		t.Errorf("macros = %+v", parsed.Macros)
	}
}

func TestClickhouseCheckConfigEmptyMacros(t *testing.T) {
	data, err := clickhouseCheckConfig(nil)
	if err != nil {
		t.Fatal(err)
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		if _, err := dec.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("invalid xml: %v\n%s", err, data)
		}
	}
}

func TestMirrorArgsExtraArgs(t *testing.T) {
	live := inspected{Image: "sha256:ch"}
	live.Config.Entrypoint = []string{"/entrypoint.sh"}
	args := mirrorArgs("check", live, nil, "-v", "/tmp/check.xml:/etc/clickhouse-server/config.d/zz-test-check.xml:ro")
	want := "run -d --name check --network none -v /tmp/check.xml:/etc/clickhouse-server/config.d/zz-test-check.xml:ro --entrypoint /entrypoint.sh sha256:ch"
	if got := strings.Join(args, " "); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestClickhouseDumpSweepsStaleBackups(t *testing.T) {
	diskDir := t.TempDir()
	backupsDir := filepath.Join(diskDir, "backups")
	if err := os.MkdirAll(backupsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	staleFile := filepath.Join(backupsDir, tempName("stale123.zip"))
	freshFile := filepath.Join(backupsDir, tempName("active456.zip"))
	keepFile := filepath.Join(backupsDir, "user-backup.zip")
	if err := os.WriteFile(staleFile, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(staleFile, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(freshFile, []byte("active"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keepFile, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
case "$1" in
ps) echo "ch-cid" ;;
exec)
	shift
	if [ "$1" = "-i" ]; then shift; fi
	shift
	case "$1" in
	clickhouse-client)
		sql=$(cat)
		case "$sql" in
		*"system.disks"*) echo "`+diskDir+`" ;;
		*"BACKUP ALL"*)
			if [ -e "`+staleFile+`" ]; then echo "stale still present" > "$dir/stale.err"; exit 1; fi
			name=$(printf '%s' "$sql" | sed "s/.*File('\([^']*\)').*/\1/")
			printf 'zipdata' > "`+backupsDir+`/$name"
			;;
		esac
		;;
	sh)
		shift
		sh "$@"
		;;
	cat)
		cat "$2"
		;;
	rm)
		rm -f "$3"
		;;
	esac
	;;
esac
`)
	a := newApps(t.TempDir())
	engine := newClickhouseEngine(newBackups(a), "shop", protocol.Database{Kind: protocol.DatabaseClickHouse, Service: "ch"})
	var out bytes.Buffer
	if err := engine.dump(t.Context(), &out); err != nil {
		t.Fatalf("dump: %v", err)
	}
	if out.String() != "zipdata" {
		t.Fatalf("dump output = %q, want zipdata", out.String())
	}
	if _, err := os.Stat(filepath.Join(bin, "stale.err")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale backup file was still present when BACKUP ALL ran")
	}
	if _, err := os.Stat(staleFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale backup file was not removed")
	}
	if _, err := os.Stat(freshFile); err != nil {
		t.Fatalf("active concurrent backup file was removed: %v", err)
	}
	if _, err := os.Stat(keepFile); err != nil {
		t.Fatalf("non-managed backup file was removed: %v", err)
	}
}

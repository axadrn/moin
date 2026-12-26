package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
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
	if !entrypointDone(ctx, t.container) {
		return false
	}
	return exec.CommandContext(ctx, "docker", "exec", t.container, "clickhouse-client", "--database", "system", "-q", "SELECT 1").Run() == nil
}

func (t clickhouseTarget) answersWithKeeper(ctx context.Context) bool {
	return t.answers(ctx) && exec.CommandContext(ctx, "docker", "exec", t.container, "clickhouse-client", "--database", "system", "-q", "SELECT count() FROM system.zookeeper WHERE path = '/'").Run() == nil
}

func (t clickhouseTarget) hasKeeper(ctx context.Context) (bool, error) {
	_, err := t.sql(ctx, `SELECT count() FROM system.zookeeper WHERE path = '/';`)
	if err == nil {
		return true, nil
	}
	msg := err.Error()
	if strings.Contains(msg, "(NO_ZOOKEEPER)") || strings.Contains(msg, "(UNKNOWN_TABLE)") {
		return false, nil
	}
	if strings.Contains(msg, "KEEPER") {
		return true, nil
	}
	return false, err
}

func (t clickhouseTarget) hasReplicated(ctx context.Context) (bool, error) {
	out, err := t.sql(ctx, `SELECT (SELECT count() FROM system.tables WHERE database NOT IN (`+clickhouseOwn+`) AND engine LIKE 'Replicated%') + (SELECT count() FROM system.databases WHERE name NOT IN (`+clickhouseOwn+`) AND engine = 'Replicated');`)
	if err != nil {
		return false, err
	}
	if out != "" && out != "0" {
		return true, nil
	}
	return t.hasKeeper(ctx)
}

func (t clickhouseTarget) macros(ctx context.Context) (map[string]string, error) {
	out, err := t.sql(ctx, `SELECT macro, substitution FROM system.macros FORMAT JSONEachRow;`)
	if err != nil || out == "" {
		return nil, err
	}
	macros := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		var row struct {
			Macro        string `json:"macro"`
			Substitution string `json:"substitution"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return nil, err
		}
		if row.Macro != "" {
			macros[row.Macro] = row.Substitution
		}
	}
	return macros, nil
}

type clickhouseMacros map[string]string

func (m clickhouseMacros) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	start.Attr = append(start.Attr, xml.Attr{Name: xml.Name{Local: "replace"}, Value: "1"})
	if err := e.EncodeToken(start); err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(m)) {
		if key == "" {
			continue
		}
		elem := xml.StartElement{Name: xml.Name{Local: key}}
		if err := e.EncodeElement(m[key], elem); err != nil {
			return err
		}
	}
	return e.EncodeToken(start.End())
}

type clickhouseKeeperCoord struct {
	OperationTimeoutMs int    `xml:"operation_timeout_ms"`
	SessionTimeoutMs   int    `xml:"session_timeout_ms"`
	RaftLogsLevel      string `xml:"raft_logs_level"`
}

type clickhouseRaftServer struct {
	ID       int    `xml:"id"`
	Hostname string `xml:"hostname"`
	Port     int    `xml:"port"`
}

type clickhouseRaftConfig struct {
	Server clickhouseRaftServer `xml:"server"`
}

type clickhouseKeeperServer struct {
	Replace              string                `xml:"replace,attr"`
	TCPPort              int                   `xml:"tcp_port"`
	ServerID             int                   `xml:"server_id"`
	LogStoragePath       string                `xml:"log_storage_path"`
	SnapshotStoragePath  string                `xml:"snapshot_storage_path"`
	CoordinationSettings clickhouseKeeperCoord `xml:"coordination_settings"`
	RaftConfiguration    clickhouseRaftConfig  `xml:"raft_configuration"`
}

type clickhouseZooNode struct {
	Host string `xml:"host"`
	Port int    `xml:"port"`
}

type clickhouseZooKeeper struct {
	Replace string            `xml:"replace,attr"`
	Node    clickhouseZooNode `xml:"node"`
}

type clickhouseConfigXML struct {
	XMLName      xml.Name               `xml:"clickhouse"`
	KeeperServer clickhouseKeeperServer `xml:"keeper_server"`
	ZooKeeper    clickhouseZooKeeper    `xml:"zookeeper"`
	Macros       clickhouseMacros       `xml:"macros"`
}

func clickhouseCheckConfig(macros map[string]string) ([]byte, error) {
	cfg := clickhouseConfigXML{
		KeeperServer: clickhouseKeeperServer{
			Replace:             "1",
			TCPPort:             9181,
			ServerID:            1,
			LogStoragePath:      "/var/lib/clickhouse/coordination/log",
			SnapshotStoragePath: "/var/lib/clickhouse/coordination/snapshots",
			CoordinationSettings: clickhouseKeeperCoord{
				OperationTimeoutMs: 10000,
				SessionTimeoutMs:   30000,
				RaftLogsLevel:      "warning",
			},
			RaftConfiguration: clickhouseRaftConfig{
				Server: clickhouseRaftServer{ID: 1, Hostname: "127.0.0.1", Port: 9234},
			},
		},
		ZooKeeper: clickhouseZooKeeper{
			Replace: "1",
			Node:    clickhouseZooNode{Host: "127.0.0.1", Port: 9181},
		},
		Macros: clickhouseMacros(macros),
	}
	out, err := xml.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(append([]byte(xml.Header), out...), '\n'), nil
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

func (t clickhouseTarget) sweepBackups(ctx context.Context, dir string) {
	script := `[ -d "$1" ] || exit 0; find "$1" -maxdepth 1 -type f -name '` + tempName("*.zip") + `' -mmin +60 -exec rm -f -- {} +`
	if err := t.run(ctx, nil, io.Discard, "sh", "-c", script, "sh", dir); err != nil {
		slog.Warn("clickhouse: remove old backup files", "error", err)
	}
}

func (e *clickhouseEngine) dump(ctx context.Context, w io.Writer) error {
	t, err := e.target(ctx)
	if err != nil {
		return err
	}
	name, file, err := t.backupFile(ctx)
	if err != nil {
		return err
	}
	t.sweepBackups(ctx, path.Dir(file))
	defer t.run(context.WithoutCancel(ctx), nil, io.Discard, "rm", "-f", file)
	if _, err := t.sql(ctx, `BACKUP ALL EXCEPT DATABASES system, INFORMATION_SCHEMA, information_schema TO File('`+name+`');`); err != nil {
		return err
	}
	return t.run(ctx, nil, w, "cat", file)
}

const clickhouseLoad = `d=$(dirname "$1")
if [ ! -d "$d" ]; then
	mkdir -p "$d" || exit 1
	chown clickhouse:clickhouse "$d" 2>/dev/null || chmod 1777 "$d" || exit 1
fi
cat > "$1" && chmod a+r "$1"`

func (t clickhouseTarget) load(ctx context.Context, zip io.Reader, allowNonEmpty bool) error {
	name, file, err := t.backupFile(ctx)
	if err != nil {
		return err
	}
	defer t.run(context.WithoutCancel(ctx), nil, io.Discard, "rm", "-f", file)
	if err := t.run(ctx, zip, io.Discard, "sh", "-c", clickhouseLoad, "sh", file); err != nil {
		return err
	}
	statement := `RESTORE ALL FROM File('` + name + `')`
	if allowNonEmpty {
		statement += ` SETTINGS allow_non_empty_tables = true`
	}
	_, err = t.sql(ctx, statement+`;`)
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
	replicated, err := t.hasReplicated(ctx)
	if err != nil {
		return err
	}
	if replicated {
		if err := waitFor(ctx, t.container, t.answersWithKeeper); err != nil {
			return err
		}
	}
	databases, err := t.databases(ctx)
	if err != nil {
		return err
	}
	drop := ""
	for _, name := range databases {
		drop += "DROP DATABASE IF EXISTS " + clickhouseQuoted(name) + " SYNC;\n"
	}
	if drop != "" {
		if _, err := t.sql(ctx, drop); err != nil {
			return err
		}
	}
	return t.load(ctx, zip, replicated)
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
	extraArgs, ready, cleanConfig, err := e.prepareCheckMirror(ctx, t, check)
	if err != nil {
		return notChecked{err}
	}
	defer cleanConfig()
	if err := e.b.apps.mirror(ctx, t.container, name, nil, ready, extraArgs...); err != nil {
		return notChecked{fmt.Errorf("start a ClickHouse for the check: %w", err)}
	}
	if err := check.load(ctx, from.backup, false); err != nil {
		return err
	}
	return check.read(ctx)
}

func (e *clickhouseEngine) prepareCheckMirror(ctx context.Context, t, check clickhouseTarget) ([]string, func(context.Context) bool, func(), error) {
	replicated, err := t.hasReplicated(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("check whether ClickHouse uses replication: %w", err)
	}
	if !replicated {
		return nil, check.answers, func() {}, nil
	}
	configPath, err := e.writeCheckConfig(ctx, t)
	if err != nil {
		return nil, nil, nil, err
	}
	extraArgs := []string{"-v", configPath + ":/etc/clickhouse-server/config.d/zz-" + build.Name + "-check.xml:ro"}
	return extraArgs, check.answersWithKeeper, func() { _ = os.Remove(configPath) }, nil
}

func (e *clickhouseEngine) writeCheckConfig(ctx context.Context, t clickhouseTarget) (string, error) {
	macros, err := t.macros(ctx)
	if err != nil {
		return "", fmt.Errorf("read ClickHouse settings: %w", err)
	}
	configData, err := clickhouseCheckConfig(macros)
	if err != nil {
		return "", fmt.Errorf("write ClickHouse check config: %w", err)
	}
	if err := os.MkdirAll(e.b.apps.tempDir(), 0o700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(e.b.apps.tempDir(), tempName("ch-check-*.xml"))
	if err != nil {
		return "", err
	}
	configPath := file.Name()
	_, writeErr := file.Write(configData)
	if err := errors.Join(writeErr, file.Chmod(0o644), file.Close()); err != nil {
		_ = os.Remove(configPath)
		return "", err
	}
	return configPath, nil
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

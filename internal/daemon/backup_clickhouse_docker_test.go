//go:build docker

package daemon

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/protocol"
)

func TestBackupClickhouse(t *testing.T) {
	for _, tc := range []struct {
		name        string
		image       string
		environment map[string]string
		replicated  bool
	}{
		{
			name:        "clickhouse/clickhouse-server:24.12-alpine",
			image:       "clickhouse/clickhouse-server:24.12-alpine",
			environment: map[string]string{"CLICKHOUSE_SKIP_USER_SETUP": "1"},
		},
		{
			name:        "clickhouse/clickhouse-server:25.8",
			image:       "clickhouse/clickhouse-server:25.8",
			environment: map[string]string{"CLICKHOUSE_USER": "app", "CLICKHOUSE_PASSWORD": "s3'cret\" x", "CLICKHOUSE_DB": "shop"},
		},
		{
			name:        "clickhouse/clickhouse-server:25.8 replicated",
			image:       "clickhouse/clickhouse-server:25.8",
			environment: map[string]string{"CLICKHOUSE_USER": "app", "CLICKHOUSE_PASSWORD": "s3'cret\" x", "CLICKHOUSE_DB": "shop"},
			replicated:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) { testBackupClickhouse(t, tc.image, tc.environment, tc.replicated) })
	}
}

func testBackupClickhouse(t *testing.T, image string, environment map[string]string, replicated bool) {
	app := fmt.Sprintf("bk-ch-%d", time.Now().UnixNano()%1e6)
	events := map[string]any{"image": image, "environment": environment}
	if replicated {
		configPath := filepath.Join(t.TempDir(), "keeper.xml")
		cfg, err := clickhouseCheckConfig(map[string]string{"shard": "01", "replica": "r1"})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(configPath, cfg, 0o644); err != nil {
			t.Fatal(err)
		}
		events["volumes"] = []string{configPath + ":/etc/clickhouse-server/config.d/keeper.xml:ro"}
	}
	compose := map[string]any{"services": map[string]any{
		"web":    map[string]any{"image": "alpine:latest", "command": []string{"sleep", "infinity"}, "init": true},
		"events": events,
	}}
	database := protocol.Database{Path: protocol.ServiceKey(protocol.DatabaseClickHouse, "events"), Kind: protocol.DatabaseClickHouse, Service: "events"}
	test := newBackupTest(t, app, compose, database)
	engine := newClickhouseEngine(test.b, app, database)
	target, err := engine.target(test.ctx)
	if err == nil {
		ready := target.answers
		if replicated {
			ready = target.answersWithKeeper
		}
		err = waitFor(test.ctx, target.container, ready)
	}
	if err != nil {
		t.Fatal(err)
	}
	sql := func(statements string) string {
		t.Helper()
		out, err := target.sql(test.ctx, statements)
		if err != nil {
			t.Fatalf("%s: %v", statements, err)
		}
		return out
	}
	rows := func() string {
		return sql("SELECT arrayStringConcat(groupArray(body), ',') FROM (SELECT body FROM shop.notes ORDER BY id);")
	}
	notesEngine := "MergeTree"
	if replicated {
		notesEngine = "ReplicatedMergeTree('/clickhouse/tables/{shard}/notes', '{replica}')"
	}
	sql("CREATE DATABASE IF NOT EXISTS shop;" +
		"CREATE TABLE shop.notes (id UInt64, body String) ENGINE = " + notesEngine + " ORDER BY id;" +
		"CREATE TABLE shop.`odd ``name` (id UInt64) ENGINE = Log;" +
		"CREATE MATERIALIZED VIEW shop.counted ENGINE = SummingMergeTree ORDER BY body AS SELECT body, count() AS times FROM shop.notes GROUP BY body;" +
		"INSERT INTO shop.notes VALUES (1, 'a'), (2, 'b');" +
		"INSERT INTO shop.`odd ``name` VALUES (7);" +
		"CREATE TABLE default.visits (id UInt64) ENGINE = MergeTree ORDER BY id;" +
		"INSERT INTO default.visits SELECT number FROM numbers(1000);")
	if got, err := target.hasReplicated(test.ctx); err != nil || got != replicated {
		t.Fatalf("hasReplicated = %v %v, want %v", got, err, replicated)
	}
	if replicated {
		macros, err := target.macros(test.ctx)
		if err != nil || macros["shard"] != "01" || macros["replica"] != "r1" {
			t.Fatalf("macros = %v %v", macros, err)
		}
	}
	if size, err := engine.Size(test.ctx); err != nil || size == 0 {
		t.Fatalf("the size: %d %v", size, err)
	}

	test.b.tick(test.ctx)
	first := test.list()[0]
	test.b.saveStates()
	if status := newBackups(test.a).status(test.ctx, app, database, false); status.CheckError != "" || status.CheckedBackup != first.ID {
		t.Fatalf("the first backup was not checked before its upload: %+v", status)
	}
	sql("INSERT INTO shop.notes VALUES (3, 'c'); CREATE DATABASE later; CREATE TABLE later.things (id UInt64) ENGINE = MergeTree ORDER BY id;")
	second := test.backupNow()
	test.encryptedForBoth(second)

	from := mustBackup(t, test, second.ID)
	if from.size == 0 {
		t.Fatal("the backup carries no note of its size")
	}
	start := make([]byte, 4)
	if _, err := from.backup.Read(start); err != nil || string(start) != "PK\x03\x04" {
		t.Fatalf("the backup is no zip: %q %v", start, err)
	}
	if out, _ := exec.Command("docker", "exec", target.container, "ls", "/var/lib/clickhouse/backups").Output(); len(bytes.TrimSpace(out)) != 0 {
		t.Fatalf("a backup left its zip in the ClickHouse: %s", out)
	}

	if state := test.restore(protocol.BackupRestore{Backup: first.ID}); state.State != protocol.RestoreDone {
		t.Fatalf("restore to the first backup: %+v", state)
	}
	if got := rows(); got != "a,b" || !test.running() {
		t.Fatalf("after the restore: %q, running %v", got, test.running())
	}
	sql("INSERT INTO shop.notes VALUES (9, 'a'); ALTER TABLE shop.notes DELETE WHERE id = 9 SETTINGS mutations_sync = 1;")
	if got := sql("SELECT (SELECT count() FROM default.visits), (SELECT id FROM shop.`odd ``name`), (SELECT sum(times) FROM shop.counted WHERE body = 'a'), (SELECT count() FROM system.databases WHERE name = 'later');"); got != "1000\t7\t2\t0" {
		t.Fatalf("after the restore: %q", got)
	}
	undos, _ := engine.Undos(test.ctx)
	if len(undos) != 1 || undos[0].Size == 0 {
		t.Fatalf("undos %+v", undos)
	}
	if state := test.restore(protocol.BackupRestore{Undo: undos[0].ID}); state.State != protocol.RestoreDone {
		t.Fatalf("undo: %+v", state)
	}
	if got := rows(); got != "a,b,c" {
		t.Fatalf("after the undo: %q", got)
	}
	if undos, _ := engine.Undos(test.ctx); len(undos) != 1 {
		t.Fatalf("undos after the undo: %+v", undos)
	}

	if why := test.check(); why != "" {
		t.Fatalf("the check failed: %s", why)
	}
	if out, _ := exec.Command("docker", "ps", "-a", "-q", "--filter", "name="+tempName("check-")).Output(); len(bytes.TrimSpace(out)) != 0 {
		t.Fatalf("the check left its container: %s", out)
	}

	test.putBroken()
	broken := test.list()[0]
	if state := test.restore(protocol.BackupRestore{Backup: broken.ID}); state.State != protocol.RestoreFailed || !strings.Contains(state.Error, "as it was before") {
		t.Fatalf("restore to a broken backup: %+v", state)
	}
	if got := rows(); got != "a,b,c" || !test.running() {
		t.Fatalf("after the restore to a broken backup: %q, running %v", got, test.running())
	}

	for _, step := range []string{"before", "halfway"} {
		others, err := test.b.otherServices(app, "events")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := test.b.apps.stopServices(test.ctx, app, others...); err != nil {
			t.Fatal(err)
		}
		mark := test.killed()
		if step == "halfway" {
			if err := engine.keep(test.ctx, mark.Undo); err != nil {
				t.Fatal(err)
			}
			sql("DROP DATABASE later SYNC; TRUNCATE TABLE shop.notes;")
		}
		test.b.recover(test.ctx)
		state := test.stateOf(mark.ID)
		if state.State != protocol.RestoreFailed || !strings.Contains(state.Error, "as it was before") {
			t.Fatalf("cut off %s: %+v", step, state)
		}
		if got := rows(); got != "a,b,c" || !test.running() {
			t.Fatalf("cut off %s: %q, running %v", step, got, test.running())
		}
	}
	if undos, _ := engine.Undos(test.ctx); len(undos) != 1 {
		t.Fatalf("a restore that was cut off left its undo: %+v", undos)
	}

	if why := test.check(); !strings.Contains(why, "did not restore") {
		t.Fatalf("a broken backup passed the check: %q", why)
	}
	if listed, err := test.listed(); err != nil || len(listed) != 1 || listed[0].Database != "clickhouse-events" || listed[0].Kind != "clickhouse" {
		t.Fatalf("listed %+v %v", listed, err)
	}
}

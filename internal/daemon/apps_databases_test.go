package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/axadrn/moin/protocol"
)

func TestDatabaseKind(t *testing.T) {
	cases := []struct {
		image string
		want  string
	}{
		{"postgres", protocol.DatabasePostgres},
		{"postgres:17", protocol.DatabasePostgres},
		{"docker.io/library/postgres:16", protocol.DatabasePostgres},
		{"index.docker.io/library/postgres:17@sha256:deadbeef", protocol.DatabasePostgres},
		{"postgis/postgis:16-3.4", protocol.DatabasePostgres},
		{"docker.io/postgis/postgis:17-3.5", protocol.DatabasePostgres},
		{"pgvector/pgvector:pg17", protocol.DatabasePostgres},
		{"timescale/timescaledb:latest-pg16", protocol.DatabasePostgres},
		{"timescale/timescaledb-ha:pg17", protocol.DatabasePostgres},
		{"docker.io/timescale/timescaledb-ha:pg16", protocol.DatabasePostgres},
		{"bitnami/postgresql:16", protocol.DatabasePostgres},
		{"docker.io/bitnami/postgresql:17", protocol.DatabasePostgres},
		{"mysql:8", protocol.DatabaseMySQL},
		{"docker.io/library/mysql:8.4", protocol.DatabaseMySQL},
		{"mariadb:11", protocol.DatabaseMySQL},
		{"docker.io/library/mariadb:11", protocol.DatabaseMySQL},
		{"index.docker.io/library/mariadb:11@sha256:deadbeef", protocol.DatabaseMySQL},
		{"bitnami/mysql:8.4", protocol.DatabaseMySQL},
		{"bitnami/mariadb:11", protocol.DatabaseMySQL},
		{"mongo:8", protocol.DatabaseMongo},
		{"docker.io/library/mongo:7.0", protocol.DatabaseMongo},
		{"bitnami/mongodb:7.0", protocol.DatabaseMongo},
		{"docker.io/bitnami/mongodb:8", protocol.DatabaseMongo},
		{"clickhouse:24", protocol.DatabaseClickHouse},
		{"clickhouse/clickhouse-server:24.12-alpine", protocol.DatabaseClickHouse},
		{"docker.io/clickhouse/clickhouse-server:25.8", protocol.DatabaseClickHouse},
		{"bitnami/clickhouse:24", protocol.DatabaseClickHouse},
		{"", ""},
		{"shop-web:1", ""},
		{"redis:8", ""},
		{"valkey/valkey:9", ""},
		{"postgres-exporter:latest", ""},
		{"mysql-backup:1", ""},
		{"mongo-express:1", ""},
		{"registry.example/postgres:17", ""},
		{"localhost:5000/postgres:17", ""},
		{"localhost:5000/postgres", ""},
		{"custom/timescaledb:16", ""},
	}
	for _, tc := range cases {
		if got := databaseKind(tc.image); got != tc.want {
			t.Errorf("databaseKind(%q) = %q, want %q", tc.image, got, tc.want)
		}
	}
}

func TestScanDatabasesVariantsAndKeys(t *testing.T) {
	dir := t.TempDir()
	composeJSON := filepath.Join(dir, "compose.json")
	config := composeConfig{
		Services: map[string]composeService{
			"web":        {Image: "shop-web:1"},
			"cache":      {Image: "redis:8"},
			"pg":         {Image: "postgres:17"},
			"geo":        {Image: "postgis/postgis:16-3.4"},
			"vec":        {Image: "pgvector/pgvector:pg17"},
			"ts":         {Image: "timescale/timescaledb-ha:pg17"},
			"bpg":        {Image: "bitnami/postgresql:16"},
			"my":         {Image: "mysql:8"},
			"ma":         {Image: "mariadb:11"},
			"bmy":        {Image: "bitnami/mysql:8.4"},
			"bma":        {Image: "bitnami/mariadb:11"},
			"mo":         {Image: "mongo:8"},
			"bmo":        {Image: "bitnami/mongodb:7.0"},
			"ch":         {Image: "clickhouse/clickhouse-server:24.12-alpine"},
			"chshort":    {Image: "clickhouse:24"},
			"bch":        {Image: "bitnami/clickhouse:24"},
			"pgexporter": {Image: "postgres-exporter:latest"},
			"privatepg":  {Image: "registry.example/postgres:17"},
		},
	}
	body, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(composeJSON, body, 0o600); err != nil {
		t.Fatal(err)
	}
	found, noBackup, err := newApps(dir).scanDatabases(context.Background(), composeJSON)
	if err != nil {
		t.Fatal(err)
	}
	want := []protocol.Database{
		{Path: "clickhouse-bch", Kind: protocol.DatabaseClickHouse, Service: "bch"},
		{Path: "mysql-bma", Kind: protocol.DatabaseMySQL, Service: "bma"},
		{Path: "mongo-bmo", Kind: protocol.DatabaseMongo, Service: "bmo"},
		{Path: "mysql-bmy", Kind: protocol.DatabaseMySQL, Service: "bmy"},
		{Path: "postgres-bpg", Kind: protocol.DatabasePostgres, Service: "bpg"},
		{Path: "clickhouse-ch", Kind: protocol.DatabaseClickHouse, Service: "ch"},
		{Path: "clickhouse-chshort", Kind: protocol.DatabaseClickHouse, Service: "chshort"},
		{Path: "postgres-geo", Kind: protocol.DatabasePostgres, Service: "geo"},
		{Path: "mysql-ma", Kind: protocol.DatabaseMySQL, Service: "ma"},
		{Path: "mongo-mo", Kind: protocol.DatabaseMongo, Service: "mo"},
		{Path: "mysql-my", Kind: protocol.DatabaseMySQL, Service: "my"},
		{Path: "postgres-pg", Kind: protocol.DatabasePostgres, Service: "pg"},
		{Path: "postgres-ts", Kind: protocol.DatabasePostgres, Service: "ts"},
		{Path: "postgres-vec", Kind: protocol.DatabasePostgres, Service: "vec"},
	}
	if !reflect.DeepEqual(found, want) {
		t.Errorf("found %+v, want %+v", found, want)
	}
	if len(noBackup) != 0 {
		t.Errorf("noBackup = %+v, want empty", noBackup)
	}
}

func TestSQLiteFilesDeepNesting(t *testing.T) {
	root := t.TempDir()
	deepDir := filepath.Join(root, "a", "b", "c", "d")
	if err := os.MkdirAll(deepDir, 0o755); err != nil {
		t.Fatal(err)
	}
	deepDB := filepath.Join(deepDir, "app.db")
	if err := os.WriteFile(deepDB, fakeSQLiteHeader(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deepDir, "app.db.moin-restore"), fakeSQLiteHeader(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deepDir, "notes.txt"), []byte("plain"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(deepDB, filepath.Join(deepDir, "link.db")); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "ext.db"), fakeSQLiteHeader(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "linkdir")); err != nil {
		t.Fatal(err)
	}

	got := sqliteFiles(root)
	want := []string{deepDB}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sqliteFiles = %v, want %v", got, want)
	}
}

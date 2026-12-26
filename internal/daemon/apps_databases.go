package daemon

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

const noBackupText = build.Name + " cannot back up this database"

func (a *apps) scanDatabases(ctx context.Context, composeJSON string) (databases, noBackup []protocol.Database, err error) {
	body, err := os.ReadFile(composeJSON)
	if err != nil {
		return nil, nil, err
	}
	var config composeConfig
	if err := json.Unmarshal(body, &config); err != nil {
		return nil, nil, err
	}
	names := slices.Sorted(maps.Keys(config.Services))
	databases = a.scanSQLiteDatabases(ctx, config, names)
	noBackup = []protocol.Database{}
	named := imagesIn(filepath.Join(filepath.Dir(composeJSON), "base.json"))
	for _, name := range names {
		service := config.Services[name]
		service.Image = cmp.Or(named[name], service.Image)
		if kind := databaseKind(service.Image); kind != "" {
			databases = append(databases, protocol.Database{Path: protocol.ServiceKey(kind, name), Kind: kind, Service: name})
			continue
		}
		if a.unknownPostgres(ctx, config, service) {
			noBackup = append(noBackup, protocol.Database{Path: protocol.ServiceKey(protocol.DatabasePostgres, name), Kind: protocol.DatabasePostgres, Service: name})
		}
	}
	return databases, noBackup, nil
}

func (a *apps) scanSQLiteDatabases(ctx context.Context, config composeConfig, names []string) []protocol.Database {
	databases := []protocol.Database{}
	for _, name := range names {
		for _, mount := range config.Services[name].Volumes {
			if folder, err := a.mountFolder(ctx, config, mount); err == nil && folder != "" {
				databases = addSQLiteFiles(databases, folder, mount.Target)
			}
		}
	}
	return databases
}

func (a *apps) mountFolder(ctx context.Context, config composeConfig, mount composeMount) (string, error) {
	switch mount.Type {
	case "bind":
		return mount.Source, nil
	case "volume":
		name := config.Volumes[mount.Source].Name
		if name == "" {
			return "", nil
		}
		folder, err := a.output(ctx, "docker", "volume", "inspect", "-f", "{{.Mountpoint}}", name)
		if err != nil {
			return "", fmt.Errorf("inspect volume %s: %w", name, err)
		}
		return strings.TrimSpace(folder), nil
	}
	return "", nil
}

func addSQLiteFiles(databases []protocol.Database, folder, target string) []protocol.Database {
	for _, file := range sqliteFiles(folder) {
		known := slices.ContainsFunc(databases, func(d protocol.Database) bool { return d.HostPath == file })
		if known {
			continue
		}
		relative, _ := filepath.Rel(folder, file)
		databases = append(databases, protocol.Database{Path: filepath.Join(target, relative), HostPath: file, HostFolder: folder})
	}
	return databases
}

func (a *apps) unknownPostgres(ctx context.Context, config composeConfig, service composeService) bool {
	for _, mount := range service.Volumes {
		if folder, err := a.mountFolder(ctx, config, mount); err == nil && hasPostgresData(folder) {
			return true
		}
	}
	return false
}

func hasPostgresData(folder string) bool {
	if folder == "" {
		return false
	}
	for _, pattern := range []string{"PG_VERSION", "*/PG_VERSION", "*/*/PG_VERSION"} {
		found, _ := filepath.Glob(filepath.Join(folder, pattern))
		if len(found) > 0 {
			return true
		}
	}
	return false
}

var databaseImages = []struct {
	image  string
	prefix bool
	kind   string
}{
	{image: "postgres", kind: protocol.DatabasePostgres},
	{image: "postgis/postgis", kind: protocol.DatabasePostgres},
	{image: "pgvector/pgvector", kind: protocol.DatabasePostgres},
	{image: "timescale/timescaledb", prefix: true, kind: protocol.DatabasePostgres},
	{image: "bitnami/postgresql", kind: protocol.DatabasePostgres},
	{image: "mysql", kind: protocol.DatabaseMySQL},
	{image: "mariadb", kind: protocol.DatabaseMySQL},
	{image: "bitnami/mysql", kind: protocol.DatabaseMySQL},
	{image: "bitnami/mariadb", kind: protocol.DatabaseMySQL},
	{image: "mongo", kind: protocol.DatabaseMongo},
	{image: "bitnami/mongodb", kind: protocol.DatabaseMongo},
	{image: "clickhouse", kind: protocol.DatabaseClickHouse},
	{image: "clickhouse/clickhouse-server", kind: protocol.DatabaseClickHouse},
	{image: "bitnami/clickhouse", kind: protocol.DatabaseClickHouse},
}

func plainImage(image string) string {
	image, _, _ = strings.Cut(image, "@")
	lastSlash := strings.LastIndex(image, "/")
	lastColon := strings.LastIndex(image, ":")
	if lastColon > lastSlash {
		image = image[:lastColon]
	}
	image = strings.TrimPrefix(image, "docker.io/")
	image = strings.TrimPrefix(image, "index.docker.io/")
	return strings.TrimPrefix(image, "library/")
}

func databaseKind(image string) string {
	name := plainImage(image)
	for _, entry := range databaseImages {
		if entry.image == name || (entry.prefix && strings.HasPrefix(name, entry.image)) {
			return entry.kind
		}
	}
	return ""
}

func sqliteFiles(dir string) []string {
	files := []string{}
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if path != dir && backupFile(entry.Name()) {
			return skipIfDir(entry)
		}
		if entry.Type().IsRegular() && isSQLite(path) {
			files = append(files, path)
		}
		return nil
	})
	return files
}

func isSQLite(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	header := make([]byte, 100)
	_, err = io.ReadFull(file, header)
	if err != nil || !bytes.Equal(header[:16], []byte("SQLite format 3\x00")) {
		return false
	}
	size := int(header[16])<<8 | int(header[17])
	return size == 1 || (size >= 512 && size <= 32768 && size&(size-1) == 0)
}

func (a *apps) findNewDatabases(ctx context.Context, app string) (protocol.Detected, bool) {
	unlock, ok := tryFileLock(a.lockFile(app))
	if !ok {
		return a.live(app), false
	}
	defer unlock()
	current := a.current(app)
	if current == 0 {
		return protocol.Detected{}, false
	}
	dir := a.deployDir(app, current)
	saved, err := readDeploy(dir)
	if err != nil {
		return protocol.Detected{}, false
	}
	detected := saved.Detected
	databases, noBackup, err := a.scanDatabases(ctx, a.composeJSON(app))
	if err != nil {
		return detected, false
	}
	changed := !slices.Equal(detected.NoBackup, noBackup)
	detected.NoBackup = noBackup
	for _, database := range databases {
		if !slices.Contains(detected.Databases, database) {
			detected.Databases = append(detected.Databases, database)
			changed = true
		}
	}
	if changed {
		if err := changeDeploy(dir, func(r *deployJSON) { r.Detected = detected }); err != nil {
			return detected, false
		}
	}
	return detected, changed
}

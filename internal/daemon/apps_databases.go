package daemon

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

const noBackupText = build.Name + " cannot back up this database"

const cacheText = "cache, not backed up"

func (a *apps) scanDatabases(ctx context.Context, composeJSON string) (databases, noBackup, caches []protocol.Database, err error) {
	body, err := os.ReadFile(composeJSON)
	if err != nil {
		return nil, nil, nil, err
	}
	var config composeConfig
	if err := json.Unmarshal(body, &config); err != nil {
		return nil, nil, nil, err
	}
	databases, noBackup = []protocol.Database{}, []protocol.Database{}
	names := slices.Sorted(maps.Keys(config.Services))
	for _, name := range names {
		for _, mount := range config.Services[name].Volumes {
			folder := a.mountFolder(ctx, config, mount)
			if folder != "" {
				databases = addSQLiteFiles(databases, folder, mount.Target)
			}
		}
	}
	named := imagesIn(filepath.Join(filepath.Dir(composeJSON), "base.json"))
	for _, name := range names {
		service := config.Services[name]
		service.Image = cmp.Or(named[name], service.Image)
		if postgresImage(service.Image) {
			databases = append(databases, protocol.Database{Path: protocol.PostgresKey(name), Kind: protocol.DatabasePostgres, Service: name})
			continue
		}
		if mysqlImage(service.Image) {
			databases = append(databases, protocol.Database{Path: protocol.MySQLKey(name), Kind: protocol.DatabaseMySQL, Service: name})
			continue
		}
		if kind := serviceDatabase(service); kind != "" {
			database := protocol.Database{Path: protocol.ServiceKey(kind, name), Kind: kind, Service: name}
			if kind == protocol.DatabaseRedis && !mountsRedisData(service) {
				caches = append(caches, database)
				continue
			}
			databases = append(databases, database)
			continue
		}
		if a.unknownPostgres(ctx, config, service) {
			noBackup = append(noBackup, protocol.Database{Path: protocol.PostgresKey(name), Kind: protocol.DatabasePostgres, Service: name})
		}
	}
	return databases, noBackup, caches, nil
}

func mountsRedisData(service composeService) bool {
	return slices.ContainsFunc(service.Volumes, func(mount composeMount) bool { return path.Clean(mount.Target) == "/data" })
}

func (a *apps) mountFolder(ctx context.Context, config composeConfig, mount composeMount) string {
	switch mount.Type {
	case "bind":
		return mount.Source
	case "volume":
		name := config.Volumes[mount.Source].Name
		if name == "" {
			return ""
		}
		folder, err := a.output(ctx, "docker", "volume", "inspect", "-f", "{{.Mountpoint}}", name)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(folder)
	}
	return ""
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
		if hasPostgresData(a.mountFolder(ctx, config, mount)) {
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

func postgresImage(image string) bool {
	name := plainImage(image)
	switch name {
	case "postgres", "postgis/postgis", "pgvector/pgvector":
		return true
	}
	return strings.HasPrefix(name, "timescale/timescaledb")
}

func mysqlImage(image string) bool {
	name := plainImage(image)
	return name == "mysql" || name == "mariadb"
}

func serviceDatabase(service composeService) string {
	switch plainImage(service.Image) {
	case "mongo":
		return protocol.DatabaseMongo
	case "clickhouse", "clickhouse/clickhouse-server":
		return protocol.DatabaseClickHouse
	case "redis", "valkey/valkey":
		return protocol.DatabaseRedis
	}
	return ""
}

func sqliteFiles(dir string) []string {
	files := []string{}
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if backupFile(entry.Name()) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			if relative, _ := filepath.Rel(dir, path); strings.Count(relative, string(filepath.Separator)) >= 3 {
				return filepath.SkipDir
			}
			return nil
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

func (a *apps) liveDatabases(app string) []protocol.Database {
	return a.live(app).Databases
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
	dir := a.releaseDir(app, current)
	release, err := readRelease(dir)
	if err != nil {
		return protocol.Detected{}, false
	}
	detected := release.Detected
	databases, noBackup, caches, err := a.scanDatabases(ctx, a.composeJSON(app))
	if err != nil {
		return detected, false
	}
	changed := !slices.Equal(detected.NoBackup, noBackup) || !slices.Equal(detected.Caches, caches)
	detected.NoBackup, detected.Caches = noBackup, caches
	for _, database := range databases {
		if !slices.Contains(detected.Databases, database) {
			detected.Databases = append(detected.Databases, database)
			changed = true
		}
	}
	if changed {
		if err := changeRelease(dir, func(r *releaseJSON) { r.Detected = detected }); err != nil {
			return detected, false
		}
	}
	return detected, changed
}

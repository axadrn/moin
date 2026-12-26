package daemon

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/axadrn/moin/protocol"
)

func setupFilesApp(t *testing.T) (b *backups, bindData, mediaVol, sharedVol string) {
	t.Helper()
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	stateDir := t.TempDir()
	a := newApps(stateDir)
	appDir := a.appDir("shop")
	bindData = filepath.Join(appDir, "volumes", "data")
	pgBind := filepath.Join(appDir, "volumes", "pgdata")
	roBind := filepath.Join(appDir, "volumes", "readonly")
	mediaVol = filepath.Join(t.TempDir(), "media")
	sharedVol = filepath.Join(t.TempDir(), "shared")
	pgVol := filepath.Join(t.TempDir(), "pgvol")
	for _, dir := range []string{bindData, pgBind, roBind, mediaVol, sharedVol, pgVol} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	binDir := t.TempDir()
	fakeDocker := "#!/bin/sh\n" +
		"if [ \"$1\" = \"volume\" ] && [ \"$2\" = \"inspect\" ]; then\n" +
		"  case \"$5\" in\n" +
		"    shop_media) echo '" + mediaVol + "' ;;\n" +
		"    shop_shared) echo '" + sharedVol + "' ;;\n" +
		"    shop_pgvol) echo '" + pgVol + "' ;;\n" +
		"    *) exit 1 ;;\n" +
		"  esac\n" +
		"  exit 0\n" +
		"fi\n" +
		"exit 0\n"
	if err := os.WriteFile(filepath.Join(binDir, "docker"), []byte(fakeDocker), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
	compose := composeConfig{
		Services: map[string]composeService{
			"web": {
				Volumes: []composeMount{
					{Type: "bind", Source: bindData, Target: "/data"},
					{Type: "bind", Source: pgBind, Target: "/pg-shared"},
					{Type: "bind", Source: roBind, Target: "/ro", ReadOnly: true},
					{Type: "bind", Source: "/etc/localtime", Target: "/etc/localtime"},
					{Type: "volume", Source: "media", Target: "/media"},
					{Type: "volume", Source: "shared", Target: "/shared"},
				},
			},
			"pg": {
				Volumes: []composeMount{
					{Type: "bind", Source: pgBind, Target: "/var/lib/postgresql/data"},
					{Type: "volume", Source: "pgvol", Target: "/pgvol"},
					{Type: "volume", Source: "shared", Target: "/shared"},
				},
			},
		},
		Volumes: map[string]struct {
			Name string `json:"name"`
		}{
			"media":  {Name: "shop_media"},
			"shared": {Name: "shop_shared"},
			"pgvol":  {Name: "shop_pgvol"},
		},
	}
	deployDir := a.deployDir("shop", 1)
	if err := os.MkdirAll(deployDir, 0o700); err != nil {
		t.Fatal(err)
	}
	composeBody, err := json.Marshal(compose)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deployDir, "compose.json"), composeBody, 0o600); err != nil {
		t.Fatal(err)
	}
	sqlitePath := filepath.Join(bindData, "app.db")
	writeDeploy(t, deployDir, deployJSON{
		Detected: protocol.Detected{
			Databases: []protocol.Database{
				{Path: "/data/app.db", HostPath: sqlitePath, HostFolder: bindData},
				{Path: "postgres-pg", Kind: protocol.DatabasePostgres, Service: "pg"},
			},
		},
	})
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	return newBackups(a), bindData, mediaVol, sharedVol
}

func fakeSQLiteHeader() []byte {
	header := make([]byte, 100)
	copy(header, "SQLite format 3\x00")
	header[16] = 0x10
	return header
}

func TestFilesTargetsAndExclusions(t *testing.T) {
	b, bindData, mediaVol, sharedVol := setupFilesApp(t)
	ctx := context.Background()

	targets, err := b.apps.appFileTargets(ctx, "shop")
	if err != nil {
		t.Fatal(err)
	}
	gotPrefixes := make([]string, 0, len(targets))
	for _, target := range targets {
		gotPrefixes = append(gotPrefixes, target.prefix)
	}
	wantPrefixes := []string{"bind/data", "volume/media"}
	if !slices.Equal(gotPrefixes, wantPrefixes) {
		t.Fatalf("targets = %v, want %v", gotPrefixes, wantPrefixes)
	}

	deepDir := filepath.Join(bindData, "a", "b", "c", "d")
	if err := os.MkdirAll(filepath.Join(bindData, "uploads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(deepDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		filepath.Join(bindData, "uploads", "photo.txt"):                       "hello-photo",
		filepath.Join(bindData, "app.db"):                                     "sqlite-main-bytes",
		filepath.Join(bindData, "app.db-wal"):                                 "sqlite-wal-bytes",
		filepath.Join(bindData, "app.db-shm"):                                 "sqlite-shm-bytes",
		filepath.Join(bindData, "app.db-journal"):                             "sqlite-journal-bytes",
		filepath.Join(bindData, "app.db.moin-before-20261225T120000Z-123456"): "undo-bytes",
		filepath.Join(bindData, "app.db.moin-restore"):                        "restore-bytes",
		filepath.Join(bindData, ".moin-before-20261225T120000Z-123456"):       "temp-undo-bytes",
		filepath.Join(bindData, ".moin-restore"):                              "temp-restore-bytes",
		filepath.Join(deepDir, "deep.db-wal"):                                 "deep-wal-bytes",
		filepath.Join(mediaVol, "logo.png"):                                   "png-data",
		filepath.Join(sharedVol, "shared.txt"):                                "shared-data",
	} {
		if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(deepDir, "deep.db"), fakeSQLiteHeader(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("uploads/photo.txt", filepath.Join(bindData, "latest")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(bindData, "badabs")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../outside", filepath.Join(bindData, "badrel")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(bindData, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}

	engine := newFilesEngine(b, "shop", filesDatabase())
	size, err := engine.Size(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantSize := int64(len("hello-photo") + len("png-data"))
	if size != wantSize {
		t.Fatalf("Size = %d, want %d", size, wantSize)
	}

	var archive bytes.Buffer
	if err := engine.Backup(ctx, &archive); err != nil {
		t.Fatal(err)
	}
	if err := engine.Check(ctx, source{backup: bytes.NewReader(archive.Bytes())}); err != nil {
		t.Fatalf("Check failed on dumped archive with skipped unsafe symlinks: %v", err)
	}
	names := tarEntryNames(t, archive.Bytes())
	for _, want := range []string{"bind/data", "bind/data/uploads", "bind/data/uploads/photo.txt", "bind/data/latest", "volume/media", "volume/media/logo.png"} {
		if !slices.Contains(names, want) {
			t.Errorf("archive missing %q; got %v", want, names)
		}
	}
	for _, forbidden := range []string{"app.db", "app.db-wal", "app.db-shm", "app.db-journal", "deep.db", "deep.db-wal", "moin-before", "moin-restore", "pipe", "pgdata", "pgvol", "shared", "readonly", "badabs", "badrel"} {
		for _, name := range names {
			if strings.Contains(name, forbidden) {
				t.Errorf("archive unexpectedly included %q (matched %q)", name, forbidden)
			}
		}
	}

	b.configure(Config{})
	if slices.ContainsFunc(b.databases(ctx, "shop"), func(d protocol.Database) bool { return d.Kind == protocol.DatabaseFiles }) {
		t.Fatal("databases included files when Files=false")
	}
	if _, err := b.one("shop", protocol.DatabaseFiles); err == nil {
		t.Fatal("one(files) succeeded when Files=false")
	}

	b.configure(Config{Backups: Backups{Apps: map[string]Schedule{"shop": {Files: true}}}})
	if !slices.ContainsFunc(b.databases(ctx, "shop"), func(d protocol.Database) bool { return d.Kind == protocol.DatabaseFiles }) {
		t.Fatal("databases omitted files when Files=true")
	}
	got, err := b.one("shop", protocol.DatabaseFiles)
	if err != nil || got != filesDatabase() {
		t.Fatalf("one(files) = %+v, %v", got, err)
	}
}

func TestFilesBackupRestoreUndoAndCheck(t *testing.T) {
	b, bindData, mediaVol, sharedVol := setupFilesApp(t)
	ctx := context.Background()

	subDir := filepath.Join(bindData, "sub")
	if err := os.MkdirAll(subDir, 0o750); err != nil {
		t.Fatal(err)
	}
	helloPath := filepath.Join(bindData, "hello.txt")
	if err := os.WriteFile(helloPath, []byte("original-hello"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(helloPath, 0o640); err != nil {
		t.Fatal(err)
	}
	wantTime := time.Date(2026, 5, 10, 14, 30, 0, 0, time.UTC)
	if err := os.Chtimes(helloPath, wantTime, wantTime); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(subDir, "link")
	if err := os.Symlink("../hello.txt", linkPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mediaVol, "logo.png"), []byte("v1-png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedVol, "note.txt"), []byte("v1-note"), 0o644); err != nil {
		t.Fatal(err)
	}
	sqlitePath := filepath.Join(bindData, "app.db")
	sqliteWal := filepath.Join(bindData, "app.db-wal")
	if err := os.WriteFile(sqlitePath, []byte("sqlite-v1"), 0o600); err != nil {
		t.Fatal(err)
	}

	engine := newFilesEngine(b, "shop", filesDatabase())
	var archive bytes.Buffer
	if err := engine.Backup(ctx, &archive); err != nil {
		t.Fatal(err)
	}
	if err := engine.Check(ctx, source{backup: bytes.NewReader(archive.Bytes())}); err != nil {
		t.Fatalf("Check failed: %v", err)
	}

	if err := os.Remove(helloPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bindData, "extra.txt"), []byte("should-disappear"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mediaVol, "logo.png"), []byte("v2-png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sqlitePath, []byte("sqlite-live-v2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sqliteWal, []byte("wal-live-v2"), 0o600); err != nil {
		t.Fatal(err)
	}
	deepDir := filepath.Join(bindData, "a", "b", "c", "d")
	if err := os.MkdirAll(deepDir, 0o755); err != nil {
		t.Fatal(err)
	}
	deepDB := filepath.Join(deepDir, "deep.db")
	deepWal := deepDB + "-wal"
	deepHeader := fakeSQLiteHeader()
	if err := os.WriteFile(deepDB, deepHeader, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(deepWal, []byte("deep-wal-live"), 0o600); err != nil {
		t.Fatal(err)
	}

	undo1 := protocol.NewBackupID(time.Now().UTC().Add(-time.Minute))
	if err := engine.Restore(ctx, source{backup: bytes.NewReader(archive.Bytes())}, undo1); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	body, err := os.ReadFile(helloPath)
	if err != nil || string(body) != "original-hello" {
		t.Fatalf("hello.txt = %q, %v", body, err)
	}
	info, err := os.Lstat(helloPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Errorf("hello.txt mode = %o, want 0640", info.Mode().Perm())
	}
	if !info.ModTime().UTC().Truncate(time.Second).Equal(wantTime) {
		t.Errorf("hello.txt mtime = %v, want %v", info.ModTime().UTC(), wantTime)
	}
	if target, err := os.Readlink(linkPath); err != nil || target != "../hello.txt" {
		t.Errorf("symlink = %q, %v", target, err)
	}
	if _, err := os.Stat(filepath.Join(bindData, "extra.txt")); !os.IsNotExist(err) {
		t.Errorf("extra.txt still exists after restore")
	}
	if got, _ := os.ReadFile(filepath.Join(mediaVol, "logo.png")); string(got) != "v1-png" {
		t.Errorf("logo.png = %q, want v1-png", got)
	}
	if got, _ := os.ReadFile(filepath.Join(sharedVol, "note.txt")); string(got) != "v1-note" {
		t.Errorf("shared note.txt = %q, want v1-note untouched", got)
	}
	if got, _ := os.ReadFile(sqlitePath); string(got) != "sqlite-live-v2" {
		t.Errorf("app.db = %q, want sqlite-live-v2 preserved", got)
	}
	if got, _ := os.ReadFile(sqliteWal); string(got) != "wal-live-v2" {
		t.Errorf("app.db-wal = %q, want wal-live-v2 preserved", got)
	}
	if got, _ := os.ReadFile(deepDB); !bytes.Equal(got, deepHeader) {
		t.Errorf("deep.db was not preserved across restore")
	}
	if got, _ := os.ReadFile(deepWal); string(got) != "deep-wal-live" {
		t.Errorf("deep.db-wal = %q, want deep-wal-live preserved", got)
	}

	undos, err := engine.Undos(ctx)
	if err != nil || len(undos) != 1 || undos[0].ID != undo1 {
		t.Fatalf("Undos = %+v, %v", undos, err)
	}

	undo2 := protocol.NewBackupID(time.Now().UTC())
	if err := engine.Restore(ctx, source{undo: undo1}, undo2); err != nil {
		t.Fatalf("undo restore failed: %v", err)
	}
	if _, err := os.Stat(helloPath); !os.IsNotExist(err) {
		t.Errorf("hello.txt still exists after undo")
	}
	if got, _ := os.ReadFile(filepath.Join(bindData, "extra.txt")); string(got) != "should-disappear" {
		t.Errorf("extra.txt = %q, want should-disappear after undo", got)
	}
	if got, _ := os.ReadFile(filepath.Join(mediaVol, "logo.png")); string(got) != "v2-png" {
		t.Errorf("logo.png = %q, want v2-png after undo", got)
	}
	if got, _ := os.ReadFile(sqlitePath); string(got) != "sqlite-live-v2" {
		t.Errorf("app.db = %q, want sqlite-live-v2 preserved after undo", got)
	}
	if err := engine.Drop(ctx, undo2); err != nil {
		t.Fatal(err)
	}
	undos, err = engine.Undos(ctx)
	if err != nil || len(undos) != 0 {
		t.Fatalf("Undos after Drop = %+v, %v", undos, err)
	}
}

func makeTarGz(t *testing.T, entries []tarEntrySpec) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{
			Name:     e.name,
			Typeflag: e.kind,
			Mode:     0o644,
			Size:     int64(len(e.body)),
			Linkname: e.link,
		}
		if e.kind == tar.TypeDir {
			hdr.Mode = 0o755
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if len(e.body) > 0 {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type tarEntrySpec struct {
	name string
	kind byte
	body string
	link string
}

func TestFilesRejectsTraversalAndSymlinkEscapes(t *testing.T) {
	b, bindData, _, _ := setupFilesApp(t)
	ctx := context.Background()
	engine := newFilesEngine(b, "shop", filesDatabase())
	escapeTarget := filepath.Join(filepath.Dir(bindData), "escaped.txt")

	cases := []struct {
		label   string
		entries []tarEntrySpec
	}{
		{"dotdot root", []tarEntrySpec{{name: "../escaped.txt", kind: tar.TypeReg, body: "pwn"}}},
		{"dotdot nested", []tarEntrySpec{{name: "bind/data/../../escaped.txt", kind: tar.TypeReg, body: "pwn"}}},
		{"absolute path", []tarEntrySpec{{name: "/etc/passwd", kind: tar.TypeReg, body: "pwn"}}},
		{"unexpected prefix", []tarEntrySpec{{name: "other/file.txt", kind: tar.TypeReg, body: "pwn"}}},
		{"absolute symlink", []tarEntrySpec{{name: "bind/data/link", kind: tar.TypeSymlink, link: "/etc/passwd"}}},
		{"relative symlink escape", []tarEntrySpec{{name: "bind/data/link", kind: tar.TypeSymlink, link: "../escaped.txt"}}},
		{"nested symlink escape", []tarEntrySpec{{name: "bind/data/sub/link", kind: tar.TypeSymlink, link: "../../escaped.txt"}}},
		{"hard link", []tarEntrySpec{{name: "bind/data/hard", kind: tar.TypeLink, link: "bind/data/file.txt"}}},
	}

	for _, tc := range cases {
		data := makeTarGz(t, tc.entries)
		if err := engine.Check(ctx, source{backup: bytes.NewReader(data)}); err == nil {
			t.Errorf("%s: Check accepted unsafe archive", tc.label)
		}
		if err := engine.replace(ctx, bytes.NewReader(data)); err == nil {
			t.Errorf("%s: replace accepted unsafe archive", tc.label)
		}
		if _, err := os.Stat(escapeTarget); !os.IsNotExist(err) {
			t.Fatalf("%s: file escaped to %s", tc.label, escapeTarget)
		}
	}

	valid := makeTarGz(t, []tarEntrySpec{{name: "bind/data/a.txt", kind: tar.TypeReg, body: strings.Repeat("abc", 200)}})
	truncated := valid[:len(valid)/2]
	if err := engine.Check(ctx, source{backup: bytes.NewReader(truncated)}); err == nil {
		t.Error("Check accepted truncated archive")
	}
	if err := engine.replace(ctx, bytes.NewReader(truncated)); err == nil {
		t.Error("replace accepted truncated archive")
	}

	sqlitePath := filepath.Join(bindData, "app.db")
	if err := os.WriteFile(sqlitePath, []byte("keep-intact"), 0o600); err != nil {
		t.Fatal(err)
	}
	aliasAttack := makeTarGz(t, []tarEntrySpec{
		{name: "bind/data/alias", kind: tar.TypeSymlink, link: "."},
		{name: "bind/data/alias/app.db", kind: tar.TypeReg, body: "pwned"},
	})
	if err := engine.Check(ctx, source{backup: bytes.NewReader(aliasAttack)}); err == nil {
		t.Error("Check accepted symlink ancestor traversal")
	}
	if err := engine.replace(ctx, bytes.NewReader(aliasAttack)); err == nil {
		t.Error("replace accepted symlink ancestor traversal")
	}
	if got, err := os.ReadFile(sqlitePath); err != nil || string(got) != "keep-intact" {
		t.Fatalf("app.db = %q, %v; want keep-intact", got, err)
	}

	overwriteViaSymlink := makeTarGz(t, []tarEntrySpec{
		{name: "bind/data/link", kind: tar.TypeSymlink, link: "app.db"},
		{name: "bind/data/link", kind: tar.TypeReg, body: "pwned"},
	})
	if err := engine.replace(ctx, bytes.NewReader(overwriteViaSymlink)); err != nil {
		t.Fatalf("replace failed: %v", err)
	}
	if got, err := os.ReadFile(sqlitePath); err != nil || string(got) != "keep-intact" {
		t.Fatalf("app.db overwritten through symlink: %q, %v", got, err)
	}
}

func TestFilesBackupCheckRestoreSQLiteSymlinkRoundtrip(t *testing.T) {
	b, bindData, _, _ := setupFilesApp(t)
	ctx := context.Background()

	sqlitePath := filepath.Join(bindData, "app.db")
	if err := os.WriteFile(sqlitePath, []byte("sqlite-live-v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bindData, "note.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	currentLink := filepath.Join(bindData, "current.db")
	if err := os.Symlink("app.db", currentLink); err != nil {
		t.Fatal(err)
	}

	engine := newFilesEngine(b, "shop", filesDatabase())
	var archive bytes.Buffer
	if err := engine.Backup(ctx, &archive); err != nil {
		t.Fatalf("Backup failed: %v", err)
	}
	if err := engine.Check(ctx, source{backup: bytes.NewReader(archive.Bytes())}); err != nil {
		t.Fatalf("Check failed: %v", err)
	}

	if err := os.Remove(currentLink); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sqlitePath, []byte("sqlite-live-v2"), 0o600); err != nil {
		t.Fatal(err)
	}

	undoID := protocol.NewBackupID(time.Now().UTC())
	if err := engine.Restore(ctx, source{backup: bytes.NewReader(archive.Bytes())}, undoID); err != nil {
		t.Fatalf("Restore failed on valid backup with SQLite symlink: %v", err)
	}
	if target, err := os.Readlink(currentLink); err != nil || target != "app.db" {
		t.Fatalf("current.db symlink = %q, %v; want app.db", target, err)
	}
	if got, err := os.ReadFile(sqlitePath); err != nil || string(got) != "sqlite-live-v2" {
		t.Fatalf("app.db = %q, %v; want sqlite-live-v2 preserved", got, err)
	}
}

func TestFilesRestoreKeepsSkippedSymlinks(t *testing.T) {
	b, bindData, _, _ := setupFilesApp(t)
	ctx := context.Background()

	subDir := filepath.Join(bindData, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bindData, "note.txt"), []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	absLink := filepath.Join(bindData, "abslink")
	if err := os.Symlink("/etc/passwd", absLink); err != nil {
		t.Fatal(err)
	}
	relLink := filepath.Join(subDir, "rellink")
	if err := os.Symlink("../../outside", relLink); err != nil {
		t.Fatal(err)
	}

	engine := newFilesEngine(b, "shop", filesDatabase())
	var archive bytes.Buffer
	if err := engine.Backup(ctx, &archive); err != nil {
		t.Fatalf("Backup failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(bindData, "note.txt"), []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	undoID := protocol.NewBackupID(time.Now().UTC())
	if err := engine.Restore(ctx, source{backup: bytes.NewReader(archive.Bytes())}, undoID); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if target, err := os.Readlink(absLink); err != nil || target != "/etc/passwd" {
		t.Fatalf("abslink = %q, %v; want /etc/passwd preserved", target, err)
	}
	if target, err := os.Readlink(relLink); err != nil || target != "../../outside" {
		t.Fatalf("rellink = %q, %v; want ../../outside preserved", target, err)
	}
	if got, err := os.ReadFile(filepath.Join(bindData, "note.txt")); err != nil || string(got) != "v1" {
		t.Fatalf("note.txt = %q, %v; want v1", got, err)
	}
}

func TestFilesNestedBindSymlinkCheck(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	a := newApps(t.TempDir())
	nestedBind := filepath.Join(a.appDir("shop"), "volumes", "nested", "sub")
	if err := os.MkdirAll(nestedBind, 0o755); err != nil {
		t.Fatal(err)
	}
	deployDir := a.deployDir("shop", 1)
	if err := os.MkdirAll(deployDir, 0o700); err != nil {
		t.Fatal(err)
	}
	compose := composeConfig{
		Services: map[string]composeService{
			"web": {
				Volumes: []composeMount{
					{Type: "bind", Source: nestedBind, Target: "/sub"},
				},
			},
		},
	}
	body, err := json.Marshal(compose)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deployDir, "compose.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	writeDeploy(t, deployDir, deployJSON{})
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}

	engine := newFilesEngine(newBackups(a), "shop", filesDatabase())
	ctx := context.Background()

	escape := makeTarGz(t, []tarEntrySpec{
		{name: "bind/nested/sub/link", kind: tar.TypeSymlink, link: "../outside"},
	})
	if err := engine.Check(ctx, source{backup: bytes.NewReader(escape)}); err == nil {
		t.Error("Check accepted symlink escaping nested bind target")
	}
	if err := engine.replace(ctx, bytes.NewReader(escape)); err == nil {
		t.Error("replace accepted symlink escaping nested bind target")
	}

	okArchive := makeTarGz(t, []tarEntrySpec{
		{name: "bind/nested/sub/file.txt", kind: tar.TypeReg, body: "ok"},
		{name: "bind/nested/sub/dir/link", kind: tar.TypeSymlink, link: "../file.txt"},
	})
	if err := engine.Check(ctx, source{backup: bytes.NewReader(okArchive)}); err != nil {
		t.Errorf("Check rejected valid nested bind symlink: %v", err)
	}
}

func TestFilesRestoreAndRecoverStopAllServicesIncludingFiles(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	stateDir := t.TempDir()
	a := newApps(stateDir)
	bindData := filepath.Join(a.appDir("shop"), "volumes", "data")
	if err := os.MkdirAll(bindData, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bindData, "hello.txt"), []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(t.TempDir(), "docker.log")
	binDir := t.TempDir()
	fakeDocker := "#!/bin/sh\necho \"$@\" >> '" + logFile + "'\nexit 0\n"
	if err := os.WriteFile(filepath.Join(binDir, "docker"), []byte(fakeDocker), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	deployDir := a.deployDir("shop", 1)
	if err := os.MkdirAll(deployDir, 0o700); err != nil {
		t.Fatal(err)
	}
	compose := composeConfig{
		Services: map[string]composeService{
			"files": {
				Volumes: []composeMount{{Type: "bind", Source: bindData, Target: "/data"}},
			},
			"web": {},
		},
	}
	body, err := json.Marshal(compose)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deployDir, "compose.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	writeDeploy(t, deployDir, deployJSON{})
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}

	b := newBackups(a)
	engine := newFilesEngine(b, "shop", filesDatabase())
	ctx := context.Background()
	var archive bytes.Buffer
	if err := engine.Backup(ctx, &archive); err != nil {
		t.Fatal(err)
	}

	stopped := func(logged []byte) []string {
		for _, line := range strings.Split(string(logged), "\n") {
			fields := strings.Fields(line)
			if i := slices.Index(fields, "stop"); i >= 0 {
				got := append([]string(nil), fields[i+1:]...)
				slices.Sort(got)
				return got
			}
		}
		return nil
	}

	undoID := protocol.NewBackupID(time.Now().UTC())
	if err := engine.Restore(ctx, source{backup: bytes.NewReader(archive.Bytes())}, undoID); err != nil {
		t.Fatal(err)
	}
	logged, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if got := stopped(logged); !slices.Equal(got, []string{"files", "web"}) {
		t.Fatalf("Restore stopped %v, want [files web]; log:\n%s", got, logged)
	}

	if err := os.WriteFile(logFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Recover(ctx, restoreMark{Undo: undoID}); err != nil {
		t.Fatal(err)
	}
	logged, err = os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if got := stopped(logged); !slices.Equal(got, []string{"files", "web"}) {
		t.Fatalf("Recover stopped %v, want [files web]; log:\n%s", got, logged)
	}
}

func TestFilesBackupSkipsCloudAndSetBackupFiles(t *testing.T) {
	b, bindData, _, _ := setupFilesApp(t)
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(bindData, "doc.txt"), []byte("important"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := ScheduleOnServer("shop", Schedule{Every: "2h", Keep: "14d"}); err != nil {
		t.Fatal(err)
	}
	s, err := SetBackupFilesOnServer("shop", true)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Files || s.Every != "2h" || s.Keep != "14d" {
		t.Fatalf("after on: %+v", s)
	}
	s, err = SetBackupFilesOnServer("shop", false)
	if err != nil {
		t.Fatal(err)
	}
	if s.Files || s.Every != "2h" || s.Keep != "14d" {
		t.Fatalf("after off: %+v", s)
	}

	cloudHit := false
	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cloudHit = true
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer cloudSrv.Close()

	bucket := withFakeBucket(t, b, Config{
		Cloud:   &Cloud{URL: cloudSrv.URL, Token: "tok"},
		Backups: Backups{Apps: map[string]Schedule{"shop": {Files: true}}},
	})
	id := protocol.NewBackupID(time.Now().UTC())
	if _, err := b.backupTo(ctx, "shop", filesDatabase(), id, true); err != nil {
		t.Fatalf("backupTo with bucket failed: %v", err)
	}
	if cloudHit {
		t.Fatal("files backup contacted cloud instead of staying bucket-only")
	}
	wantSuffix := "/shop/files/backups/" + id + ".tar.gz.age"
	var stored []byte
	foundKey := false
	for key, body := range bucket.objects {
		if strings.HasSuffix(key, wantSuffix) {
			foundKey = true
			stored = body
		}
	}
	if !foundKey {
		t.Fatalf("bucket missing %s; got keys %v", wantSuffix, bucket.objects)
	}
	if !bytes.HasPrefix(stored, []byte("age-encryption.org/v1")) {
		t.Fatalf("stored backup does not start with age header: %q", stored[:min(len(stored), 32)])
	}
	if bytes.Contains(stored, []byte("important")) {
		t.Fatal("stored backup contains unencrypted plaintext")
	}

	b.configure(Config{
		Name:    "prod",
		Cloud:   &Cloud{URL: cloudSrv.URL, Token: "tok"},
		Backups: Backups{Apps: map[string]Schedule{"shop": {Files: true}}},
	})
	if _, err := b.backupTo(ctx, "shop", filesDatabase(), id, true); err != errNoTaker {
		t.Fatalf("backupTo without bucket = %v, want errNoTaker", err)
	}
	if cloudHit {
		t.Fatal("files backup without bucket contacted cloud")
	}
}

func tarEntryNames(t *testing.T, data []byte) []string {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var names []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, hdr.Name)
		if _, err := io.Copy(io.Discard, tr); err != nil {
			t.Fatal(err)
		}
	}
	return names
}

func TestFilesDumpToleratesLiveChangesAndLargeFiles(t *testing.T) {
	b, bindData, _, _ := setupFilesApp(t)
	ctx := context.Background()

	largeBody := bytes.Repeat([]byte("L"), tarMemLimit+64*1024)
	largePath := filepath.Join(bindData, "large.bin")
	if err := os.WriteFile(largePath, largeBody, 0o644); err != nil {
		t.Fatal(err)
	}
	churnFile := filepath.Join(bindData, "churn.txt")
	if err := os.WriteFile(churnFile, bytes.Repeat([]byte("a"), 8192), 0o644); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if i%2 == 0 {
				_ = os.WriteFile(churnFile, bytes.Repeat([]byte("b"), 16384), 0o644)
			} else {
				_ = os.WriteFile(churnFile, []byte("short"), 0o644)
			}
			tmpDir := filepath.Join(bindData, "ephemeral")
			_ = os.MkdirAll(tmpDir, 0o755)
			_ = os.WriteFile(filepath.Join(tmpDir, "gone.txt"), []byte("bye"), 0o644)
			_ = os.RemoveAll(tmpDir)
		}
	}()

	engine := newFilesEngine(b, "shop", filesDatabase())
	var archive bytes.Buffer
	err := engine.Backup(ctx, &archive)
	close(stop)
	<-done
	if err != nil {
		t.Fatalf("Backup failed during concurrent mutations: %v", err)
	}
	if err := engine.Check(ctx, source{backup: bytes.NewReader(archive.Bytes())}); err != nil {
		t.Fatalf("Check failed on archive from live mutations: %v", err)
	}
	if err := os.Remove(largePath); err != nil {
		t.Fatal(err)
	}
	if err := engine.replace(ctx, bytes.NewReader(archive.Bytes())); err != nil {
		t.Fatalf("replace failed: %v", err)
	}
	gotLarge, err := os.ReadFile(largePath)
	if err != nil || !bytes.Equal(gotLarge, largeBody) {
		t.Fatalf("restored large.bin len = %d, err = %v; want %d", len(gotLarge), err, len(largeBody))
	}
}

func TestFilesCheckWithoutTargetsReturnsNotChecked(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	engine := newFilesEngine(newBackups(a), "shop", filesDatabase())
	archive := makeTarGz(t, []tarEntrySpec{{name: "bind/data/a.txt", kind: tar.TypeReg, body: "hi"}})
	err := engine.Check(t.Context(), source{backup: bytes.NewReader(archive)})
	var skipped notChecked
	if err == nil || !errors.As(err, &skipped) {
		t.Fatalf("Check without targets err = %v, want notChecked", err)
	}
}

func TestFilesRestoreTruncatedArchiveRollsBack(t *testing.T) {
	b, bindData, mediaVol, _ := setupFilesApp(t)
	ctx := context.Background()

	subDir := filepath.Join(bindData, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	liveBind := filepath.Join(bindData, "live.txt")
	liveSub := filepath.Join(subDir, "nested.bin")
	liveMedia := filepath.Join(mediaVol, "logo.png")
	wantBind := []byte("live-bind-contents")
	wantSub := []byte{0x00, 0x01, 0x02, 0xff, 0xfe}
	wantMedia := []byte("live-media-png")
	for filePath, body := range map[string][]byte{
		liveBind:  wantBind,
		liveSub:   wantSub,
		liveMedia: wantMedia,
	} {
		if err := os.WriteFile(filePath, body, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	payload := make([]byte, 2048)
	for i := range payload {
		payload[i] = byte(i*31 + i/7)
	}
	valid := makeTarGz(t, []tarEntrySpec{
		{name: "bind/data/new.txt", kind: tar.TypeReg, body: string(payload)},
		{name: "volume/media/logo.png", kind: tar.TypeReg, body: string(payload)},
	})
	truncated := valid[:len(valid)/2]

	engine := newFilesEngine(b, "shop", filesDatabase())
	undoID := protocol.NewBackupID(time.Now().UTC())
	err := engine.Restore(ctx, source{backup: bytes.NewReader(truncated)}, undoID)
	if err == nil {
		t.Fatal("Restore accepted truncated archive")
	}
	if !strings.Contains(err.Error(), "the data is as it was before") {
		t.Fatalf("Restore err = %q, want rollback confirmation", err)
	}
	for filePath, want := range map[string][]byte{
		liveBind:  wantBind,
		liveSub:   wantSub,
		liveMedia: wantMedia,
	} {
		got, readErr := os.ReadFile(filePath)
		if readErr != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s = %q (%v), want %q", filePath, got, readErr, want)
		}
	}
	if _, statErr := os.Stat(filepath.Join(bindData, "new.txt")); !os.IsNotExist(statErr) {
		t.Fatal("partial file from truncated archive remained after rollback")
	}
	undos, err := engine.Undos(ctx)
	if err != nil || len(undos) != 0 {
		t.Fatalf("Undos after rollback = %+v, %v; want empty", undos, err)
	}
}

func TestFilesBackupFailsWhenVolumeInspectFails(t *testing.T) {
	b, _, _, _ := setupFilesApp(t)
	ctx := t.Context()
	fakeCommand(t, "docker", `if [ "$1" = "volume" ] && [ "$2" = "inspect" ]; then
  echo "Error: no such volume: $5" >&2
  exit 1
fi
exit 0`)

	if _, err := b.apps.appFileTargets(ctx, "shop"); err == nil || !strings.Contains(err.Error(), "shop_media") {
		t.Fatalf("appFileTargets err = %v, want volume inspect error for shop_media", err)
	}

	b.configure(Config{Backups: Backups{Apps: map[string]Schedule{"shop": {Files: true}}}})
	if !slices.ContainsFunc(b.databases(ctx, "shop"), func(d protocol.Database) bool { return d.Kind == protocol.DatabaseFiles }) {
		t.Fatal("databases skipped files target when docker volume inspect failed")
	}

	var archive bytes.Buffer
	err := newFilesEngine(b, "shop", filesDatabase()).Backup(ctx, &archive)
	if err == nil || !strings.Contains(err.Error(), "shop_media") {
		t.Fatalf("Backup err = %v, want volume inspect error for shop_media", err)
	}
}

func TestFilesRestoreEmptyMatchRollsBack(t *testing.T) {
	b, bindData, mediaVol, _ := setupFilesApp(t)
	ctx := context.Background()

	liveBind := filepath.Join(bindData, "live.txt")
	liveMedia := filepath.Join(mediaVol, "logo.png")
	if err := os.WriteFile(liveBind, []byte("keep-bind"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(liveMedia, []byte("keep-media"), 0o644); err != nil {
		t.Fatal(err)
	}

	unmatched := makeTarGz(t, []tarEntrySpec{
		{name: "volume/renamed_media", kind: tar.TypeDir},
		{name: "volume/renamed_media/old.txt", kind: tar.TypeReg, body: "old-data"},
	})

	engine := newFilesEngine(b, "shop", filesDatabase())
	undoID := protocol.NewBackupID(time.Now().UTC())
	err := engine.Restore(ctx, source{backup: bytes.NewReader(unmatched)}, undoID)
	if err == nil {
		t.Fatal("Restore succeeded when archive matched zero current volumes")
	}
	if !strings.Contains(err.Error(), "the data is as it was before") {
		t.Fatalf("Restore err = %q, want rollback confirmation", err)
	}
	if got, readErr := os.ReadFile(liveBind); readErr != nil || string(got) != "keep-bind" {
		t.Fatalf("live.txt = %q (%v), want keep-bind", got, readErr)
	}
	if got, readErr := os.ReadFile(liveMedia); readErr != nil || string(got) != "keep-media" {
		t.Fatalf("logo.png = %q (%v), want keep-media", got, readErr)
	}
	undos, err := engine.Undos(ctx)
	if err != nil || len(undos) != 0 {
		t.Fatalf("Undos after rollback = %+v, %v; want empty", undos, err)
	}
}

func TestFilesRestoreRefusesToOverwriteKeptSymlink(t *testing.T) {
	b, bindData, _, _ := setupFilesApp(t)
	ctx := context.Background()

	if err := os.WriteFile(filepath.Join(bindData, "note.txt"), []byte("live"), 0o644); err != nil {
		t.Fatal(err)
	}
	absLink := filepath.Join(bindData, "abslink")
	if err := os.Symlink("/etc/passwd", absLink); err != nil {
		t.Fatal(err)
	}

	engine := newFilesEngine(b, "shop", filesDatabase())
	overwriteWithFile := makeTarGz(t, []tarEntrySpec{
		{name: "bind/data/abslink", kind: tar.TypeReg, body: "hijack"},
	})
	if err := engine.replace(ctx, bytes.NewReader(overwriteWithFile)); err == nil {
		t.Fatal("replace overwrote kept symlink with a regular file")
	}
	if target, err := os.Readlink(absLink); err != nil || target != "/etc/passwd" {
		t.Fatalf("abslink = %q, %v; want /etc/passwd preserved", target, err)
	}

	overwriteWithSymlink := makeTarGz(t, []tarEntrySpec{
		{name: "bind/data/abslink", kind: tar.TypeSymlink, link: "note.txt"},
	})
	if err := engine.replace(ctx, bytes.NewReader(overwriteWithSymlink)); err == nil {
		t.Fatal("replace overwrote kept symlink with another symlink")
	}
	if target, err := os.Readlink(absLink); err != nil || target != "/etc/passwd" {
		t.Fatalf("abslink = %q, %v; want /etc/passwd preserved", target, err)
	}
}

func TestFilesCheckRejectsEmptyAndUnmatchedArchives(t *testing.T) {
	b, _, _, _ := setupFilesApp(t)
	ctx := context.Background()
	engine := newFilesEngine(b, "shop", filesDatabase())

	cases := []struct {
		label   string
		entries []tarEntrySpec
	}{
		{"empty archive", nil},
		{"unmatched volume", []tarEntrySpec{
			{name: "volume/renamed_media", kind: tar.TypeDir},
			{name: "volume/renamed_media/old.txt", kind: tar.TypeReg, body: "old-data"},
		}},
	}
	for _, tc := range cases {
		data := makeTarGz(t, tc.entries)
		err := engine.Check(ctx, source{backup: bytes.NewReader(data)})
		if err == nil {
			t.Errorf("%s: Check accepted archive", tc.label)
			continue
		}
		var skipped notChecked
		if errors.As(err, &skipped) {
			t.Errorf("%s: Check returned notChecked (%v), want failure", tc.label, err)
		}
	}
}

package daemon

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/axadrn/moin/protocol"
)

type filesEngine struct {
	overLive
}

func newFilesEngine(b *backups, app string, database protocol.Database) *filesEngine {
	e := &filesEngine{}
	e.overLive = overLive{b: b, app: app, database: database, db: e, ending: ".tar.gz"}
	return e
}

func filesDatabase() protocol.Database {
	return protocol.Database{Path: protocol.DatabaseFiles, Kind: protocol.DatabaseFiles, Service: protocol.DatabaseFiles}
}

type fileTarget struct {
	prefix string
	host   string
}

func (a *apps) appFileTargets(ctx context.Context, app string) ([]fileTarget, error) {
	body, err := os.ReadFile(a.composeJSON(app))
	if err != nil {
		return nil, err
	}
	var config composeConfig
	if err := json.Unmarshal(body, &config); err != nil {
		return nil, err
	}
	skip := dbServices(a.live(app))
	skipBinds, skipVolumes, skipVolumeNames := dbServiceMounts(config, skip)
	volumesDir := filepath.Join(a.appDir(app), "volumes")
	seen := map[string]bool{}
	var targets []fileTarget
	for _, name := range slices.Sorted(maps.Keys(config.Services)) {
		if skip[name] {
			continue
		}
		found, err := a.serviceFileTargets(ctx, config, volumesDir, config.Services[name].Volumes, skipBinds, skipVolumes, skipVolumeNames, seen)
		if err != nil {
			return nil, err
		}
		targets = append(targets, found...)
	}
	slices.SortFunc(targets, func(x, y fileTarget) int { return strings.Compare(x.prefix, y.prefix) })
	return dedupeNestedBindTargets(targets), nil
}

func (a *apps) serviceFileTargets(ctx context.Context, config composeConfig, volumesDir string, mounts []composeMount, skipBinds []string, skipVolumes, skipVolumeNames, seen map[string]bool) ([]fileTarget, error) {
	var targets []fileTarget
	for _, mount := range mounts {
		if mount.ReadOnly || isDBMount(mount, config, skipBinds, skipVolumes, skipVolumeNames) {
			continue
		}
		target, ok, err := a.fileTargetFor(ctx, config, volumesDir, mount)
		if err != nil {
			return nil, err
		}
		if !ok || seen[target.prefix] {
			continue
		}
		seen[target.prefix] = true
		targets = append(targets, target)
	}
	return targets, nil
}

func dbServiceMounts(config composeConfig, skip map[string]bool) (binds []string, volumes, volumeNames map[string]bool) {
	volumes = map[string]bool{}
	volumeNames = map[string]bool{}
	for name, service := range config.Services {
		if !skip[name] {
			continue
		}
		for _, mount := range service.Volumes {
			binds = recordDBMount(config, mount, binds, volumes, volumeNames)
		}
	}
	return binds, volumes, volumeNames
}

func recordDBMount(config composeConfig, mount composeMount, binds []string, volumes, volumeNames map[string]bool) []string {
	if mount.Source == "" {
		return binds
	}
	switch mount.Type {
	case "bind":
		clean := filepath.Clean(mount.Source)
		binds = append(binds, clean)
		if res := resolved(clean); res != clean {
			binds = append(binds, res)
		}
	case "volume":
		volumes[mount.Source] = true
		if volName := config.Volumes[mount.Source].Name; volName != "" {
			volumeNames[volName] = true
		}
	}
	return binds
}

func isDBMount(mount composeMount, config composeConfig, skipBinds []string, skipVolumes, skipVolumeNames map[string]bool) bool {
	if mount.Type == "volume" {
		volName := config.Volumes[mount.Source].Name
		return skipVolumes[mount.Source] || (volName != "" && skipVolumeNames[volName])
	}
	if mount.Type != "bind" || mount.Source == "" {
		return false
	}
	clean := filepath.Clean(mount.Source)
	res := resolved(clean)
	for _, dbBind := range skipBinds {
		if within(dbBind, clean) || within(dbBind, res) || within(clean, dbBind) || within(res, dbBind) {
			return true
		}
	}
	return false
}

func dbServices(detected protocol.Detected) map[string]bool {
	services := map[string]bool{}
	for _, d := range detected.Databases {
		if d.Service != "" && d.Kind != protocol.DatabaseFiles {
			services[d.Service] = true
		}
	}
	for _, d := range detected.NoBackup {
		if d.Service != "" {
			services[d.Service] = true
		}
	}
	return services
}

func (a *apps) fileTargetFor(ctx context.Context, config composeConfig, volumesDir string, mount composeMount) (fileTarget, bool, error) {
	switch mount.Type {
	case "bind":
		target, ok := bindFileTarget(volumesDir, mount.Source)
		return target, ok, nil
	case "volume":
		return a.volumeFileTarget(ctx, config, mount)
	default:
		return fileTarget{}, false, nil
	}
}

func bindFileTarget(volumesDir, rawSource string) (fileTarget, bool) {
	source := filepath.Clean(rawSource)
	if source == filepath.Clean(volumesDir) || !within(volumesDir, source) {
		return fileTarget{}, false
	}
	info, err := os.Lstat(source)
	if err != nil || !info.IsDir() || !within(resolved(volumesDir), resolved(source)) {
		return fileTarget{}, false
	}
	rel, err := filepath.Rel(volumesDir, source)
	if err != nil || rel == "." {
		return fileTarget{}, false
	}
	return fileTarget{prefix: path.Join("bind", filepath.ToSlash(rel)), host: source}, true
}

func (a *apps) volumeFileTarget(ctx context.Context, config composeConfig, mount composeMount) (fileTarget, bool, error) {
	if mount.Source == "" || mount.Source == "." || mount.Source == ".." || strings.Contains(mount.Source, "/") {
		return fileTarget{}, false, nil
	}
	host, err := a.mountFolder(ctx, config, mount)
	if err != nil {
		return fileTarget{}, false, err
	}
	if host == "" {
		return fileTarget{}, false, nil
	}
	info, err := os.Stat(host)
	if err != nil {
		return fileTarget{}, false, fmt.Errorf("volume %s at %s: %w", mount.Source, host, err)
	}
	if !info.IsDir() {
		return fileTarget{}, false, nil
	}
	return fileTarget{prefix: path.Join("volume", mount.Source), host: host}, true, nil
}

func dedupeNestedBindTargets(targets []fileTarget) []fileTarget {
	out := make([]fileTarget, 0, len(targets))
	for _, target := range targets {
		if isNestedBindTarget(target, out) {
			continue
		}
		out = append(out, target)
	}
	return out
}

func isNestedBindTarget(target fileTarget, kept []fileTarget) bool {
	if !strings.HasPrefix(target.prefix, "bind/") {
		return false
	}
	for _, earlier := range kept {
		if strings.HasPrefix(earlier.prefix, "bind/") && within(earlier.host, target.host) {
			return true
		}
	}
	return false
}

func addExcludedSQLite(excluded map[string]bool, hostPath string) {
	clean := filepath.Clean(hostPath)
	excluded[clean] = true
	for _, suffix := range sqliteCompanions {
		excluded[clean+suffix] = true
	}
}

func excludedSQLite(detected protocol.Detected, targets []fileTarget) map[string]bool {
	excluded := map[string]bool{}
	for _, d := range detected.Databases {
		if d.Kind == protocol.DatabaseSQLite && d.HostPath != "" {
			addExcludedSQLite(excluded, d.HostPath)
		}
	}
	for _, target := range targets {
		scanSQLiteFiles(target.host, excluded)
	}
	return excluded
}

func scanSQLiteFiles(root string, excluded map[string]bool) {
	_ = filepath.WalkDir(root, func(full string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if full != root && isTempBackupFile(entry.Name()) {
			return skipIfDir(entry)
		}
		if entry.Type().IsRegular() && isSQLite(full) {
			addExcludedSQLite(excluded, full)
		}
		return nil
	})
}

func skipIfDir(entry fs.DirEntry) error {
	if entry.IsDir() {
		return filepath.SkipDir
	}
	return nil
}

func isTempBackupFile(name string) bool {
	return strings.Contains(name, "."+tempName("before-")) || strings.Contains(name, "."+tempName("restore"))
}

func (e *filesEngine) dump(ctx context.Context, w io.Writer) error {
	targets, err := e.b.apps.appFileTargets(ctx, e.app)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return fmt.Errorf("%s has no app files or volumes to back up", e.app)
	}
	excluded := excludedSQLite(e.b.apps.live(e.app), targets)
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	tempDir := e.b.apps.tempDir()
	for _, target := range targets {
		if err := archiveTarget(ctx, tw, target, excluded, tempDir); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func archiveTarget(ctx context.Context, tw *tar.Writer, target fileTarget, excluded map[string]bool, tempDir string) error {
	root, err := os.OpenRoot(target.host)
	if err != nil {
		return err
	}
	defer root.Close()
	return filepath.WalkDir(target.host, func(full string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if full != target.host && errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(target.host, full)
		if err != nil {
			return err
		}
		if rel != "." && (excluded[full] || isTempBackupFile(entry.Name())) {
			return skipIfDir(entry)
		}
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		relSlash, name := archiveEntryName(target.prefix, rel)
		return writeTarEntry(tw, root, tempDir, rel, relSlash, name, info)
	})
}

func archiveEntryName(prefix, rel string) (relSlash, name string) {
	if rel == "." {
		return ".", prefix
	}
	relSlash = filepath.ToSlash(rel)
	return relSlash, path.Join(prefix, relSlash)
}

func writeTarEntry(tw *tar.Writer, root *os.Root, tempDir, relOS, relSlash, name string, info fs.FileInfo) error {
	mode := info.Mode()
	switch {
	case mode.IsDir():
		return writeTarDir(tw, name, info)
	case mode.IsRegular():
		return writeTarFile(tw, root, tempDir, relOS, name)
	case mode&os.ModeSymlink != 0:
		return writeTarSymlink(tw, root, relOS, relSlash, name, info)
	default:
		return nil
	}
}

func writeTarDir(tw *tar.Writer, name string, info fs.FileInfo) error {
	header, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return err
	}
	header.Name = name
	return tw.WriteHeader(header)
}

const (
	tarMemLimit  = 1 << 20
	tarGrowLimit = 64 << 20
)

func writeTarFile(tw *tar.Writer, root *os.Root, tempDir, relOS, name string) error {
	file, err := root.Open(relOS)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		return err
	}
	header, err := tar.FileInfoHeader(stat, "")
	if err != nil {
		return err
	}
	header.Name = name
	var buf bytes.Buffer
	_, err = io.CopyN(&buf, file, tarMemLimit+1)
	if errors.Is(err, io.EOF) {
		header.Size = int64(buf.Len())
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		_, err = tw.Write(buf.Bytes())
		return err
	}
	if err != nil {
		return err
	}
	return writeTarLargeFile(tw, tempDir, header, buf.Bytes(), file, stat.Size())
}

func writeTarLargeFile(tw *tar.Writer, tempDir string, header *tar.Header, head []byte, file io.Reader, statSize int64) error {
	if err := os.MkdirAll(tempDir, 0o700); err != nil {
		return err
	}
	if err := room(tempDir, statSize); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(tempDir, tempName("file-*"))
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(head); err != nil {
		return err
	}
	extraLimit := max(statSize-int64(len(head)), 0) + tarGrowLimit
	copied, err := io.Copy(tmp, io.LimitReader(file, extraLimit))
	if err != nil {
		return err
	}
	total := int64(len(head)) + copied
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	header.Size = total
	if err := tw.WriteHeader(header); err != nil {
		return err
	}
	_, err = io.CopyN(tw, tmp, total)
	return err
}

func writeTarSymlink(tw *tar.Writer, root *os.Root, relOS, relSlash, name string, info fs.FileInfo) error {
	link, err := root.Readlink(relOS)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || safeSymlink(relSlash, link) != nil {
		return err
	}
	header, err := tar.FileInfoHeader(info, link)
	if err != nil {
		return err
	}
	header.Name = name
	return tw.WriteHeader(header)
}

type dirMeta struct {
	root    *os.Root
	rel     string
	mode    fs.FileMode
	modTime time.Time
}

func (e *filesEngine) replace(ctx context.Context, backup io.Reader) error {
	targets, err := e.b.apps.appFileTargets(ctx, e.app)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return fmt.Errorf("%s has no app files or volumes to restore", e.app)
	}
	gz, err := gzip.NewReader(backup)
	if err != nil {
		return fmt.Errorf("the backup is not gzipped: %w", err)
	}
	defer gz.Close()
	keep := excludedSQLite(e.b.apps.live(e.app), targets)
	roots, closeRoots, err := openAndClearTargets(targets, keep)
	if err != nil {
		return err
	}
	defer closeRoots()
	dirs, err := extractArchive(ctx, tar.NewReader(gz), targets, roots, keep)
	if err != nil {
		return err
	}
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	restoreDirMeta(dirs)
	syscall.Sync()
	return nil
}

func openAndClearTargets(targets []fileTarget, keep map[string]bool) (map[string]*os.Root, func(), error) {
	roots := make(map[string]*os.Root, len(targets))
	closeAll := func() {
		for _, root := range roots {
			root.Close()
		}
	}
	for _, target := range targets {
		root, err := os.OpenRoot(target.host)
		if err != nil {
			closeAll()
			return nil, nil, err
		}
		roots[target.prefix] = root
		if _, err := clearDir(root, target.host, ".", keep); err != nil {
			closeAll()
			return nil, nil, err
		}
	}
	return roots, closeAll, nil
}

var errNoMatchedVolumes = errors.New("the backup has no files for any of the app's current volumes")

func extractArchive(ctx context.Context, tr *tar.Reader, targets []fileTarget, roots map[string]*os.Root, keep map[string]bool) ([]dirMeta, error) {
	var dirs []dirMeta
	matched := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read the backup file: %w", err)
		}
		meta, ok, err := extractEntry(tr, header, targets, roots, keep)
		if err != nil {
			return nil, err
		}
		if ok {
			matched++
		}
		if meta != nil {
			dirs = append(dirs, *meta)
		}
	}
	if matched == 0 {
		return nil, errNoMatchedVolumes
	}
	return dirs, nil
}

func restoreDirMeta(dirs []dirMeta) {
	for i := len(dirs) - 1; i >= 0; i-- {
		d := dirs[i]
		if d.mode != 0 {
			_ = d.root.Chmod(d.rel, d.mode)
		}
		if !d.modTime.IsZero() {
			_ = d.root.Chtimes(d.rel, d.modTime, d.modTime)
		}
	}
}

func extractEntry(tr *tar.Reader, header *tar.Header, targets []fileTarget, roots map[string]*os.Root, keep map[string]bool) (*dirMeta, bool, error) {
	name, err := safeArchivePath(header.Name)
	if err != nil {
		return nil, false, err
	}
	if header.Typeflag == tar.TypeLink {
		return nil, false, fmt.Errorf("hard link %q is not allowed in a file backup", name)
	}
	target, rel, ok := matchTarget(targets, name)
	if !ok {
		return nil, false, skipUnmatchedEntry(tr, header, name)
	}
	root := roots[target.prefix]
	relOS := filepath.FromSlash(rel)
	full := target.host
	if rel != "." {
		full = filepath.Join(target.host, relOS)
		if err := rejectSymlinkAncestors(root, rel); err != nil {
			return nil, true, err
		}
	}
	switch header.Typeflag {
	case tar.TypeDir:
		meta, err := extractDir(root, rel, relOS, header)
		return meta, true, err
	case tar.TypeReg:
		return nil, true, extractFile(tr, root, target.prefix, rel, relOS, full, header, keep)
	case tar.TypeSymlink:
		return nil, true, extractSymlink(root, rel, relOS, full, header, keep)
	default:
		_, err := io.Copy(io.Discard, tr)
		return nil, true, err
	}
}

func skipUnmatchedEntry(tr *tar.Reader, header *tar.Header, name string) error {
	if header.Typeflag == tar.TypeSymlink {
		if err := checkArchiveSymlink(name, header.Linkname); err != nil {
			return err
		}
	}
	_, err := io.Copy(io.Discard, tr)
	return err
}

func restoreOwner(root *os.Root, relOS string, uid, gid int) error {
	err := root.Lchown(relOS, uid, gid)
	if err == nil || errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EPERM) {
		return nil
	}
	return err
}

func extractDir(root *os.Root, rel, relOS string, header *tar.Header) (*dirMeta, error) {
	if rel != "." {
		if info, err := root.Lstat(relOS); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("backup folder %q points to a symlink", rel)
		}
		if err := root.MkdirAll(relOS, 0o755); err != nil {
			return nil, err
		}
	}
	if err := restoreOwner(root, relOS, header.Uid, header.Gid); err != nil {
		return nil, err
	}
	return &dirMeta{root: root, rel: relOS, mode: header.FileInfo().Mode().Perm(), modTime: header.ModTime}, nil
}

func extractFile(tr *tar.Reader, root *os.Root, prefix, rel, relOS, full string, header *tar.Header, keep map[string]bool) error {
	if rel == "." {
		return fmt.Errorf("cannot write a file over volume root %s", prefix)
	}
	if keep[full] || isTempBackupFile(path.Base(rel)) {
		_, err := io.Copy(io.Discard, tr)
		return err
	}
	if isSkippedSymlink(root, rel) {
		return fmt.Errorf("cannot overwrite kept symlink %q", rel)
	}
	if err := ensureParentDir(root, rel); err != nil {
		return err
	}
	perm := header.FileInfo().Mode().Perm()
	_ = root.Remove(relOS)
	file, err := root.OpenFile(relOS, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm|0o600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(file, tr)
	if err := errors.Join(copyErr, file.Close()); err != nil {
		return err
	}
	if err := restoreOwner(root, relOS, header.Uid, header.Gid); err != nil {
		return err
	}
	if err := root.Chmod(relOS, perm); err != nil {
		return err
	}
	if !header.ModTime.IsZero() {
		_ = root.Chtimes(relOS, header.ModTime, header.ModTime)
	}
	return nil
}

func extractSymlink(root *os.Root, rel, relOS, full string, header *tar.Header, keep map[string]bool) error {
	linkname := header.Linkname
	if err := safeSymlink(rel, linkname); err != nil {
		return err
	}
	if keep[full] || isTempBackupFile(path.Base(rel)) {
		return nil
	}
	if isSkippedSymlink(root, rel) {
		return fmt.Errorf("cannot overwrite kept symlink %q", rel)
	}
	if err := ensureParentDir(root, rel); err != nil {
		return err
	}
	_ = root.Remove(relOS)
	if err := root.Symlink(linkname, relOS); err != nil {
		return err
	}
	return restoreOwner(root, relOS, header.Uid, header.Gid)
}

func ensureParentDir(root *os.Root, rel string) error {
	parent := path.Dir(rel)
	if parent == "." {
		return nil
	}
	return root.MkdirAll(filepath.FromSlash(parent), 0o755)
}

func rejectSymlinkAncestors(root *os.Root, rel string) error {
	if rel == "." {
		return nil
	}
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		anc := filepath.FromSlash(strings.Join(parts[:i], "/"))
		info, err := root.Lstat(anc)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("backup path %q goes through symlink %q", rel, strings.Join(parts[:i], "/"))
		}
	}
	return nil
}

func clearDir(root *os.Root, host, rel string, keep map[string]bool) (bool, error) {
	dir, err := root.Open(filepath.FromSlash(rel))
	if err != nil {
		return false, err
	}
	entries, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		return false, err
	}
	keptAny := false
	for _, entry := range entries {
		kept, err := clearDirEntry(root, host, rel, entry, keep)
		if err != nil {
			return false, err
		}
		keptAny = keptAny || kept
	}
	return keptAny, nil
}

func clearDirEntry(root *os.Root, host, rel string, entry fs.DirEntry, keep map[string]bool) (bool, error) {
	entryRel := entry.Name()
	if rel != "." {
		entryRel = path.Join(rel, entry.Name())
	}
	entryOS := filepath.FromSlash(entryRel)
	full := filepath.Join(host, entryOS)
	if keep[full] || isTempBackupFile(entry.Name()) {
		return true, nil
	}
	if entry.Type()&os.ModeSymlink != 0 && isSkippedSymlink(root, entryRel) {
		return true, nil
	}
	if entry.Type().IsDir() {
		subKept, err := clearDir(root, host, entryRel, keep)
		if err != nil || subKept {
			return subKept, err
		}
	}
	return false, root.RemoveAll(entryOS)
}

func isSkippedSymlink(root *os.Root, relSlash string) bool {
	link, err := root.Readlink(filepath.FromSlash(relSlash))
	return err == nil && safeSymlink(relSlash, link) != nil
}

func (e *filesEngine) Size(ctx context.Context) (int64, error) {
	targets, err := e.b.apps.appFileTargets(ctx, e.app)
	if err != nil {
		return 0, err
	}
	excluded := excludedSQLite(e.b.apps.live(e.app), targets)
	var total int64
	for _, target := range targets {
		size, err := targetSize(ctx, target.host, excluded)
		if err != nil {
			return 0, err
		}
		total += size
	}
	return total, nil
}

func targetSize(ctx context.Context, host string, excluded map[string]bool) (int64, error) {
	var total int64
	err := filepath.WalkDir(host, func(full string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if full != host && (excluded[full] || isTempBackupFile(entry.Name())) {
			return skipIfDir(entry)
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		if info, err := entry.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total, err
}

func (e *filesEngine) Check(ctx context.Context, from source) error {
	targets, err := e.b.apps.appFileTargets(ctx, e.app)
	if err != nil {
		return notChecked{err}
	}
	gz, err := gzip.NewReader(from.backup)
	if err != nil {
		return fmt.Errorf("the backup is not gzipped: %w", err)
	}
	defer gz.Close()
	symlinks := map[string]bool{}
	tr := tar.NewReader(gz)
	matched := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read the backup file: %w", err)
		}
		ok, err := checkTarEntry(tr, header, targets, symlinks)
		if err != nil {
			return err
		}
		if ok {
			matched++
		}
	}
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	if matched == 0 {
		return errNoMatchedVolumes
	}
	return nil
}

func checkTarEntry(tr *tar.Reader, header *tar.Header, targets []fileTarget, symlinks map[string]bool) (bool, error) {
	name, err := safeArchivePath(header.Name)
	if err != nil {
		return false, err
	}
	if err := rejectArchiveSymlinkAncestors(name, symlinks); err != nil {
		return false, err
	}
	_, rel, matched := matchTarget(targets, name)
	switch header.Typeflag {
	case tar.TypeSymlink:
		if err := checkEntrySymlink(matched, rel, name, header.Linkname); err != nil {
			return false, err
		}
		symlinks[name] = true
		return matched, nil
	case tar.TypeLink:
		return false, fmt.Errorf("hard link %q is not allowed in a file backup", name)
	default:
		if header.Typeflag == tar.TypeDir && symlinks[name] {
			return false, fmt.Errorf("backup folder %q points to a symlink", name)
		}
		if _, err := io.Copy(io.Discard, tr); err != nil {
			return false, fmt.Errorf("read %s: %w", name, err)
		}
		return matched, nil
	}
}

func checkEntrySymlink(matched bool, rel, name, linkname string) error {
	if matched {
		return safeSymlink(rel, linkname)
	}
	return checkArchiveSymlink(name, linkname)
}

func rejectArchiveSymlinkAncestors(name string, symlinks map[string]bool) error {
	parts := strings.Split(name, "/")
	for i := 1; i < len(parts); i++ {
		anc := strings.Join(parts[:i], "/")
		if symlinks[anc] {
			return fmt.Errorf("backup path %q goes through symlink %q", name, anc)
		}
	}
	return nil
}

func safeArchivePath(raw string) (string, error) {
	trimmed := strings.TrimSuffix(raw, "/")
	if trimmed == "" || strings.HasPrefix(raw, "/") || strings.ContainsRune(raw, '\x00') {
		return "", fmt.Errorf("unsafe path %q in backup", raw)
	}
	parts := strings.Split(trimmed, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("unsafe path %q in backup", raw)
		}
	}
	if len(parts) < 2 || (parts[0] != "bind" && parts[0] != "volume") {
		return "", fmt.Errorf("unexpected path %q in backup", raw)
	}
	if !filepath.IsLocal(filepath.FromSlash(trimmed)) {
		return "", fmt.Errorf("unsafe path %q in backup", raw)
	}
	return trimmed, nil
}

func checkArchiveSymlink(name, linkname string) error {
	rel := "."
	if parts := strings.SplitN(name, "/", 3); len(parts) == 3 {
		rel = parts[2]
	}
	return safeSymlink(rel, linkname)
}

func safeSymlink(rel, linkname string) error {
	if rel == "." || linkname == "" || strings.HasPrefix(linkname, "/") || filepath.IsAbs(linkname) || strings.ContainsRune(linkname, '\x00') {
		return fmt.Errorf("unsafe symlink %q -> %q", rel, linkname)
	}
	dest := path.Clean(path.Join(path.Dir(rel), linkname))
	if dest == ".." || strings.HasPrefix(dest, "../") {
		return fmt.Errorf("symlink %q -> %q leaves its volume", rel, linkname)
	}
	return nil
}

func matchTarget(targets []fileTarget, name string) (fileTarget, string, bool) {
	var best fileTarget
	var rel string
	found := false
	for _, target := range targets {
		nextRel, ok := targetRelPath(target.prefix, name)
		if !ok || (found && len(target.prefix) <= len(best.prefix)) {
			continue
		}
		best, rel, found = target, nextRel, true
	}
	return best, rel, found
}

func targetRelPath(prefix, name string) (string, bool) {
	if name == prefix {
		return ".", true
	}
	return strings.CutPrefix(name, prefix+"/")
}

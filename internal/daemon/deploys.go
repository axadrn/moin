package daemon

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/axadrn/moin/protocol"
)

const maxDeployLog = 1 << 20

const (
	deployRunning = "running"
	deployOK      = "ok"
	deployFailed  = "failed"
)

type DeployRecord struct {
	Number  int       `json:"number"`
	Source  string    `json:"source,omitempty"`
	At      time.Time `json:"at"`
	Ended   time.Time `json:"ended,omitzero"`
	Status  string    `json:"status"`
	Error   string    `json:"error,omitempty"`
	Commit  string    `json:"commit,omitempty"`
	Message string    `json:"message,omitempty"`
	Folder  string    `json:"folder,omitempty"`
	Image   string    `json:"image,omitempty"`
	ImageID string    `json:"image_id,omitempty"`
	Catalog string    `json:"catalog,omitempty"`
	From    int       `json:"from,omitempty"`
	Copies  []string  `json:"copies,omitempty"`
	Live    bool      `json:"live,omitempty"`
}

func (r DeployRecord) What() string {
	if r.Catalog != "" {
		return "catalog " + r.Catalog
	}
	parts := []string{}
	if r.Commit != "" {
		parts = append(parts, r.Commit[:min(len(r.Commit), 7)])
	}
	if r.Image != "" {
		parts = append(parts, path.Base(r.Image))
	}
	if r.ImageID != "" {
		parts = append(parts, r.ImageID[:min(len(r.ImageID), 7)])
	}
	if r.Message != "" {
		parts = append(parts, r.Message)
	}
	return strings.Join(parts, " ")
}

type DeployLog struct {
	DeployRecord
	Log string `json:"log"`
}

func DeploysHere(dir, app string) ([]DeployRecord, error) {
	a := newApps(dir)
	numbers, err := a.deployed(app)
	if err != nil {
		return nil, err
	}
	current := a.current(app)
	slices.Reverse(numbers)
	list := []DeployRecord{}
	for _, number := range numbers {
		record := a.record(app, number)
		record.Live = number == current
		list = append(list, record)
	}
	return list, nil
}

func DeployLogHere(dir, app string, number int) (DeployLog, error) {
	a := newApps(dir)
	numbers, err := a.deployed(app)
	if err != nil {
		return DeployLog{}, err
	}
	if !slices.Contains(numbers, number) {
		return DeployLog{}, fmt.Errorf("v%d of %s is not on the server: see them with `%s`", number, app, appCommand(app, "app", "history"))
	}
	deploy := DeployLog{DeployRecord: a.record(app, number)}
	deploy.Live = number == a.current(app)
	body, err := os.ReadFile(filepath.Join(a.releaseDir(app, number), "deploy.log"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return DeployLog{}, err
	}
	deploy.Log = string(body)
	return deploy, nil
}

func (a *apps) deployed(app string) ([]int, error) {
	if !protocol.ValidAppName(app) {
		return nil, fmt.Errorf("%q is not a valid app name: lowercase letters, digits and dashes", app)
	}
	numbers := a.releases(app)
	if len(numbers) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrNoApp, app)
	}
	return numbers, nil
}

func (a *apps) record(app string, number int) DeployRecord {
	dir := a.releaseDir(app, number)
	release, err := readRelease(dir)
	if err == nil && release.Deploy != nil {
		record := *release.Deploy
		record.Number = number
		return record
	}
	record := DeployRecord{Number: number}
	if info, err := os.Stat(dir); err == nil {
		record.At = info.ModTime()
	}
	return record
}

type recorder struct {
	DeployRecord
	dir string
	log *os.File
	out func(string, ...any)
}

func (r *recorder) logf(format string, args ...any) {
	r.out(format, args...)
	fmt.Fprintf(r.log, format+"\n", args...)
}

func (a *apps) startRecord(start protocol.DeployStart, out func(string, ...any)) (*recorder, error) {
	dir := a.releaseDir(start.App, start.Number)
	_ = os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	log, err := os.OpenFile(filepath.Join(dir, "deploy.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	r := &recorder{DeployRecord: a.newRecord(start), dir: dir, log: log, out: out}
	if err := r.save(); err != nil {
		log.Close()
		return nil, err
	}
	return r, nil
}

func (a *apps) newRecord(start protocol.DeployStart) DeployRecord {
	record := DeployRecord{
		Number:  start.Number,
		Source:  start.Source,
		At:      time.Now(),
		Status:  deployRunning,
		Catalog: start.Catalog,
		From:    start.FromNumber,
		Image:   start.ImageName,
	}
	if start.ImageName != "" {
		record.ImageID = strings.TrimPrefix(start.Image, prefixed(start.App)+":")
	}
	switch {
	case start.SourceFile != "":
		record.Commit, record.Folder, record.Message = archiveCommit(start.SourceFile), start.Folder, commitLine(start.Message)
	case start.Catalog == "":
		base := a.record(start.App, cmp.Or(start.FromNumber, a.current(start.App)))
		record.Commit, record.Folder, record.Catalog, record.Message = base.Commit, base.Folder, base.Catalog, base.Message
		if record.Image == "" {
			record.Image, record.ImageID = base.Image, base.ImageID
		}
	}
	return record
}

func (r *recorder) end(err error) {
	r.Ended = time.Now()
	r.Status = deployOK
	if err != nil {
		r.Status, r.Error = deployFailed, err.Error()
		fmt.Fprintf(r.log, "failed: %s\n", err)
	}
	r.log.Close()
	trimLog(r.log.Name(), maxDeployLog)
	if err := r.save(); err != nil {
		slog.Warn("write the deploy's record", "folder", r.dir, "error", err)
	}
}

func (r *recorder) save() error {
	record := r.DeployRecord
	return changeRelease(r.dir, func(release *releaseJSON) { release.Deploy = &record })
}

func (a *apps) stopped(app string, number int, live bool) {
	record := a.record(app, number)
	if record.Status != deployRunning {
		return
	}
	record.Ended = time.Now()
	record.Status = deployOK
	if !live {
		record.Status, record.Error = deployFailed, "the deploy stopped before it was live"
	}
	err := changeRelease(a.releaseDir(app, number), func(release *releaseJSON) { release.Deploy = &record })
	if err != nil {
		slog.Warn("write the deploy's record", "app", app, "number", number, "error", err)
	}
}

func trimLog(path string, max int64) {
	info, err := os.Stat(path)
	if err != nil || info.Size() <= max {
		return
	}
	file, err := os.Open(path)
	if err != nil {
		return
	}
	body := make([]byte, max)
	_, err = file.ReadAt(body, info.Size()-max)
	file.Close()
	if err != nil {
		return
	}
	if line := bytes.IndexByte(body, '\n'); line >= 0 {
		body = body[line+1:]
	}
	cut := fmt.Appendf(nil, "(the lines before are cut: the log keeps its last %d MB)\n", max>>20)
	if err := writeWhole(path, append(cut, body...)); err != nil {
		slog.Warn("cut the deploy log", "file", path, "error", err)
	}
}

var commitPattern = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

func archiveCommit(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	archive, err := gzip.NewReader(file)
	if err != nil {
		return ""
	}
	header, err := tar.NewReader(archive).Next()
	if err != nil || header.Typeflag != tar.TypeXGlobalHeader {
		return ""
	}
	commit := header.PAXRecords["comment"]
	if !commitPattern.MatchString(commit) {
		return ""
	}
	return commit
}

func commitLine(message string) string {
	line, _, _ := strings.Cut(message, "\n")
	line = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, line)
	if runes := []rune(line); len(runes) > 200 {
		line = string(runes[:200])
	}
	return line
}

func (a *apps) keepRecordOnly(app string, number int) {
	dir := a.releaseDir(app, number)
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		switch entry.Name() {
		case "deploy.log", "release.json":
		default:
			_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
		}
	}
}

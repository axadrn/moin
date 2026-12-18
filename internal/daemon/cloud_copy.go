package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	neturl "net/url"
	"os"
	"strings"
	"syscall"
	"time"

	"filippo.io/age"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/report"
	"github.com/axadrn/moin/protocol"
)

type copyStart struct {
	App      string    `json:"app"`
	Database string    `json:"database"`
	MadeAt   time.Time `json:"made_at"`
	Size     int64     `json:"size"`
}

type copyUpload struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

var errTakesNoCopies = errors.New("takes no copies")

func takesCopies(ctx context.Context, watcher Watcher) bool {
	_, status, err := callWatcher(ctx, watcher, "/api/copies", copyStart{})
	return err == nil && status < 500 && status != http.StatusNotFound && status != http.StatusPaymentRequired && status != http.StatusUnauthorized
}

func takingCopies(ctx context.Context, watchers []Watcher) []Watcher {
	var taking []Watcher
	for _, watcher := range watchers {
		_, status, err := callWatcher(ctx, watcher, "/api/copies", copyStart{})
		if err == nil && (status == http.StatusNotFound || status == http.StatusPaymentRequired) {
			continue
		}
		taking = append(taking, watcher)
	}
	return taking
}

func (b *backups) toCloud(ctx context.Context, app string, database protocol.Database, id string, file *os.File, watchers []Watcher) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	at, _ := protocol.CopyTime(id)
	start := copyStart{App: app, Database: database.Path, MadeAt: at, Size: info.Size()}
	sent, failed := false, error(nil)
	for _, watcher := range watchers {
		upload, err := startCopy(ctx, watcher, start)
		if errors.Is(err, errTakesNoCopies) {
			continue
		}
		if err == nil {
			err = sendCopy(ctx, watcher, upload, file, start.Size)
		}
		if err != nil {
			slog.Warn("cloud copy: the watcher got no copy", "app", app, "copy", id, "error", err)
			failed = err
			continue
		}
		sent = true
		slog.Info("cloud copy: sent", "app", app, "database", database.Path, "copy", id, "size", start.Size)
	}
	switch {
	case sent:
		return nil
	case failed != nil:
		return failed
	}
	return errNoTaker
}

func startCopy(ctx context.Context, watcher Watcher, start copyStart) (copyUpload, error) {
	var upload copyUpload
	answer, status, err := callWatcher(ctx, watcher, "/api/copies", start)
	switch {
	case err != nil:
		return upload, err
	case status == http.StatusNotFound || status == http.StatusPaymentRequired:
		return upload, errTakesNoCopies
	case status == http.StatusTooManyRequests:
		return upload, fmt.Errorf("the watcher at %s takes no copy right now: %s", watcher.URL, answer)
	case status != http.StatusCreated:
		return upload, fmt.Errorf("the watcher at %s answered HTTP %d: %s", watcher.URL, status, answer)
	}
	if err := json.Unmarshal(answer, &upload); err != nil || upload.ID == "" {
		return upload, fmt.Errorf("the watcher at %s answered no copy", watcher.URL)
	}
	if err := checkCopyURL(upload.URL); err != nil {
		return upload, err
	}
	return upload, nil
}

func sendCopy(ctx context.Context, watcher Watcher, upload copyUpload, file *os.File, size int64) error {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, upload.URL, io.NopCloser(file))
	if err != nil {
		return err
	}
	request.ContentLength = size
	request.Header.Set("If-None-Match", "*")
	response, err := copyClient.Do(request)
	if err != nil {
		return err
	}
	answer, _ := io.ReadAll(io.LimitReader(response.Body, 300))
	response.Body.Close()
	if response.StatusCode/100 != 2 {
		return fmt.Errorf("the upload answered HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(answer)))
	}
	answer, status, err := callWatcher(ctx, watcher, "/api/copies/"+neturl.PathEscape(upload.ID)+"/done", nil)
	if err != nil {
		return err
	}
	if status/100 != 2 {
		return fmt.Errorf("the watcher at %s answered HTTP %d: %s", watcher.URL, status, answer)
	}
	return nil
}

var watcherClient = &http.Client{
	Timeout:       30 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func callWatcher(ctx context.Context, watcher Watcher, path string, body any) ([]byte, int, error) {
	parsed, err := neturl.Parse(watcher.URL)
	if err != nil || !(parsed.Scheme == "https" || parsed.Scheme == "http" && report.PlainHTTP(parsed.Hostname())) {
		return nil, 0, fmt.Errorf("the watcher url %q is not https", watcher.URL)
	}
	data, err := json.Marshal(body)
	if err != nil {
		return nil, 0, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(watcher.URL, "/")+path, bytes.NewReader(data))
	if err != nil {
		return nil, 0, err
	}
	request.Header.Set("Authorization", "Bearer "+watcher.Token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", build.Name+"/"+build.Version)
	response, err := watcherClient.Do(request)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(response.Body, 8<<10))
	return bytes.TrimSpace(answer), response.StatusCode, nil
}

func checkCopyURL(address string) error {
	parsed, err := neturl.Parse(address)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return errors.New("the address of a copy must be https")
	}
	return nil
}

var copyClient = &http.Client{
	Transport: &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, Control: refusePrivate}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 5 * time.Minute,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

var errPrivate = errors.New("the address of a copy is not on the public internet")

func refusePrivate(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !isPublic(ip.Unmap()) {
		return errPrivate
	}
	return nil
}

type CloudRestore struct {
	App      string `json:"app"`
	Database string `json:"database"`
	Copy     string `json:"copy"`
	URL      string `json:"url"`
	Key      string `json:"key"`
}

func CloudRestoreHere(ctx context.Context, dir string, r CloudRestore, out io.Writer) (Restored, error) {
	a := newApps(dir)
	if err := a.mustHave(r.App); err != nil {
		return Restored{}, err
	}
	b := a.backups
	key, err := age.ParseHybridIdentity(strings.TrimSpace(r.Key))
	if err != nil {
		return Restored{}, errors.New("this is not a backup key: one starts with AGE-SECRET-KEY-PQ-1")
	}
	b.key = key
	database, err := b.one(r.App, r.Database)
	if err != nil {
		return Restored{}, err
	}
	if err := checkCopyURL(r.URL); err != nil {
		return Restored{}, err
	}
	fmt.Fprintf(out, "downloading the copy %s from %s cloud\n", r.Copy, build.Name)
	file, err := a.downloadCopy(ctx, r.URL)
	if err != nil {
		return Restored{}, err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	fmt.Fprintf(out, "restoring %s to %s\n", database.Path, r.Copy)
	undo, err := b.restoreFile(ctx, r.App, database, file, out)
	if err != nil {
		return Restored{}, err
	}
	return Restored{Database: database.Path, To: r.Copy, Undo: undoPrefix + undo}, nil
}

func (a *apps) downloadCopy(ctx context.Context, address string) (*os.File, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	response, err := copyClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("download the copy: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download the copy: HTTP %d. The address works for 5 minutes: run the restore again", response.StatusCode)
	}
	if err := os.MkdirAll(a.tempDir(), 0o700); err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(a.tempDir(), tempName("download-*.age"))
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(file, response.Body); err != nil {
		file.Close()
		os.Remove(file.Name())
		return nil, fmt.Errorf("download the copy: %w", err)
	}
	return file, nil
}

func (b *backups) restoreFile(ctx context.Context, app string, database protocol.Database, file *os.File, out io.Writer) (undo string, err error) {
	unlockRestore, err := b.lockRestore(ctx, app, out)
	if err != nil {
		return "", err
	}
	defer unlockRestore()
	mark := restoreMark{ID: newRestoreID(), App: app, Database: database.Path, Undo: protocol.NewCopyID(time.Now()), State: protocol.RestoreRunning}
	if err := b.writeRestore(mark); err != nil {
		return "", fmt.Errorf("write the restore down: %w", err)
	}
	unlock := b.apps.lock(app)
	from := source{}
	if _, err = file.Seek(0, io.SeekStart); err == nil {
		from.copy, err = DecryptCopy(file, b.key)
	}
	if err == nil {
		err = b.engine(app, database).Restore(ctx, from, mark.Undo)
	}
	unlock()
	b.finish(mark, err)
	return mark.Undo, err
}

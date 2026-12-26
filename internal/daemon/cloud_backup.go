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

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/netutil"
	"github.com/axadrn/moin/protocol"
)

type backupStart struct {
	App      string    `json:"app"`
	Database string    `json:"database"`
	MadeAt   time.Time `json:"made_at"`
	Size     int64     `json:"size"`
}

type backupUpload struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

var errTakesNoBackups = errors.New("takes no backups")

func takesBackups(ctx context.Context, cloud Cloud) bool {
	_, status, err := callCloud(ctx, cloud, "/api/backups", backupStart{})
	return err == nil && status < 500 && status != http.StatusNotFound && status != http.StatusPaymentRequired && status != http.StatusUnauthorized
}

func takingBackups(ctx context.Context, cloud *Cloud) *Cloud {
	if cloud == nil {
		return nil
	}
	_, status, err := callCloud(ctx, *cloud, "/api/backups", backupStart{})
	if err == nil && (status == http.StatusNotFound || status == http.StatusPaymentRequired) {
		return nil
	}
	return cloud
}

func (b *backups) toCloud(ctx context.Context, app string, database protocol.Database, id string, file *os.File, cloud Cloud) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	at, _ := protocol.BackupTime(id)
	start := backupStart{App: app, Database: database.Path, MadeAt: at, Size: info.Size()}
	upload, err := startBackup(ctx, cloud, start)
	if errors.Is(err, errTakesNoBackups) {
		return errNoTaker
	}
	if err == nil {
		err = sendBackup(ctx, cloud, upload, file, start.Size)
	}
	if err != nil {
		slog.Warn("cloud backup: "+build.Name+" cloud got no backup", "app", app, "backup", id, "error", err)
		return err
	}
	slog.Info("cloud backup: sent", "app", app, "database", database.Path, "backup", id, "size", start.Size)
	return nil
}

func startBackup(ctx context.Context, cloud Cloud, start backupStart) (backupUpload, error) {
	var upload backupUpload
	answer, status, err := callCloud(ctx, cloud, "/api/backups", start)
	switch {
	case err != nil:
		return upload, err
	case status == http.StatusNotFound || status == http.StatusPaymentRequired:
		return upload, errTakesNoBackups
	case status == http.StatusTooManyRequests:
		return upload, fmt.Errorf("%s cloud at %s takes no backup right now: %s", build.Name, cloud.URL, answer)
	case status != http.StatusCreated:
		return upload, fmt.Errorf("%s cloud at %s answered HTTP %d: %s", build.Name, cloud.URL, status, answer)
	}
	if err := json.Unmarshal(answer, &upload); err != nil || upload.ID == "" {
		return upload, fmt.Errorf("%s cloud at %s answered no backup", build.Name, cloud.URL)
	}
	if err := checkBackupURL(upload.URL); err != nil {
		return upload, err
	}
	return upload, nil
}

func sendBackup(ctx context.Context, cloud Cloud, upload backupUpload, file *os.File, size int64) error {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, upload.URL, io.NopCloser(file))
	if err != nil {
		return scrubURL(err)
	}
	request.ContentLength = size
	request.Header.Set("If-None-Match", "*")
	response, err := backupClient.Do(request)
	if err != nil {
		return scrubURL(err)
	}
	answer, _ := io.ReadAll(io.LimitReader(response.Body, 300))
	response.Body.Close()
	if response.StatusCode/100 != 2 {
		return fmt.Errorf("the upload answered HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(answer)))
	}
	answer, status, err := callCloud(ctx, cloud, "/api/backups/"+neturl.PathEscape(upload.ID)+"/done", nil)
	if err != nil {
		return err
	}
	if status/100 != 2 {
		return fmt.Errorf("%s cloud at %s answered HTTP %d: %s", build.Name, cloud.URL, status, answer)
	}
	return nil
}

var cloudClient = &http.Client{
	Timeout:       30 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func callCloud(ctx context.Context, cloud Cloud, path string, body any) ([]byte, int, error) {
	if err := netutil.CheckHTTPSOrLocalhost(cloud.URL); err != nil {
		return nil, 0, fmt.Errorf("the cloud url %q %w", cloud.URL, err)
	}
	data, err := json.Marshal(body)
	if err != nil {
		return nil, 0, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(cloud.URL, "/")+path, bytes.NewReader(data))
	if err != nil {
		return nil, 0, err
	}
	request.Header.Set("Authorization", "Bearer "+cloud.Token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", build.Name+"/"+build.Version)
	response, err := cloudClient.Do(request)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(response.Body, 8<<10))
	return bytes.TrimSpace(answer), response.StatusCode, nil
}

func checkBackupURL(address string) error {
	parsed, err := neturl.Parse(address)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return errors.New("the address of a backup must be https")
	}
	return nil
}

var backupClient = &http.Client{
	Transport: &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, Control: refusePrivate}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 5 * time.Minute,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

var errPrivate = errors.New("the address of a backup is not on the public internet")

func refusePrivate(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !netutil.IsPublicIP(ip) {
		return errPrivate
	}
	return nil
}

type CloudRestore struct {
	App      string `json:"app"`
	Database string `json:"database"`
	Backup   string `json:"backup"`
	URL      string `json:"url"`
	Key      string `json:"key"`
}

func CloudRestoreOnServer(ctx context.Context, dir string, r CloudRestore, out io.Writer) (Restored, error) {
	a := newApps(dir)
	if err := a.mustHave(r.App); err != nil {
		return Restored{}, err
	}
	b := newBackups(a)
	key, err := parseBackupKey(r.Key)
	if err != nil {
		return Restored{}, err
	}
	b.key = key
	database, err := b.one(r.App, r.Database)
	if err != nil {
		return Restored{}, err
	}
	if err := checkBackupURL(r.URL); err != nil {
		return Restored{}, err
	}
	fmt.Fprintf(out, "downloading the backup %s from %s cloud\n", r.Backup, build.Name)
	file, err := a.downloadBackup(ctx, r.URL)
	if err != nil {
		return Restored{}, err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	fmt.Fprintf(out, "restoring %s to %s\n", database.Path, r.Backup)
	undo, err := b.restoreFile(ctx, r.App, database, file, out)
	if err != nil {
		return Restored{}, err
	}
	return Restored{Database: database.Path, To: r.Backup, Undo: undoPrefix + undo}, nil
}

func scrubURL(err error) error {
	var urlErr *neturl.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		return urlErr.Err
	}
	return err
}

func (a *apps) downloadBackup(ctx context.Context, address string) (*os.File, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, fmt.Errorf("download the backup: %w", scrubURL(err))
	}
	response, err := backupClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("download the backup: %w", scrubURL(err))
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download the backup: HTTP %d. The address works for 5 minutes: run the restore again", response.StatusCode)
	}
	if err := os.MkdirAll(a.tempDir(), 0o700); err != nil {
		return nil, err
	}
	if err := room(a.tempDir(), max(response.ContentLength, 0)); err != nil {
		return nil, fmt.Errorf("download the backup: %w", err)
	}
	file, err := os.CreateTemp(a.tempDir(), tempName("download-*.age"))
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(file, response.Body); err != nil {
		file.Close()
		os.Remove(file.Name())
		return nil, fmt.Errorf("download the backup: %w", scrubURL(err))
	}
	return file, nil
}

func (b *backups) restoreFile(ctx context.Context, app string, database protocol.Database, file *os.File, out io.Writer) (undo string, err error) {
	unlockRestore, err := b.lockRestore(ctx, app, out)
	if err != nil {
		return "", err
	}
	defer unlockRestore()
	mark := restoreMark{ID: newRestoreID(), App: app, Database: database.Path, Undo: protocol.NewBackupID(time.Now()), State: protocol.RestoreRunning}
	if err := b.writeRestore(mark); err != nil {
		return "", fmt.Errorf("write the restore down: %w", err)
	}
	unlock, err := b.apps.lockApp(app)
	if err != nil {
		b.finish(mark, err)
		return "", err
	}
	engine := b.engine(app, database)
	from, err := b.openBackupFile(file)
	if err == nil {
		var liveSize int64
		liveSize, err = engine.Size(ctx)
		from.size = max(from.size, liveSize)
	}
	if err == nil {
		err = engine.Restore(ctx, from, mark.Undo)
	}
	finishErr := b.finish(mark, err)
	unlock()
	if err == nil && finishErr != nil {
		return mark.Undo, fmt.Errorf("the restored data is in place, but could not save how the restore ended: %w", finishErr)
	}
	return mark.Undo, err
}

func (b *backups) openBackupFile(file *os.File) (source, error) {
	info, err := file.Stat()
	if err != nil {
		return source{}, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return source{}, err
	}
	plain, err := DecryptBackup(file, b.key)
	if err != nil {
		return source{}, err
	}
	return source{backup: plain, size: info.Size()}, nil
}

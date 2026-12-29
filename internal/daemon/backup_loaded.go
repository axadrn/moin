package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/protocol"
)

type loaded interface {
	dump(ctx context.Context, w io.Writer) error
	replace(ctx context.Context, backup io.Reader) error
	Size(ctx context.Context) (int64, error)
}

type overLive struct {
	b        *backups
	app      string
	database protocol.Database
	db       loaded
	ending   string
}

func (a *apps) serviceContainer(ctx context.Context, app, service, what string) (string, error) {
	if !protocol.ValidName(app) || !protocol.ValidService(service) {
		return "", errors.New("invalid app or service name")
	}
	out, err := a.output(ctx, "docker", "ps", "-q", "--filter", "status=running",
		"--filter", "label=com.docker.compose.project="+app,
		"--filter", "label=com.docker.compose.service="+service,
		"--filter", "label=com.docker.compose.oneoff=False")
	if err != nil {
		return "", err
	}
	container, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	if container == "" {
		return "", fmt.Errorf("the %s service %s of %s is not running", what, service, app)
	}
	return container, nil
}

func (a *apps) throwawayContainer(ctx context.Context, what, app, service string) (name string, remove func()) {
	sum := sha256.Sum256([]byte(app + "/" + service))
	name = tempName(what + "-" + hex.EncodeToString(sum[:4]))
	return name, func() {
		_, _ = a.output(context.WithoutCancel(ctx), "docker", "rm", "-f", "-v", name)
	}
}

type inspected struct {
	Image  string
	Config struct {
		Entrypoint []string
		Cmd        []string
	}
}

func (a *apps) mirror(ctx context.Context, live, name string, env []string, answers func(context.Context) bool, extraArgs ...string) error {
	return a.mirrorWith(ctx, live, name, env, answers, nil, extraArgs...)
}

func (a *apps) mirrorWith(ctx context.Context, live, name string, env []string, answers func(context.Context) bool, edit func(*inspected), extraArgs ...string) error {
	_, _ = a.output(ctx, "docker", "rm", "-f", "-v", name)
	out, err := a.output(ctx, "docker", "inspect", "-f", "{{json .}}", live)
	var c inspected
	if err == nil {
		err = json.Unmarshal([]byte(out), &c)
	}
	if err == nil && edit != nil {
		edit(&c)
	}
	if err == nil {
		_, err = a.outputEnv(ctx, env, "docker", mirrorArgs(name, c, env, extraArgs...)...)
	}
	if err == nil {
		err = waitFor(ctx, name, answers)
	}
	return err
}

func mirrorArgs(name string, live inspected, env []string, extraArgs ...string) []string {
	run := []string{"run", "-d", "--name", name, "--network", "none"}
	for _, setting := range env {
		key, _, _ := strings.Cut(setting, "=")
		run = append(run, "-e", key)
	}
	run = append(run, extraArgs...)
	entrypoint := ""
	command := slices.Concat(live.Config.Entrypoint, live.Config.Cmd)
	if len(live.Config.Entrypoint) > 0 {
		entrypoint, command = command[0], command[1:]
	}
	run = append(run, "--entrypoint", entrypoint, live.Image)
	return append(run, command...)
}

func (a *apps) roomForCheck(ctx context.Context, size int64) error {
	folder, err := a.output(ctx, "docker", "info", "-f", "{{.DockerRootDir}}")
	if err != nil {
		return nil
	}
	return room(strings.TrimSpace(folder), size)
}

const (
	readyTimeout = 3 * time.Minute
	readyPoll    = 500 * time.Millisecond
)

const entrypointDoneScript = `for f in /proc/[0-9]*/cmdline; do init=$(tr '\0' '\n' < "$f" 2>/dev/null | head -n 1); case "${init##*/}" in docker-init|tini) continue ;; esac; case "$(tr '\0' ' ' < "$f" 2>/dev/null)" in *entrypoint.s[h]*) exit 1 ;; esac; done`

func entrypointDone(ctx context.Context, container string) bool {
	return exec.CommandContext(ctx, "docker", "exec", container, "sh", "-c", entrypointDoneScript).Run() == nil
}

func waitFor(ctx context.Context, container string, answers func(context.Context) bool) error {
	deadline := time.Now().Add(readyTimeout)
	waitCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	ticker := time.NewTicker(readyPoll)
	defer ticker.Stop()
	for waitCtx.Err() == nil {
		if answers(waitCtx) {
			return nil
		}
		running, err := exec.CommandContext(waitCtx, "docker", "inspect", "-f", "{{.State.Running}}", container).Output()
		if (err != nil || strings.TrimSpace(string(running)) != "true") && waitCtx.Err() == nil {
			logs, _ := exec.CommandContext(waitCtx, "docker", "logs", "--tail", "20", container).CombinedOutput()
			slog.Error("a database container stopped", "container", container, "logs", string(logs))
			return errors.New("its container stopped")
		}
		if !time.Now().Before(deadline) {
			break
		}
		select {
		case <-waitCtx.Done():
		case <-ticker.C:
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.New("it did not answer in three minutes")
}

func (o overLive) Backup(ctx context.Context, w io.Writer) error { return o.db.dump(ctx, w) }

func (o overLive) undoFile(id string) string {
	return filepath.Join(o.b.apps.appDir(o.app), "undos", o.database.Service, id+o.ending)
}

func (o overLive) switchedFile(id string) string {
	return o.undoFile(id) + ".switched"
}

func (o overLive) servicesToStop() ([]string, error) {
	exclude := o.database.Service
	if o.database.Kind == protocol.DatabaseFiles {
		exclude = ""
	}
	return o.b.otherServices(o.app, exclude)
}

func (o overLive) Restore(ctx context.Context, from source, keepAs string) error {
	if from.undo != "" {
		file, err := os.Open(o.undoFile(from.undo))
		if err != nil {
			return fmt.Errorf("there is no state before the restore %s: it is older than the app keeps", from.undo)
		}
		defer file.Close()
		from.backup = file
	}
	folder := filepath.Dir(o.undoFile(keepAs))
	size, err := o.db.Size(ctx)
	if err == nil {
		err = os.MkdirAll(folder, 0o700)
	}
	if err == nil {
		err = room(folder, size)
	}
	if err != nil {
		return fmt.Errorf("%w; nothing changed", err)
	}
	others, err := o.servicesToStop()
	if err != nil {
		return fmt.Errorf("%w; nothing changed", err)
	}
	start := func() error { return nil }
	if len(others) > 0 {
		start, err = o.b.apps.stopServices(ctx, o.app, others...)
		if err != nil {
			return err
		}
	}
	ctx = context.WithoutCancel(ctx)
	if err := o.keep(ctx, keepAs); err != nil {
		return errors.Join(fmt.Errorf("keep the state before the restore: %w; nothing changed", err), start())
	}
	if err := o.db.replace(ctx, from.backup); err != nil {
		return errors.Join(o.back(ctx, keepAs, err), start())
	}
	markErr := o.markSwitched(keepAs)
	if markErr == nil && from.undo != "" {
		_ = os.Remove(o.undoFile(from.undo))
		_ = os.Remove(o.switchedFile(from.undo))
	}
	startErr := start()
	if markErr != nil {
		return errors.Join(fmt.Errorf("the restored data is in place, but could not save the restore state: %w", markErr), startErr)
	}
	if startErr != nil {
		return fmt.Errorf("the restored data is in place, but %w", startErr)
	}
	return nil
}

func (o overLive) markSwitched(keepAs string) error {
	err := o.b.markRestoreSwitched(o.app, o.database.Path, keepAs)
	if err != nil {
		err = o.b.markRestoreSwitched(o.app, o.database.Path, keepAs)
	}
	if err != nil {
		slog.Error("backup: note that a restore switched", "app", o.app, "database", o.database.Path, "error", err)
		_ = writeWhole(o.switchedFile(keepAs), nil)
	}
	return err
}

func (o overLive) keep(ctx context.Context, id string) error {
	name := o.undoFile(id)
	file, err := os.OpenFile(name+".new", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	err = errors.Join(o.db.dump(ctx, file), file.Sync(), file.Close())
	if err == nil {
		err = os.Rename(name+".new", name)
	}
	if err == nil {
		err = syncFile(filepath.Dir(name))
	}
	if err != nil {
		_ = os.Remove(name + ".new")
	}
	return err
}

func (o overLive) back(ctx context.Context, id string, why error) error {
	file, err := os.Open(o.undoFile(id))
	if err == nil {
		defer file.Close()
		err = o.db.replace(ctx, file)
	}
	if err != nil {
		return fmt.Errorf("%w, and going back failed too (%w): the state before is the undo %s", why, err, id)
	}
	_ = os.Remove(o.undoFile(id))
	return fmt.Errorf("%w; the data is as it was before", why)
}

func (o overLive) Recover(ctx context.Context, mark restoreMark) (bool, error) {
	_ = os.Remove(o.undoFile(mark.Undo) + ".new")
	if mark.State == restoreSwitched || exists(o.switchedFile(mark.Undo)) {
		if mark.From != "" {
			_ = os.Remove(o.undoFile(mark.From))
			_ = os.Remove(o.switchedFile(mark.From))
		}
		return true, nil
	}
	if !exists(o.undoFile(mark.Undo)) {
		return false, nil
	}
	others, err := o.servicesToStop()
	if err != nil {
		return false, err
	}
	if len(others) > 0 {
		if err := o.b.apps.stopOnly(ctx, o.app, others...); err != nil {
			return false, fmt.Errorf("stop the app: %w", err)
		}
	}
	file, err := os.Open(o.undoFile(mark.Undo))
	if err != nil {
		return false, err
	}
	defer file.Close()
	if err := o.db.replace(ctx, file); err != nil {
		return false, err
	}
	return false, os.Remove(o.undoFile(mark.Undo))
}

func (o overLive) Undos(ctx context.Context) ([]protocol.Backup, error) {
	files, _ := filepath.Glob(o.undoFile("*"))
	undos := []protocol.Backup{}
	for _, file := range files {
		id := strings.TrimSuffix(filepath.Base(file), o.ending)
		if at, ok := protocol.BackupTime(id); ok {
			undos = append(undos, protocol.Backup{ID: id, At: at, Size: fileSize(file)})
		}
	}
	slices.SortFunc(undos, func(a, b protocol.Backup) int { return strings.Compare(b.ID, a.ID) })
	return undos, nil
}

func (o overLive) Drop(ctx context.Context, id string) error {
	_ = os.Remove(o.switchedFile(id))
	err := os.Remove(o.undoFile(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

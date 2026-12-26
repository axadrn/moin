package daemon

import (
	"cmp"
	"context"
	"database/sql"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

type HistoryEntry struct {
	ID     int64     `json:"id"`
	At     time.Time `json:"at"`
	Who    string    `json:"who"`
	App    string    `json:"app,omitempty"`
	Action string    `json:"action"`
	Detail string    `json:"detail,omitempty"`
	OK     bool      `json:"ok"`
	Error  string    `json:"error,omitempty"`
}

const (
	historyDefaultLimit = 50
	historyMaxLimit     = 500
	historyMaxRows      = 5000
	authLogTailBytes    = 128 << 10
)

var (
	authLogFiles   = []string{"/var/log/auth.log", "/var/log/secure"}
	journalSSHLogs = readSSHJournal
	sha256Pattern  = regexp.MustCompile(`SHA256:[A-Za-z0-9+/=]+`)
)

func ResolveActor(ctx context.Context) string {
	if auth := os.Getenv("SSH_USER_AUTH"); auth != "" {
		if fp := fingerprintFromAuth(auth); fp != "" {
			return nameForFingerprint(fp)
		}
	}
	if conn := os.Getenv("SSH_CONNECTION"); conn != "" {
		return actorFromSSHConnection(ctx, conn)
	}
	return build.Name
}

func actorFromSSHConnection(ctx context.Context, conn string) string {
	if fields := strings.Fields(conn); len(fields) >= 2 {
		if fp := sshLogFingerprint(ctx, fields[0], fields[1]); fp != "" {
			return nameForFingerprint(fp)
		}
	}
	if user := os.Getenv("SUDO_USER"); user != "" {
		return user
	}
	return "ssh"
}

func fingerprintFromAuth(auth string) string {
	text := auth
	if file, err := os.Open(auth); err == nil {
		body, readErr := io.ReadAll(io.LimitReader(file, 64<<10))
		file.Close()
		if readErr == nil {
			text = string(body)
		}
	}
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "publickey "); ok {
			line = strings.TrimSpace(rest)
		}
		pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
		if err == nil {
			return ssh.FingerprintSHA256(pub)
		}
	}
	return ""
}

func sshLogFingerprint(ctx context.Context, clientIP, clientPort string) string {
	if logText := journalSSHLogs(ctx); logText != "" {
		if fp := parseSSHAuthFingerprint(logText, clientIP, clientPort); fp != "" {
			return fp
		}
	}
	for _, path := range authLogFiles {
		logText, err := readFileTail(path, authLogTailBytes)
		if err != nil {
			continue
		}
		if fp := parseSSHAuthFingerprint(logText, clientIP, clientPort); fp != "" {
			return fp
		}
	}
	return ""
}

func readSSHJournal(ctx context.Context) string {
	qctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(qctx, "journalctl", "-t", "sshd", "-t", "sshd-session", "-n", "200", "--no-pager", "-o", "cat").Output()
	if err != nil {
		return ""
	}
	return string(out)
}

func parseSSHAuthFingerprint(logText, clientIP, clientPort string) string {
	if clientIP == "" || clientPort == "" {
		return ""
	}
	needle := " from " + clientIP + " port " + clientPort
	lines := strings.Split(logText, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		if !strings.Contains(line, "Accepted publickey") {
			continue
		}
		if !matchesClientPort(line, needle) {
			continue
		}
		if fp := sha256Pattern.FindString(line); fp != "" {
			return fp
		}
	}
	return ""
}

func matchesClientPort(line, needle string) bool {
	rest := line
	for {
		index := strings.Index(rest, needle)
		if index < 0 {
			return false
		}
		after := index + len(needle)
		if after == len(rest) || rest[after] == ' ' || rest[after] == '\t' {
			return true
		}
		rest = rest[after:]
	}
}

func nameForFingerprint(fp string) string {
	keys, err := KeysOnServer()
	if err != nil {
		return shortFingerprint(fp)
	}
	for _, key := range keys {
		if key.Fingerprint == fp && key.Name != "" {
			return key.Name
		}
	}
	return shortFingerprint(fp)
}

func shortFingerprint(fp string) string {
	return fp[:min(len(fp), 19)]
}

func readFileTail(name string, limit int64) (string, error) {
	file, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if info.Size() > limit {
		if _, err := file.Seek(info.Size()-limit, io.SeekStart); err != nil {
			return "", err
		}
	}
	body, err := io.ReadAll(io.LimitReader(file, limit))
	return string(body), err
}

func RecordHistory(dir, who, app, action, detail string, err error) {
	who = cmp.Or(who, build.Name)
	okVal := 1
	errText := ""
	if err != nil {
		okVal = 0
		errText = err.Error()
	}
	if writeErr := changeState(dir, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO history (at, who, app, action, detail, ok, error) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			time.Now().UTC(), who, app, action, detail, okVal, errText); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM history WHERE id <= (SELECT id FROM history ORDER BY id DESC LIMIT 1 OFFSET ?)`, historyMaxRows)
		return err
	}); writeErr != nil {
		slog.Error("history: write", "error", writeErr)
	}
}

func HistoryOnServer(dir, app string, limit int) ([]HistoryEntry, error) {
	if app != "" {
		if err := protocol.CheckName(app); err != nil {
			return nil, err
		}
	}
	if limit <= 0 {
		limit = historyDefaultLimit
	}
	limit = min(limit, historyMaxLimit)
	db, err := openState(dir)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var rows *sql.Rows
	if app != "" {
		rows, err = db.Query(`SELECT id, at, who, app, action, detail, ok, error FROM history WHERE app = ? ORDER BY at DESC, id DESC LIMIT ?`, app, limit)
	} else {
		rows, err = db.Query(`SELECT id, at, who, app, action, detail, ok, error FROM history ORDER BY at DESC, id DESC LIMIT ?`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []HistoryEntry{}
	for rows.Next() {
		var entry HistoryEntry
		if err := rows.Scan(&entry.ID, &entry.At, &entry.Who, &entry.App, &entry.Action, &entry.Detail, &entry.OK, &entry.Error); err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

package middleware

import (
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"
)

var quietPaths = []string{
	"/assets/*",
	"/favicon.ico",
	"/catalog/*/logo",
}

func quietPath(p string) bool {
	for _, pattern := range quietPaths {
		if strings.HasSuffix(pattern, "/*") {
			if strings.HasPrefix(p, strings.TrimSuffix(pattern, "*")) {
				return true
			}
			continue
		}
		if matched, _ := path.Match(pattern, p); matched {
			return true
		}
	}
	return false
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func RequestLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		written := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(written, r)
		level := slog.LevelInfo
		if quietPath(r.URL.Path) && written.status < http.StatusBadRequest {
			level = slog.LevelDebug
		}
		slog.Log(r.Context(), level, "http request", "method", r.Method, "path", r.URL.Path, "status", written.status, "duration_ms", time.Since(start).Milliseconds())
	})
}

package middleware

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQuietPath(t *testing.T) {
	for path, want := range map[string]bool{
		"/assets/dev/components/css/components.css": true,
		"/favicon.ico":          true,
		"/catalog/grafana/logo": true,
		"/catalog":              false,
		"/catalog/grafana":      false,
		"/docs":                 false,
	} {
		if got := quietPath(path); got != want {
			t.Errorf("quietPath(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestRequestLoggingLevels(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	for _, tc := range []struct {
		path   string
		status int
		want   string
	}{
		{"/catalog/grafana/logo", http.StatusOK, "level=DEBUG"},
		{"/catalog/missing/logo", http.StatusNotFound, "level=INFO"},
		{"/catalog", http.StatusOK, "level=INFO"},
	} {
		buf.Reset()
		h := RequestLogging(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
		}))
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, tc.path, nil))
		if got := buf.String(); !strings.Contains(got, tc.want) {
			t.Errorf("%s (%d) logged %q, want %s", tc.path, tc.status, got, tc.want)
		}
	}
}

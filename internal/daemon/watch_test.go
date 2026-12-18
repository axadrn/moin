package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/axadrn/moin/internal/alert"
)

func journal(t *testing.T) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &out
}

type webhook struct {
	mu   sync.Mutex
	got  []alert.Message
	fail bool
}

func (h *webhook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fail {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	var message alert.Message
	_ = json.NewDecoder(r.Body).Decode(&message)
	h.got = append(h.got, message)
}

func (h *webhook) titles() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	titles := []string{}
	for _, message := range h.got {
		titles = append(titles, message.Title)
	}
	return strings.Join(titles, " | ")
}

func TestAlertOnceAndWhenOver(t *testing.T) {
	journal(t)
	hook := &webhook{}
	server := httptest.NewServer(hook)
	defer server.Close()
	config := Config{Name: "prod", Alerts: []alert.Destination{{Kind: "webhook", URL: server.URL}}}
	dir := t.TempDir()
	problem := map[string]alert.Message{"disk": {Server: "prod", Title: "the disk is 95% full"}}

	w := newWatch(newApps(dir))
	hook.fail = true
	w.alert(context.Background(), config, problem)
	hook.fail = false
	w.alert(context.Background(), config, problem)
	w.alert(context.Background(), config, problem)
	w.save()
	if got := hook.titles(); got != "the disk is 95% full" {
		t.Fatalf("alerts = %q", got)
	}
	w = newWatch(newApps(dir))
	w.alert(context.Background(), config, problem)
	w.alert(context.Background(), config, nil)
	w.alert(context.Background(), config, nil)
	if got := hook.titles(); got != "the disk is 95% full | over: the disk is 95% full" {
		t.Fatalf("alerts = %q", got)
	}
	if !hook.got[1].OK || hook.got[0].OK {
		t.Fatalf("ok flags: %+v", hook.got)
	}
	if hook.got[0].Event != "disk" || hook.got[1].Event != "disk" {
		t.Fatalf("events: %+v", hook.got)
	}
}

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	a := newApps(dir)
	problem := map[string]alert.Message{"disk": {Server: "prod", Title: "the disk is 95% full"}}

	w := newWatch(a, newBackups(a))
	hook.fail = true
	w.alert(context.Background(), config, problem)
	hook.fail = false
	w.alert(context.Background(), config, problem)
	w.alert(context.Background(), config, problem)
	w.save()
	if got := hook.titles(); got != "the disk is 95% full" {
		t.Fatalf("alerts = %q", got)
	}
	w = newWatch(a, newBackups(a))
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

func TestContainersRetriesOnceOnInspectError(t *testing.T) {
	fakeCommand(t, "docker", `dir=$(dirname "$0")
case "$1" in
ps) echo "cid1" ;;
inspect)
	if [ ! -f "$dir/tried" ]; then
		touch "$dir/tried"
		echo "Error: No such object: gone" >&2
		exit 1
	fi
	echo "shop running 0 0"
	;;
esac
`)
	a := newApps(t.TempDir())
	liveApp(t, a, "shop")
	got, err := a.containers(t.Context())
	if err != nil {
		t.Fatalf("containers: %v", err)
	}
	if !got["shop"].running {
		t.Fatalf("shop containers = %+v, want running", got["shop"])
	}
}

func TestRemoveOldCheckContainers(t *testing.T) {
	journal(t)
	first := tempName("check-a1b2c3d4")
	second := tempName("check-deadbeef")
	unrelated := "other-" + tempName("check-12345678")
	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
case "$1" in
ps)
	printf '%s\n%s\n%s\n' "`+first+`" "`+second+`" "`+unrelated+`"
	;;
rm)
	printf '%s\n' "$*" >> "$dir/rm.log"
	;;
esac
`)
	a := newApps(t.TempDir())
	a.removeOldCheckContainers(t.Context())
	raw, err := os.ReadFile(filepath.Join(bin, "rm.log"))
	if err != nil {
		t.Fatalf("read rm.log: %v", err)
	}
	log := string(raw)
	if !strings.Contains(log, "rm -f -v "+first) || !strings.Contains(log, "rm -f -v "+second) {
		t.Fatalf("rm.log = %q, want both check containers removed", log)
	}
	if strings.Contains(log, unrelated) {
		t.Fatalf("rm.log = %q, must not remove unrelated container %s", log, unrelated)
	}
}

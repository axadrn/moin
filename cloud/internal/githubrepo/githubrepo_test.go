package githubrepo

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestNowAsksGitHubOnceAnHour(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "" {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Path {
		case "/repos/" + Repo:
			w.Write([]byte(`{"stargazers_count": 1234}`))
		case "/repos/" + Repo + "/releases":
			w.Write([]byte(`[{"assets": [{"name": "moin-linux-amd64", "download_count": 40}, {"name": "moin-darwin-arm64", "download_count": 2}, {"name": "SHA256SUMS", "download_count": 500}]}, {"assets": [{"name": "moin-linux-arm64", "download_count": 100}, {"name": "update.sh", "download_count": 7}]}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	apiURL = server.URL

	if got := Now(); got != (Numbers{}) {
		t.Fatalf("before the answer: %+v", got)
	}
	want := Numbers{Stars: 1234, Downloads: 142}
	deadline := time.Now().Add(2 * time.Second)
	for Now() != want && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	for range 100 {
		Now()
	}
	if got := Now(); got != want || calls.Load() != 2 {
		t.Fatalf("numbers = %+v after %d calls, want %+v after 2", got, calls.Load(), want)
	}
	if Stars(false) != "1.2k" {
		t.Errorf("Stars(false) = %q", Stars(false))
	}
}

func TestShort(t *testing.T) {
	for stars, want := range map[int]string{7: "7", 950: "950", 1234: "1.2k", 12345: "12k"} {
		if got := Short(stars); got != want {
			t.Errorf("Short(%d) = %q, want %q", stars, got, want)
		}
	}
}

// TestStarsHideASmallCount: below 100 the count shows only in
// development.
func TestStarsHideASmallCount(t *testing.T) {
	mu.Lock()
	numbers, checked = Numbers{Stars: 9}, time.Now()
	mu.Unlock()
	if got := Stars(false); got != "" {
		t.Errorf("Stars(false) = %q, want none", got)
	}
	if got := Stars(true); got != "9" {
		t.Errorf("Stars(true) = %q, want 9", got)
	}
}

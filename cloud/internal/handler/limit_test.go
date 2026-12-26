package handler

import (
	"fmt"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLocalPath(t *testing.T) {
	for next, want := range map[string]string{
		"/cli?code=BCDF-GHJK":  "/cli?code=BCDF-GHJK",
		"":                     "/done",
		"https://evil.example": "/done",
		"//evil.example":       "/done",
		`/\evil.example`:       "/done",
		"cloud":                "/done",
		"javascript:alert(1)":  "/done",
		"/done#ok":             "/done#ok",
	} {
		if got := localPath(next); got != want {
			t.Errorf("localPath(%q) = %q, want %q", next, got, want)
		}
	}
}

func TestSameOrigin(t *testing.T) {
	c := &Cloud{appURL: "https://moin.run"}
	for _, tc := range []struct {
		name   string
		origin string
		site   string
		want   bool
	}{
		{"empty", "", "", true},
		{"matching origin", "https://moin.run", "same-origin", true},
		{"other origin", "https://evil.example", "same-origin", false},
		{"cross site fetch", "https://moin.run", "cross-site", false},
		{"same site fetch", "", "same-site", false},
	} {
		r := httptest.NewRequest("POST", "https://moin.run/login", nil)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if tc.site != "" {
			r.Header.Set("Sec-Fetch-Site", tc.site)
		}
		if got := c.sameOrigin(r); got != tc.want {
			t.Errorf("%s: sameOrigin = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestClientIP(t *testing.T) {
	for _, tc := range []struct {
		name   string
		remote string
		cf     string
		want   string
	}{
		{"public remote ignores CF header", "198.51.100.7:54321", "203.0.113.9", "198.51.100.7"},
		{"public ipv6 ignores CF header", "[2001:db8::1]:54321", "203.0.113.9", "2001:db8::/64"},
		{"mapped ipv4 remote unmaps to ipv4", "[::ffff:198.51.100.7]:54321", "", "198.51.100.7"},
		{"loopback ipv4 trusts CF header", "127.0.0.1:12345", "203.0.113.9", "203.0.113.9"},
		{"loopback ipv6 trusts CF header", "[::1]:12345", "203.0.113.9", "203.0.113.9"},
		{"mapped loopback trusts CF header", "[::ffff:127.0.0.1]:12345", "203.0.113.9", "203.0.113.9"},
		{"private 10.x trusts CF header", "10.0.0.5:443", "203.0.113.9", "203.0.113.9"},
		{"loopback without CF header uses remote", "127.0.0.1:12345", "", "127.0.0.1"},
	} {
		r := httptest.NewRequest("GET", "https://cloud.example.com/", nil)
		r.RemoteAddr = tc.remote
		if tc.cf != "" {
			r.Header.Set("CF-Connecting-IP", tc.cf)
		}
		if got := clientIP(r); got != tc.want {
			t.Errorf("%s: clientIP = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestClientIPIPv6Slash64Bucket(t *testing.T) {
	r1 := httptest.NewRequest("GET", "https://cloud.example.com/", nil)
	r1.RemoteAddr = "[2001:db8:1:2::1]:12345"
	r2 := httptest.NewRequest("GET", "https://cloud.example.com/", nil)
	r2.RemoteAddr = "[2001:db8:1:2::ffff]:54321"
	r3 := httptest.NewRequest("GET", "https://cloud.example.com/", nil)
	r3.RemoteAddr = "127.0.0.1:12345"
	r3.Header.Set("CF-Connecting-IP", "2001:db8:1:2::9999")
	rOther := httptest.NewRequest("GET", "https://cloud.example.com/", nil)
	rOther.RemoteAddr = "[2001:db8:1:3::1]:12345"

	want := "2001:db8:1:2::/64"
	for name, key := range map[string]string{
		"direct ::1":    clientIP(r1),
		"direct ::ffff": clientIP(r2),
		"proxied":       clientIP(r3),
	} {
		if key != want {
			t.Errorf("%s: clientIP = %q, want %q", name, key, want)
		}
	}
	if got := clientIP(rOther); got != "2001:db8:1:3::/64" {
		t.Errorf("different /64: clientIP = %q, want 2001:db8:1:3::/64", got)
	}
}

func TestLimitCapAndPrune(t *testing.T) {
	window := time.Minute
	l := newLimit(2, window)
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	for i := range maxTracked {
		if !l.allow(fmt.Sprintf("k-%d", i), t0) {
			t.Fatalf("key %d denied before cap", i)
		}
	}
	if len(l.seen) != maxTracked {
		t.Fatalf("len(seen) = %d, want %d", len(l.seen), maxTracked)
	}
	for i := range 100 {
		if !l.allow(fmt.Sprintf("overflow-%d", i), t0.Add(time.Second)) {
			t.Fatalf("new legitimate key %d denied at cap", i)
		}
		if len(l.seen) > maxTracked {
			t.Fatalf("len(seen) = %d exceeded cap %d", len(l.seen), maxTracked)
		}
	}
	if _, ok := l.seen["k-0"]; ok {
		t.Fatal("oldest key k-0 was not evicted at cap")
	}
	if !l.allow("k-100", t0.Add(time.Second)) {
		t.Fatal("existing key denied within quota")
	}
	if l.allow("k-100", t0.Add(time.Second)) {
		t.Fatal("existing key allowed past quota")
	}
	if !l.allow("after-window", t0.Add(window)) {
		t.Fatal("new key denied after window elapsed")
	}
	if len(l.seen) != 102 {
		t.Fatalf("len(seen) after prune = %d, want 102", len(l.seen))
	}
}

func TestLimitEvictsOldestAtCap(t *testing.T) {
	window := time.Minute
	l := newLimit(1, window)
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	if !l.allow("oldest", t0) {
		t.Fatal("oldest key denied")
	}
	for i := 1; i < maxTracked-1; i++ {
		if !l.allow(fmt.Sprintf("mid-%d", i), t0.Add(time.Second)) {
			t.Fatalf("mid key %d denied", i)
		}
	}
	if !l.allow("newest", t0.Add(2*time.Second)) {
		t.Fatal("newest key denied")
	}
	if len(l.seen) != maxTracked {
		t.Fatalf("len(seen) = %d, want %d", len(l.seen), maxTracked)
	}

	if !l.allow("legitimate-client", t0.Add(3*time.Second)) {
		t.Fatal("new legitimate client denied when table full")
	}
	if len(l.seen) != maxTracked {
		t.Fatalf("len(seen) = %d, want %d", len(l.seen), maxTracked)
	}
	if _, stillTracked := l.seen["oldest"]; stillTracked {
		t.Fatal("oldest entry was not evicted")
	}
	if l.allow("newest", t0.Add(3*time.Second)) {
		t.Fatal("newest entry lost its rate limit after eviction")
	}

	if !l.allow("after-mid-expire", t0.Add(window+time.Second)) {
		t.Fatal("new client denied when expired entries could be pruned")
	}
	if len(l.seen) != 3 {
		t.Fatalf("len(seen) after pruning expired = %d, want 3", len(l.seen))
	}
}

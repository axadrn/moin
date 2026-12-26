package build

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIsRelease(t *testing.T) {
	cases := []struct {
		version string
		want    bool
	}{
		{"v0.0.0", true},
		{"v1.2.3", true},
		{"v10.20.30", true},
		{"v1.0.0-alpha.1", true},
		{"v1.0.0-beta.2", true},
		{"v1.0.0-rc.1+build.123", true},
		{"v1.2.3+20260101", true},
		{"", false},
		{"dev", false},
		{"1.2.3", false},
		{"v1.2", false},
		{"v1.2.3.4", false},
		{"v01.2.3", false},
		{"v1.02.3", false},
		{"v1.2.03", false},
		{"v-1.2.3", false},
		{"v1.2.3-", false},
		{"v1.2.3+", false},
		{"v1.2.3-beta..1", false},
		{"v1.2.3-beta_1", false},
		{"v1.2.3+bad/meta", false},
		{"v1.2.a", false},
	}
	for _, tc := range cases {
		if got := IsRelease(tc.version); got != tc.want {
			t.Errorf("IsRelease(%q) = %t, want %t", tc.version, got, tc.want)
		}
	}
}

func TestNewerVersion(t *testing.T) {
	cases := []struct {
		candidate string
		current   string
		want      bool
	}{
		{"v1.2.4", "v1.2.3", true},
		{"v1.3.0", "v1.2.9", true},
		{"v2.0.0", "v1.9.9", true},
		{"v1.2.3", "v1.2.3", false},
		{"v1.2.2", "v1.2.3", false},
		{"v1.0.0", "v1.0.0-beta.1", true},
		{"v1.0.0-beta.1", "v1.0.0", false},
		{"v1.0.0-beta.10", "v1.0.0-beta.2", true},
		{"v1.0.0-beta.2", "v1.0.0-beta.10", false},
		{"v1.0.0-beta", "v1.0.0-1", true},
		{"v1.0.0-1", "v1.0.0-beta", false},
		{"v1.0.0-beta", "v1.0.0-alpha", true},
		{"v1.0.0-rc.1", "v1.0.0-beta.9", true},
		{"v1.0.0-alpha.1", "v1.0.0-alpha", true},
		{"v1.0.0-alpha", "v1.0.0-alpha.1", false},
		{"v1.0.0+2", "v1.0.0+1", false},
		{"dev", "v1.0.0", false},
		{"v1.0.0", "dev", false},
		{"", "", false},
		{"not-a-version", "v1.0.0", false},
	}
	for _, tc := range cases {
		if got := NewerVersion(tc.candidate, tc.current); got != tc.want {
			t.Errorf("NewerVersion(%q, %q) = %t, want %t", tc.candidate, tc.current, got, tc.want)
		}
	}
}

func TestAskLatestErrorWording(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	orig := Releases
	Releases = server.URL
	t.Cleanup(func() { Releases = orig })

	_, err := AskLatest(context.Background())
	if err == nil || err.Error() != "Could not find the newest version on GitHub. Try again later" {
		t.Fatalf("AskLatest err = %v, want Kinderbuch GitHub error", err)
	}
}

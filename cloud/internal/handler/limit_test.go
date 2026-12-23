package handler

import (
	"net/http/httptest"
	"testing"
)

func TestLocalPath(t *testing.T) {
	for next, want := range map[string]string{
		"/cli?code=BCDF-GHJK":  "/cli?code=BCDF-GHJK",
		"":                     "/cloud",
		"https://evil.example": "/cloud",
		"//evil.example":       "/cloud",
		`/\evil.example`:       "/cloud",
		"cloud":                "/cloud",
		"javascript:alert(1)":  "/cloud",
		"/cloud#servers":       "/cloud#servers",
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

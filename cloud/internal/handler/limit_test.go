package handler

import (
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

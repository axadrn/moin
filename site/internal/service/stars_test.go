package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/axadrn/moin/internal/build"
)

func TestStarsPaginationCapped(t *testing.T) {
	var pages atomic.Int32
	fullPage := make([]githubRelease, 100)
	for i := range fullPage {
		fullPage[i] = githubRelease{
			Assets: []struct {
				Name      string `json:"name"`
				Downloads int64  `json:"download_count"`
			}{{Name: build.Name + "-linux-amd64", Downloads: 1}},
		}
	}
	payload, err := json.Marshal(fullPage)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		pages.Add(1)
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	oldAPI := githubAPI
	githubAPI = server.URL
	t.Cleanup(func() { githubAPI = oldAPI })

	downloads, err := fetchReleaseDownloads()
	if err != nil {
		t.Fatalf("fetchReleaseDownloads: %v", err)
	}
	if got := int(pages.Load()); got != maxStarPages {
		t.Errorf("pages fetched = %d, want %d", got, maxStarPages)
	}
	if want := int64(maxStarPages * 100); downloads != want {
		t.Errorf("downloads = %d, want %d", downloads, want)
	}
}

func TestStarsBodySizeCapped(t *testing.T) {
	big := `{"pad":"` + strings.Repeat("a", maxGitHubBody+1024) + `","stargazers_count":42}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(big))
	}))
	defer server.Close()

	oldAPI := githubAPI
	githubAPI = server.URL
	t.Cleanup(func() { githubAPI = oldAPI })

	var out struct {
		Stars int `json:"stargazers_count"`
	}
	if err := getGitHub("/repos/example/repo", &out); err == nil {
		t.Fatalf("getGitHub decoded oversized body without error: %+v", out)
	}
}

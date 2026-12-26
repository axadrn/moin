package service

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/site/internal/model"
)

const (
	maxStarPages  = 20
	maxGitHubBody = 8 << 20
)

type RepoNumbers struct {
	Stars     int
	Downloads int64
}

var (
	githubAPI    = "https://api.github.com"
	githubClient = &http.Client{Timeout: 5 * time.Second}

	starsMu      sync.Mutex
	starsNumbers RepoNumbers
	starsChecked time.Time
	starsAsking  bool
	starsFailing bool
)

func Repo() RepoNumbers {
	starsMu.Lock()
	defer starsMu.Unlock()
	if !starsAsking && time.Since(starsChecked) > time.Hour {
		starsAsking = true
		go refreshRepo()
	}
	return starsNumbers
}

func refreshRepo() {
	answer, err := fetchRepo()
	starsMu.Lock()
	defer starsMu.Unlock()
	starsAsking = false
	starsChecked = time.Now()
	switch {
	case err == nil:
		starsNumbers, starsFailing = answer, false
	case !starsFailing:
		starsFailing = true
		slog.Warn("github numbers", "error", err)
	}
}

type githubRelease struct {
	Assets []struct {
		Name      string `json:"name"`
		Downloads int64  `json:"download_count"`
	} `json:"assets"`
}

func fetchRepo() (RepoNumbers, error) {
	var repo struct {
		Stars int `json:"stargazers_count"`
	}
	if err := getGitHub("/repos/"+model.Repo, &repo); err != nil {
		return RepoNumbers{}, err
	}
	downloads, err := fetchReleaseDownloads()
	if err != nil {
		return RepoNumbers{}, err
	}
	return RepoNumbers{Stars: repo.Stars, Downloads: downloads}, nil
}

func fetchReleaseDownloads() (int64, error) {
	var total int64
	for page := 1; page <= maxStarPages; page++ {
		var releases []githubRelease
		if err := getGitHub(fmt.Sprintf("/repos/%s/releases?per_page=100&page=%d", model.Repo, page), &releases); err != nil {
			return 0, err
		}
		total += countAssetDownloads(releases)
		if len(releases) < 100 {
			return total, nil
		}
	}
	return total, nil
}

func countAssetDownloads(releases []githubRelease) int64 {
	var total int64
	prefix := build.Name + "-"
	for _, release := range releases {
		for _, asset := range release.Assets {
			if strings.HasPrefix(asset.Name, prefix) {
				total += asset.Downloads
			}
		}
	}
	return total
}

func getGitHub(path string, into any) error {
	request, err := http.NewRequest(http.MethodGet, githubAPI+path, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	response, err := githubClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("github: %s", response.Status)
	}
	return json.NewDecoder(io.LimitReader(response.Body, maxGitHubBody)).Decode(into)
}

const starsShowAt = 100

func Stars(development bool) string {
	stars := Repo().Stars
	if stars == 0 || (stars < starsShowAt && !development) {
		return ""
	}
	return shortStars(stars)
}

func shortStars(stars int) string {
	switch {
	case stars < 1000:
		return fmt.Sprint(stars)
	case stars < 10000:
		return fmt.Sprintf("%.1fk", float64(stars)/1000)
	default:
		return fmt.Sprintf("%dk", stars/1000)
	}
}

package githubrepo

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/axadrn/moin/internal/build"
)

const Repo = "axadrn/moin"

type Numbers struct {
	Stars     int
	Downloads int64
}

var (
	apiURL = "https://api.github.com"
	client = &http.Client{Timeout: 5 * time.Second}

	mu      sync.Mutex
	numbers Numbers
	checked time.Time
	asking  bool
	failing bool
)

func Now() Numbers {
	mu.Lock()
	defer mu.Unlock()
	if !asking && time.Since(checked) > time.Hour {
		asking = true
		go refresh()
	}
	return numbers
}

func refresh() {
	answer, err := fetch()
	mu.Lock()
	defer mu.Unlock()
	asking = false
	checked = time.Now()
	switch {
	case err == nil:
		numbers, failing = answer, false
	case !failing:
		failing = true
		slog.Warn("github numbers", "error", err)
	}
}

func fetch() (Numbers, error) {
	var repo struct {
		Stars int `json:"stargazers_count"`
	}
	if err := get("/repos/"+Repo, &repo); err != nil {
		return Numbers{}, err
	}
	answer := Numbers{Stars: repo.Stars}
	for page := 1; ; page++ {
		var releases []struct {
			Assets []struct {
				Name      string `json:"name"`
				Downloads int64  `json:"download_count"`
			} `json:"assets"`
		}
		if err := get(fmt.Sprintf("/repos/%s/releases?per_page=100&page=%d", Repo, page), &releases); err != nil {
			return Numbers{}, err
		}
		for _, release := range releases {
			for _, asset := range release.Assets {
				if strings.HasPrefix(asset.Name, build.Name+"-") {
					answer.Downloads += asset.Downloads
				}
			}
		}
		if len(releases) < 100 {
			return answer, nil
		}
	}
}

func get(path string, into any) error {
	request, err := http.NewRequest(http.MethodGet, apiURL+path, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("github: %s", response.Status)
	}
	return json.NewDecoder(response.Body).Decode(into)
}

const starsShowAt = 100

func Stars(development bool) string {
	stars := Now().Stars
	if stars == 0 || (stars < starsShowAt && !development) {
		return ""
	}
	return Short(stars)
}

func Short(stars int) string {
	switch {
	case stars < 1000:
		return fmt.Sprint(stars)
	case stars < 10000:
		return fmt.Sprintf("%.1fk", float64(stars)/1000)
	default:
		return fmt.Sprintf("%dk", stars/1000)
	}
}

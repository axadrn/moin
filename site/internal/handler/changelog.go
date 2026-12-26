package handler

import (
	"io/fs"
	"log/slog"
	"net/http"
	"strings"

	"github.com/axadrn/moin/site/internal/model"
	"github.com/axadrn/moin/site/internal/service"
	"github.com/axadrn/moin/site/internal/ui/pages"
)

func Changelog(files fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		releases, err := service.ChangelogReleases(files)
		if err != nil {
			slog.Error("changelog failed", "error", err)
			NotFound(w, r)
			return
		}
		render(w, r, pages.Changelog(releases))
	}
}

func ChangelogFeed(files fs.FS, appURL, name string) http.HandlerFunc {
	base := strings.TrimRight(appURL, "/")
	return func(w http.ResponseWriter, r *http.Request) {
		releases, err := service.ChangelogReleases(files)
		if err != nil {
			slog.Error("changelog feed failed", "error", err)
			http.Error(w, "no changelog", http.StatusNotFound)
			return
		}
		writeFeed(w, name+" changelog", base+"/changelog", "What shipped in "+name+", newest first.", releaseFeedItems(releases, base))
	}
}

func releaseFeedItems(releases []model.Release, base string) []feedItem {
	items := make([]feedItem, 0, len(releases))
	for _, release := range releases {
		items = append(items, feedItem{
			Title:       release.Version,
			Link:        base + "/changelog#" + release.Anchor(),
			GUID:        feedGUID{Value: base + "/changelog#" + release.Version},
			PubDate:     feedDate(release.Date),
			Description: release.InShort,
		})
	}
	return items
}

package handler

import (
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/axadrn/moin/site/internal/model"
	"github.com/axadrn/moin/site/internal/service"
	"github.com/axadrn/moin/site/internal/ui/pages"
)

func Home(files fs.FS, docs *service.Docs, numbers func() *pages.HomeNumbers) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		posts, err := service.LoadTweets(files)
		if err != nil {
			slog.Warn("home: tweets", "error", err)
		}
		render(w, r, pages.Home(posts, numbers(), featuredGuides(docs, 3)))
	}
}

func featuredGuides(docs *service.Docs, limit int) []*model.DocPage {
	groups, err := docs.Groups()
	if err != nil {
		slog.Warn("home: guides", "error", err)
		return nil
	}
	var guides []*model.DocPage
	for _, page := range groupPages(groups, "Guides") {
		if page.Slug == "guides/introduction" || page.Hidden {
			continue
		}
		guides = append(guides, page)
		if len(guides) == limit {
			break
		}
	}
	return guides
}

func groupPages(groups []model.DocGroup, title string) []*model.DocPage {
	for _, group := range groups {
		if group.Title == title {
			return group.Pages
		}
	}
	return nil
}

func NotFound(w http.ResponseWriter, r *http.Request) {
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && RedirectTrailingSlash(w, r) {
		return
	}
	w.WriteHeader(http.StatusNotFound)
	render(w, r, pages.NotFound())
}

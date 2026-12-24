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
		var guides []*model.DocPage
		groups, err := docs.Groups()
		if err != nil {
			slog.Warn("home: guides", "error", err)
		} else {
			for _, group := range groups {
				if group.Title == "Guides" {
					for _, page := range group.Pages {
						if page.Slug == "guides/introduction" || page.Hidden {
							continue
						}
						guides = append(guides, page)
						if len(guides) == 3 {
							break
						}
					}
					break
				}
			}
		}
		render(w, r, pages.Home(posts, numbers(), guides))
	}
}

func NotFound(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNotFound)
	render(w, r, pages.NotFound())
}

package handler

import (
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/axadrn/moin/cloud/internal/service"
	"github.com/axadrn/moin/cloud/internal/tweets"
	"github.com/axadrn/moin/cloud/internal/ui/pages"
)

func Home(files fs.FS, knocks func() *pages.HomeKnocks, numbers func() *pages.HomeNumbers) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		posts, err := tweets.Load(files)
		if err != nil {
			slog.Warn("home: tweets", "error", err)
		}
		guides, err := service.Guides(files)
		if err != nil {
			slog.Warn("home: guides", "error", err)
		}
		render(w, r, pages.Home(posts, knocks(), numbers(), guides[:min(len(guides), 3)]))
	}
}

func NotFound(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNotFound)
	render(w, r, pages.NotFound())
}

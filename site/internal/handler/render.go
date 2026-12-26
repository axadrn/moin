package handler

import (
	"log/slog"
	"net/http"

	"github.com/a-h/templ"
	"github.com/axadrn/moin/site/internal/middleware"
	"github.com/axadrn/moin/site/internal/service"
)

func isAction(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true"
}

func render(w http.ResponseWriter, r *http.Request, component templ.Component) {
	ctx := middleware.WithStars(r.Context(), service.Stars(middleware.RenderConfig(r.Context()).Development))
	if err := component.Render(ctx, w); err != nil {
		renderError(w, "render failed", err)
	}
}

func renderError(w http.ResponseWriter, message string, err error) {
	slog.Error(message, "error", err)
	http.Error(w, "Something broke on our side. Try again.", http.StatusInternalServerError)
}

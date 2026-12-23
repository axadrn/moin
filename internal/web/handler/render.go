package handler

import (
	"net/http"

	"github.com/a-h/templ"
	"github.com/axadrn/moin/internal/web/service"
)

type Handler struct {
	runner *service.Runner
	status *service.Status
	csrf   string
	stop   func()
}

func New(runner *service.Runner, status *service.Status, csrf string, stop func()) *Handler {
	return &Handler{
		runner: runner,
		status: status,
		csrf:   csrf,
		stop:   stop,
	}
}

func render(w http.ResponseWriter, r *http.Request, component templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = component.Render(r.Context(), w)
}

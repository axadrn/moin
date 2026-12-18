package handler

import (
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/axadrn/moin/cloud/internal/copies"
	"github.com/axadrn/moin/cloud/internal/ui/pages"
	"github.com/axadrn/moin/cloud/internal/workspace"
	"github.com/axadrn/moin/internal/watcher"
)

const copiesShown = 20

func (c *Cloud) page(w http.ResponseWriter, r *http.Request) (workspace.Workspace, pages.Cloud, bool) {
	space, ok := c.signedIn(r)
	if !ok {
		http.Redirect(w, r, "/login?"+url.Values{"next": {r.URL.RequestURI()}}.Encode(), http.StatusSeeOther)
		return space, pages.Cloud{}, false
	}
	w.Header().Set("Cache-Control", "no-store")
	return space, pages.Cloud{Mail: space.Mail, Plan: pages.PlanOf(space, time.Now(), c.Stripe != nil)}, true
}

func (c *Cloud) view(w http.ResponseWriter, space workspace.Workspace) (watcher.View, bool) {
	view, err := c.watchers.View(space.ID)
	if err != nil {
		renderError(w, "the watcher's view", err)
		return view, false
	}
	w.Header().Set("Refresh", "60")
	return view, true
}

func (c *Cloud) WorkspacePage(w http.ResponseWriter, r *http.Request) {
	space, frame, ok := c.page(w, r)
	if !ok {
		return
	}
	view, ok := c.view(w, space)
	if !ok {
		return
	}
	render(w, r, pages.CloudOverview(pages.CloudOverviewProps{Cloud: frame, View: view}))
}

func (c *Cloud) ServerPage(w http.ResponseWriter, r *http.Request) {
	space, frame, ok := c.page(w, r)
	if !ok {
		return
	}
	view, ok := c.view(w, space)
	if !ok {
		return
	}
	page, ok := view.ServerPage(r.PathValue("name"))
	if !ok {
		NotFound(w, r)
		return
	}
	render(w, r, pages.CloudServer(pages.CloudServerProps{Cloud: frame, ServerProps: page}))
}

func (c *Cloud) AlertsPage(w http.ResponseWriter, r *http.Request) {
	space, frame, ok := c.page(w, r)
	if !ok {
		return
	}
	view, ok := c.view(w, space)
	if !ok {
		return
	}
	render(w, r, pages.CloudAlerts(pages.CloudAlertsProps{Cloud: frame, View: view}))
}

func (c *Cloud) CopiesPage(w http.ResponseWriter, r *http.Request) {
	space, frame, ok := c.page(w, r)
	if !ok {
		return
	}
	server := r.URL.Query().Get("server")
	every, err := c.store.Copies(space.ID, "", "")
	if err != nil {
		renderError(w, "list the copies", err)
		return
	}
	stored, err := c.store.Storage(space.ID)
	if err != nil {
		renderError(w, "the storage of the copies", err)
		return
	}
	props := pages.CloudCopiesProps{Cloud: frame, Stored: stored, Limit: copies.StorageLimit(space), Keep: copies.Keep, Server: server}
	for _, one := range every {
		if !slices.Contains(props.Servers, one.Server) {
			props.Servers = append(props.Servers, one.Server)
		}
		if server == "" || one.Server == server {
			props.Copies = append(props.Copies, one)
		}
	}
	slices.Sort(props.Servers)
	props.All = len(props.Copies)
	if !r.URL.Query().Has("all") && len(props.Copies) > copiesShown {
		props.Copies = props.Copies[:copiesShown]
		query := url.Values{"all": {""}}
		if server != "" {
			query.Set("server", server)
		}
		props.More = "/cloud/copies?" + query.Encode()
	}
	render(w, r, pages.CloudCopies(props))
}

func (c *Cloud) PlanPage(w http.ResponseWriter, r *http.Request) {
	space, frame, ok := c.page(w, r)
	if !ok {
		return
	}
	servers, err := c.store.ServerNames(space.ID)
	if err != nil {
		renderError(w, "the servers", err)
		return
	}
	stored, err := c.store.Storage(space.ID)
	if err != nil {
		renderError(w, "the storage of the copies", err)
		return
	}
	render(w, r, pages.CloudPlan(pages.CloudPlanProps{Cloud: frame, Servers: len(servers), Stored: stored, Limit: copies.StorageLimit(space)}))
}

func (c *Cloud) ConnectPage(w http.ResponseWriter, r *http.Request) {
	_, frame, ok := c.page(w, r)
	if !ok {
		return
	}
	render(w, r, pages.CloudConnect(frame))
}

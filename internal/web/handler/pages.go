package handler

import (
	"context"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"net/url"
	"strings"

	"github.com/axadrn/moin/catalog"
	"github.com/axadrn/moin/internal/web/model"
	"github.com/axadrn/moin/internal/web/ui"
	"github.com/axadrn/moin/protocol"
)

func findAppView(overview model.Overview, server, app string) (*model.AppView, bool) {
	for i := range overview.Apps {
		if overview.Apps[i].Server == server && overview.Apps[i].Name == app {
			return &overview.Apps[i], true
		}
	}
	return nil, false
}

func findServerView(overview model.Overview, server string) (*model.ServerView, bool) {
	for i := range overview.Servers {
		if overview.Servers[i].Name == server {
			return &overview.Servers[i], true
		}
	}
	return nil, false
}

func (h *Handler) buildAppPaneProps(ctx context.Context, app model.AppView, rawTab string, force, showHeaderActs, lazyIfCold bool) ui.AppPaneProps {
	tab := ui.NormalizeAppSubTab(rawTab)
	props := ui.AppPaneProps{
		App:            app,
		Tab:            tab,
		ShowHeaderActs: showHeaderActs,
	}
	if tab == "overview" {
		return props
	}
	refresh := ""
	if force {
		refresh = "1"
	}
	lazyURL := "/partials/apps/" + app.Server + "/" + app.Name + partialQuery("tab", tab, "body", "1", "refresh", refresh)
	if lazyIfCold {
		switch tab {
		case "env":
			if !force {
				if names, ok := h.status.CachedAppEnv(app.Server, app.Name); ok {
					props.EnvNames = names
					return props
				}
			}
		case "domains":
			if !force {
				if domains, ok := h.status.CachedAppDomains(app.Server, app.Name); ok {
					props.Domains = domains
					return props
				}
			}
		case "backups":
			if !force {
				if backups, ok := h.status.CachedAppBackups(app.Server, app.Name); ok {
					props.Backups = backups
					return props
				}
			}
		case "deploys":
			if !force {
				if history, ok := h.status.CachedAppHistory(app.Server, app.Name); ok {
					props.History = history
					return props
				}
			}
		case "settings":
			if !force {
				if settings, ok := h.status.CachedAppSettings(app.Server, app.Name); ok {
					props.Settings = settings
					return props
				}
			}
		}
		props.Loading = true
		props.LazyURL = lazyURL
		return props
	}
	switch tab {
	case "env":
		names, err := h.status.AppEnv(ctx, app.Server, app.Name, force)
		if err != nil {
			props.Error = err.Error()
		} else {
			props.EnvNames = names
		}
	case "domains":
		domains, err := h.status.AppDomains(ctx, app.Server, app.Name, force)
		if err != nil {
			props.Error = err.Error()
		} else {
			props.Domains = domains
		}
	case "backups":
		props.Backups = h.status.AppBackups(ctx, app.Server, app.Name, force)
	case "deploys":
		history, err := h.status.AppHistory(ctx, app.Server, app.Name, force)
		if err != nil {
			props.Error = err.Error()
		} else {
			props.History = history
		}
	case "settings":
		settings, err := h.status.AppSettings(ctx, app.Server, app.Name, force)
		if err != nil {
			props.Error = err.Error()
		} else {
			props.Settings = settings
		}
	}
	return props
}

func (h *Handler) buildServerPaneProps(ctx context.Context, srv model.ServerView, rawTab string, force, lazyIfCold bool) ui.ServerPaneProps {
	tab := ui.NormalizeServerSubTab(rawTab)
	props := ui.ServerPaneProps{
		Server: srv,
		Tab:    tab,
	}
	if tab == "overview" || !srv.Online {
		return props
	}
	refresh := ""
	if force {
		refresh = "1"
	}
	lazyURL := "/partials/servers/" + srv.Name + partialQuery("tab", tab, "body", "1", "refresh", refresh)
	if lazyIfCold {
		switch tab {
		case "access":
			if !force {
				if access, ok := h.status.CachedServerAccess(srv.Name); ok {
					props.Access = access
					return props
				}
			}
		case "settings":
			if !force {
				if bucket, ok := h.status.CachedServerBucket(srv.Name); ok {
					props.Bucket = bucket
					return props
				}
			}
		}
		props.Loading = true
		props.LazyURL = lazyURL
		return props
	}
	switch tab {
	case "access":
		access, err := h.status.ServerAccess(ctx, srv.Name, force)
		if err != nil {
			props.Error = err.Error()
		} else {
			props.Access = access
		}
	case "settings":
		bucket, err := h.status.ServerBucket(ctx, srv.Name, force)
		if err != nil {
			props.Error = err.Error()
		} else {
			props.Bucket = bucket
		}
	}
	return props
}

func (h *Handler) Apps(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	tab := ui.NormalizeAppSubTab(r.URL.Query().Get("tab"))
	overview := h.status.Overview(r.Context(), false, force)
	server := r.URL.Query().Get("server")
	app := r.URL.Query().Get("app")
	if (server == "" || app == "") && len(overview.Apps) > 0 {
		server = overview.Apps[0].Server
		app = overview.Apps[0].Name
	} else if server == "" && len(overview.Servers) > 0 {
		server = overview.Servers[0].Name
	}
	selectedApp, _ := findAppView(overview, server, app)
	var pane ui.AppPaneProps
	if selectedApp != nil {
		pane = h.buildAppPaneProps(r.Context(), *selectedApp, tab, force, true, true)
	}
	render(w, r, ui.AppsPage(ui.AppsPageProps{
		PageProps: ui.PageProps{
			Tab:       "Apps",
			CSRF:      h.csrf,
			Server:    server,
			App:       app,
			ActiveRun: overview.ActiveRun,
			Overview:  overview,
		},
		Pane:        pane,
		SelectedApp: selectedApp,
	}))
}

func (h *Handler) Servers(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	tab := ui.NormalizeServerSubTab(r.URL.Query().Get("tab"))
	overview := h.status.Overview(r.Context(), false, force)
	server := r.URL.Query().Get("server")
	if server == "" && len(overview.Servers) > 0 {
		server = overview.Servers[0].Name
	}
	selectedServer, _ := findServerView(overview, server)
	var pane ui.ServerPaneProps
	if selectedServer != nil {
		pane = h.buildServerPaneProps(r.Context(), *selectedServer, tab, force, true)
	}
	render(w, r, ui.ServersPage(ui.ServersPageProps{
		PageProps: ui.PageProps{
			Tab:       "Servers",
			CSRF:      h.csrf,
			Server:    server,
			ActiveRun: overview.ActiveRun,
			Overview:  overview,
		},
		Pane:           pane,
		SelectedServer: selectedServer,
	}))
}

func (h *Handler) AppDetailPartial(w http.ResponseWriter, r *http.Request) {
	server := r.PathValue("server")
	app := r.PathValue("app")
	if err := protocol.CheckName(server); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := protocol.CheckName(app); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	force := r.URL.Query().Get("refresh") == "1"
	tab := ui.NormalizeAppSubTab(r.URL.Query().Get("tab"))
	bodyOnly := r.URL.Query().Get("body") == "1"
	overview := h.status.Overview(r.Context(), false, force)
	appView, ok := findAppView(overview, server, app)
	if !ok {
		http.Error(w, server+" does not run "+app, http.StatusNotFound)
		return
	}
	pane := h.buildAppPaneProps(r.Context(), *appView, tab, force, true, false)
	if bodyOnly {
		render(w, r, ui.AppSubTabBody(pane))
		return
	}
	render(w, r, ui.AppDetailPane(pane))
}

func (h *Handler) AppBackupsPartial(w http.ResponseWriter, r *http.Request) {
	server := r.PathValue("server")
	app := r.PathValue("app")
	if err := protocol.CheckName(server); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := protocol.CheckName(app); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	force := r.URL.Query().Get("refresh") == "1"
	backups := h.status.AppBackups(r.Context(), server, app, force)
	render(w, r, ui.AppBackupsCard(server, app, backups))
}

func (h *Handler) ServerDetailPartial(w http.ResponseWriter, r *http.Request) {
	server := r.PathValue("server")
	if err := protocol.CheckName(server); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	force := r.URL.Query().Get("refresh") == "1"
	tab := ui.NormalizeServerSubTab(r.URL.Query().Get("tab"))
	bodyOnly := r.URL.Query().Get("body") == "1"
	overview := h.status.Overview(r.Context(), false, force)
	srvView, ok := findServerView(overview, server)
	if !ok {
		fallback := model.ServerView{Name: server}
		srvView = &fallback
	}
	pane := h.buildServerPaneProps(r.Context(), *srvView, tab, force, false)
	if bodyOnly {
		render(w, r, ui.ServerSubTabBody(pane))
		return
	}
	render(w, r, ui.ServerDetailPane(pane))
}

func (h *Handler) ServerDetail(w http.ResponseWriter, r *http.Request) {
	server := r.PathValue("server")
	if err := protocol.CheckName(server); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	force := r.URL.Query().Get("refresh") == "1"
	tab := ui.NormalizeServerSubTab(r.URL.Query().Get("tab"))
	overview := h.status.Overview(r.Context(), false, force)
	srvView, ok := findServerView(overview, server)
	if !ok {
		fallback := model.ServerView{Name: server}
		srvView = &fallback
	}
	pane := h.buildServerPaneProps(r.Context(), *srvView, tab, force, true)
	render(w, r, ui.ServerDetailPage(ui.ServerPageProps{
		PageProps: ui.PageProps{
			Tab:       "Servers",
			CSRF:      h.csrf,
			Server:    server,
			ActiveRun: overview.ActiveRun,
			Overview:  overview,
		},
		Pane: pane,
	}))
}

func (h *Handler) AppDetail(w http.ResponseWriter, r *http.Request) {
	server := r.PathValue("server")
	app := r.PathValue("app")
	if err := protocol.CheckName(server); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := protocol.CheckName(app); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	force := r.URL.Query().Get("refresh") == "1"
	tab := ui.NormalizeAppSubTab(r.URL.Query().Get("tab"))
	overview := h.status.Overview(r.Context(), false, force)
	appView, ok := findAppView(overview, server, app)
	if !ok {
		http.Error(w, server+" does not run "+app, http.StatusNotFound)
		return
	}
	pane := h.buildAppPaneProps(r.Context(), *appView, tab, force, false, true)
	render(w, r, ui.AppDetailPage(ui.AppPageProps{
		PageProps: ui.PageProps{
			Tab:       "Apps",
			CSRF:      h.csrf,
			Server:    server,
			App:       app,
			ActiveRun: overview.ActiveRun,
			Overview:  overview,
		},
		Pane: pane,
	}))
}

func selectBackupIndex(backups []model.BackupView, selServer, selApp, selDB string) (int, string, string) {
	selected := 0
	for i, b := range backups {
		if b.Server == selServer && b.App == selApp && b.Database == selDB {
			selected = i
			break
		}
	}
	server, app := "", ""
	if len(backups) > 0 {
		server = backups[selected].Server
		app = backups[selected].App
	}
	return selected, server, app
}

func partialQuery(pairs ...string) string {
	q := url.Values{}
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			q.Set(pairs[i], pairs[i+1])
		}
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

func (h *Handler) Backups(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	selServer := r.URL.Query().Get("server")
	selApp := r.URL.Query().Get("app")
	selDB := r.URL.Query().Get("db")
	if !force {
		if overview, ok := h.status.CachedOverview(true); ok {
			selected, server, app := selectBackupIndex(overview.Backups, selServer, selApp, selDB)
			render(w, r, ui.BackupsPage(ui.BackupsPageProps{
				PageProps: ui.PageProps{
					Tab:       "Backups",
					CSRF:      h.csrf,
					Server:    server,
					App:       app,
					ActiveRun: overview.ActiveRun,
					Overview:  overview,
				},
				Selected: selected,
			}))
			return
		}
	}
	refresh := ""
	if force {
		refresh = "1"
	}
	render(w, r, ui.BackupsPage(ui.BackupsPageProps{
		PageProps: ui.PageProps{
			Tab:       "Backups",
			CSRF:      h.csrf,
			Server:    selServer,
			App:       selApp,
			ActiveRun: h.runner.ActiveChange(),
		},
		Loading: true,
		LazyURL: "/partials/backups" + partialQuery("server", selServer, "app", selApp, "db", selDB, "refresh", refresh),
	}))
}

func (h *Handler) BackupsPartial(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	overview := h.status.Overview(r.Context(), true, force)
	selServer := r.URL.Query().Get("server")
	selApp := r.URL.Query().Get("app")
	selDB := r.URL.Query().Get("db")
	selected, _, _ := selectBackupIndex(overview.Backups, selServer, selApp, selDB)
	render(w, r, ui.BackupsContent(overview, selected))
}

func (h *Handler) Catalog(w http.ResponseWriter, r *http.Request) {
	entries, err := h.status.Catalog(r.Context())
	errText := ""
	if err != nil {
		errText = err.Error()
	}
	render(w, r, ui.CatalogPage(ui.CatalogPageProps{
		PageProps: ui.PageProps{
			Tab:       "Catalog",
			CSRF:      h.csrf,
			ActiveRun: h.runner.ActiveChange(),
		},
		Entries: entries,
		Servers: h.status.ServerNames(),
		Error:   errText,
	}))
}

func (h *Handler) Cloud(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	selected := r.URL.Query().Get("server")
	if !force {
		if cloud, ok := h.status.CachedCloud(); ok {
			render(w, r, ui.CloudPage(ui.CloudPageProps{
				PageProps: ui.PageProps{
					Tab:       "Cloud",
					CSRF:      h.csrf,
					Server:    selected,
					ActiveRun: h.runner.ActiveChange(),
				},
				Cloud:    cloud,
				Selected: selected,
			}))
			return
		}
	}
	refresh := ""
	if force {
		refresh = "1"
	}
	render(w, r, ui.CloudPage(ui.CloudPageProps{
		PageProps: ui.PageProps{
			Tab:       "Cloud",
			CSRF:      h.csrf,
			Server:    selected,
			ActiveRun: h.runner.ActiveChange(),
		},
		Selected: selected,
		Loading:  true,
		LazyURL:  "/partials/cloud" + partialQuery("server", selected, "refresh", refresh),
	}))
}

func (h *Handler) CloudPartial(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	cloud := h.status.Cloud(r.Context(), force)
	selected := r.URL.Query().Get("server")
	render(w, r, ui.CloudContent(cloud, selected))
}

func (h *Handler) CatalogLogo(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := protocol.CheckName(slug); err != nil {
		http.NotFound(w, r)
		return
	}
	for _, logo := range []struct{ file, kind string }{
		{"logo.svg", "image/svg+xml"},
		{"logo.png", "image/png"},
	} {
		data, err := fs.ReadFile(catalog.Files, slug+"/"+logo.file)
		if err == nil {
			w.Header().Set("Content-Type", logo.kind)
			w.Header().Set("Cache-Control", "public, max-age=3600")
			_, _ = w.Write(data)
			return
		}
	}
	if _, ok := catalog.Compose(slug); !ok {
		http.NotFound(w, r)
		return
	}
	letter := html.EscapeString(strings.ToUpper(slug[:1]))
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="#2c2c2e"/><text x="16" y="21" text-anchor="middle" font-family="system-ui,sans-serif" font-size="15" font-weight="600" fill="#ffffff">%s</text></svg>`, letter)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write([]byte(svg))
}

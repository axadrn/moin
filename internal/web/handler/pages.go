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

func refreshParam(force bool) string {
	if force {
		return "1"
	}
	return ""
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

func (h *Handler) cachedAppPane(app model.AppView, tab string) (ui.AppPaneProps, bool) {
	props := ui.AppPaneProps{App: app, Tab: tab}
	switch tab {
	case "env":
		names, ok := h.status.CachedAppEnv(app.Server, app.Name)
		props.EnvNames = names
		return props, ok
	case "domains":
		domains, ok := h.status.CachedAppDomains(app.Server, app.Name)
		props.Domains = domains
		return props, ok
	case "backups":
		backups, ok := h.status.CachedAppBackups(app.Server, app.Name)
		props.Backups = backups
		return props, ok
	case "deploys":
		history, ok := h.status.CachedAppHistory(app.Server, app.Name)
		props.History = history
		return props, ok
	case "settings":
		settings, ok := h.status.CachedAppSettings(app.Server, app.Name)
		props.Settings = settings
		return props, ok
	default:
		return props, false
	}
}

func (h *Handler) loadAppPane(ctx context.Context, props ui.AppPaneProps, force bool) ui.AppPaneProps {
	var err error
	switch props.Tab {
	case "env":
		props.EnvNames, err = h.status.AppEnv(ctx, props.App.Server, props.App.Name, force)
	case "domains":
		props.Domains, err = h.status.AppDomains(ctx, props.App.Server, props.App.Name, force)
	case "backups":
		props.Backups = h.status.AppBackups(ctx, props.App.Server, props.App.Name, force)
	case "deploys":
		props.History, err = h.status.AppHistory(ctx, props.App.Server, props.App.Name, force)
	case "settings":
		props.Settings, err = h.status.AppSettings(ctx, props.App.Server, props.App.Name, force)
	}
	if err != nil {
		props.Error = err.Error()
	}
	return props
}

func (h *Handler) buildAppPaneProps(ctx context.Context, app model.AppView, rawTab string, force, lazyIfCold bool) ui.AppPaneProps {
	tab := ui.NormalizeAppSubTab(rawTab)
	props := ui.AppPaneProps{App: app, Tab: tab}
	if tab == "overview" {
		return props
	}
	if !lazyIfCold {
		return h.loadAppPane(ctx, props, force)
	}
	if !force {
		if cached, ok := h.cachedAppPane(app, tab); ok {
			return cached
		}
	}
	props.Loading = true
	props.LazyURL = "/partials/apps/" + app.Server + "/" + app.Name + partialQuery("tab", tab, "body", "1", "refresh", refreshParam(force))
	return props
}

func (h *Handler) cachedServerPane(srv model.ServerView, tab string) (ui.ServerPaneProps, bool) {
	props := ui.ServerPaneProps{Server: srv, Tab: tab}
	switch tab {
	case "top":
		top, ok := h.status.CachedServerTop(srv.Name)
		props.Top = top
		return props, ok
	case "history":
		history, ok := h.status.CachedServerHistory(srv.Name)
		props.History = history
		return props, ok
	case "access":
		access, ok := h.status.CachedServerAccess(srv.Name)
		props.Access = access
		return props, ok
	case "settings":
		bucket, ok := h.status.CachedServerBucket(srv.Name)
		props.Bucket = bucket
		return props, ok
	default:
		return props, false
	}
}

func (h *Handler) loadServerPane(ctx context.Context, props ui.ServerPaneProps, force bool) ui.ServerPaneProps {
	var err error
	switch props.Tab {
	case "top":
		props.Top, err = h.status.ServerTop(ctx, props.Server.Name, force)
	case "history":
		props.History, err = h.status.ServerHistory(ctx, props.Server.Name, force)
	case "access":
		props.Access, err = h.status.ServerAccess(ctx, props.Server.Name, force)
	case "settings":
		props.Bucket, err = h.status.ServerBucket(ctx, props.Server.Name, force)
	}
	if err != nil {
		props.Error = err.Error()
	}
	return props
}

func (h *Handler) buildServerPaneProps(ctx context.Context, srv model.ServerView, rawTab string, force, lazyIfCold bool) ui.ServerPaneProps {
	tab := ui.NormalizeServerSubTab(rawTab)
	props := ui.ServerPaneProps{Server: srv, Tab: tab}
	if tab == "overview" || !srv.Online {
		return props
	}
	if !lazyIfCold {
		return h.loadServerPane(ctx, props, force)
	}
	if !force {
		if cached, ok := h.cachedServerPane(srv, tab); ok {
			return cached
		}
	}
	props.Loading = true
	props.LazyURL = "/partials/servers/" + srv.Name + partialQuery("tab", tab, "body", "1", "refresh", refreshParam(force))
	return props
}

func offlineAppMessage(server string, srv model.ServerView) string {
	if srv.Error != "" {
		return server + " is offline (" + srv.Error + ")."
	}
	return server + " is offline right now."
}

func (h *Handler) resolveApp(w http.ResponseWriter, r *http.Request, partial bool) (model.Overview, model.AppView, string, bool, bool) {
	server := r.PathValue("server")
	app := r.PathValue("app")
	if err := protocol.CheckName(server); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return model.Overview{}, model.AppView{}, "", false, false
	}
	if err := protocol.CheckName(app); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return model.Overview{}, model.AppView{}, "", false, false
	}
	force := r.URL.Query().Get("refresh") == "1"
	tab := ui.NormalizeAppSubTab(r.URL.Query().Get("tab"))
	overview := h.status.Overview(r.Context(), false, force)
	appView, ok := findAppView(overview, server, app)
	if ok {
		return overview, *appView, tab, force, true
	}
	if overview.Error != "" {
		http.Error(w, overview.Error, http.StatusServiceUnavailable)
		return model.Overview{}, model.AppView{}, "", false, false
	}
	if srv, hasServer := findServerView(overview, server); hasServer && !srv.Online {
		http.Error(w, offlineAppMessage(server, *srv), http.StatusServiceUnavailable)
		return model.Overview{}, model.AppView{}, "", false, false
	}
	if !partial {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return model.Overview{}, model.AppView{}, "", false, false
	}
	http.Error(w, server+" does not have "+app+".", http.StatusNotFound)
	return model.Overview{}, model.AppView{}, "", false, false
}

func (h *Handler) resolveServer(w http.ResponseWriter, r *http.Request, partial bool) (model.Overview, model.ServerView, string, bool, bool) {
	server := r.PathValue("server")
	if err := protocol.CheckName(server); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return model.Overview{}, model.ServerView{}, "", false, false
	}
	force := r.URL.Query().Get("refresh") == "1"
	tab := ui.NormalizeServerSubTab(r.URL.Query().Get("tab"))
	overview := h.status.Overview(r.Context(), false, force)
	srvView, ok := findServerView(overview, server)
	if ok {
		return overview, *srvView, tab, force, true
	}
	if overview.Error != "" {
		http.Error(w, overview.Error, http.StatusServiceUnavailable)
		return model.Overview{}, model.ServerView{}, "", false, false
	}
	if !partial {
		http.Redirect(w, r, "/servers", http.StatusSeeOther)
		return model.Overview{}, model.ServerView{}, "", false, false
	}
	http.Error(w, "Server "+server+" was not found.", http.StatusNotFound)
	return model.Overview{}, model.ServerView{}, "", false, false
}

func (h *Handler) Apps(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	tab := ui.NormalizeAppSubTab(r.URL.Query().Get("tab"))
	overview := h.status.Overview(r.Context(), false, force)
	server := r.URL.Query().Get("server")
	app := r.URL.Query().Get("app")
	selectedApp, _ := findAppView(overview, server, app)
	if selectedApp == nil && len(overview.Apps) > 0 {
		selectedApp = &overview.Apps[0]
	}
	var pane ui.AppPaneProps
	if selectedApp != nil {
		server, app = selectedApp.Server, selectedApp.Name
		pane = h.buildAppPaneProps(r.Context(), *selectedApp, tab, force, true)
	} else if server == "" && len(overview.Servers) > 0 {
		server = overview.Servers[0].Name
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
	selectedServer, _ := findServerView(overview, server)
	if selectedServer == nil && len(overview.Servers) > 0 {
		selectedServer = &overview.Servers[0]
	}
	var pane ui.ServerPaneProps
	if selectedServer != nil {
		server = selectedServer.Name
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
	_, appView, tab, force, ok := h.resolveApp(w, r, true)
	if !ok {
		return
	}
	pane := h.buildAppPaneProps(r.Context(), appView, tab, force, false)
	if r.URL.Query().Get("body") == "1" {
		render(w, r, ui.AppSubTabBody(pane))
		return
	}
	render(w, r, ui.AppDetailPane(pane))
}

func (h *Handler) ServerDetailPartial(w http.ResponseWriter, r *http.Request) {
	_, srvView, tab, force, ok := h.resolveServer(w, r, true)
	if !ok {
		return
	}
	pane := h.buildServerPaneProps(r.Context(), srvView, tab, force, false)
	if r.URL.Query().Get("body") == "1" {
		render(w, r, ui.ServerSubTabBody(pane))
		return
	}
	render(w, r, ui.ServerDetailPane(pane))
}

func (h *Handler) ServerDetail(w http.ResponseWriter, r *http.Request) {
	overview, srvView, tab, force, ok := h.resolveServer(w, r, false)
	if !ok {
		return
	}
	render(w, r, ui.ServerDetailPage(ui.ServerPageProps{
		PageProps: ui.PageProps{
			Tab:       "Servers",
			CSRF:      h.csrf,
			Server:    srvView.Name,
			ActiveRun: overview.ActiveRun,
			Overview:  overview,
		},
		Pane: h.buildServerPaneProps(r.Context(), srvView, tab, force, true),
	}))
}

func (h *Handler) AppDetail(w http.ResponseWriter, r *http.Request) {
	overview, appView, tab, force, ok := h.resolveApp(w, r, false)
	if !ok {
		return
	}
	render(w, r, ui.AppDetailPage(ui.AppPageProps{
		PageProps: ui.PageProps{
			Tab:       "Apps",
			CSRF:      h.csrf,
			Server:    appView.Server,
			App:       appView.Name,
			ActiveRun: overview.ActiveRun,
			Overview:  overview,
		},
		Pane: h.buildAppPaneProps(r.Context(), appView, tab, force, true),
	}))
}

func selectBackupIndex(backups []model.BackupView, selServer, selApp, selDB string) (int, string, string, string) {
	selected := 0
	for i, b := range backups {
		if b.Server == selServer && b.App == selApp && b.Database == selDB {
			selected = i
			break
		}
	}
	if len(backups) == 0 {
		return 0, "", "", selDB
	}
	b := backups[selected]
	return selected, b.Server, b.App, b.Database
}

func (h *Handler) Backups(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	selServer := r.URL.Query().Get("server")
	selApp := r.URL.Query().Get("app")
	selDB := r.URL.Query().Get("db")
	props := ui.BackupsPageProps{
		PageProps: ui.PageProps{
			Tab:       "Backups",
			CSRF:      h.csrf,
			Server:    selServer,
			App:       selApp,
			ActiveRun: h.runner.ActiveChange(),
		},
		RefreshURL: "/partials/backups" + partialQuery("server", selServer, "app", selApp, "db", selDB),
	}
	if !force {
		if overview, ok := h.status.CachedOverview(true); ok {
			selected, server, app, db := selectBackupIndex(overview.Backups, selServer, selApp, selDB)
			props.Server = server
			props.App = app
			props.ActiveRun = overview.ActiveRun
			props.Overview = overview
			props.Selected = selected
			props.RefreshURL = "/partials/backups" + partialQuery("server", server, "app", app, "db", db)
			render(w, r, ui.BackupsPage(props))
			return
		}
	}
	props.Loading = true
	props.LazyURL = "/partials/backups" + partialQuery("server", selServer, "app", selApp, "db", selDB, "refresh", refreshParam(force))
	render(w, r, ui.BackupsPage(props))
}

func (h *Handler) BackupsPartial(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	overview := h.status.Overview(r.Context(), true, force)
	selected, _, _, _ := selectBackupIndex(overview.Backups, r.URL.Query().Get("server"), r.URL.Query().Get("app"), r.URL.Query().Get("db"))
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
	view := ui.NormalizeCloudView(r.URL.Query().Get("view"))
	props := ui.CloudPageProps{
		PageProps: ui.PageProps{
			Tab:       "Cloud",
			CSRF:      h.csrf,
			Server:    selected,
			ActiveRun: h.runner.ActiveChange(),
		},
		Selected:   selected,
		View:       view,
		RefreshURL: "/partials/cloud" + partialQuery("server", selected, "view", view),
	}
	if !force {
		if cloud, ok := h.status.CachedCloud(); ok {
			props.Cloud = cloud
			render(w, r, ui.CloudPage(props))
			return
		}
	}
	props.Loading = true
	props.LazyURL = "/partials/cloud" + partialQuery("server", selected, "view", view, "refresh", refreshParam(force))
	render(w, r, ui.CloudPage(props))
}

func (h *Handler) CloudPartial(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	cloud := h.status.Cloud(r.Context(), force)
	selected := r.URL.Query().Get("server")
	view := ui.NormalizeCloudView(r.URL.Query().Get("view"))
	render(w, r, ui.CloudContent(cloud, selected, view))
}

func (h *Handler) CatalogLogo(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := protocol.CheckName(slug); err != nil {
		http.NotFound(w, r)
		return
	}
	if data, err := fs.ReadFile(catalog.Files, slug+"/logo.svg"); err == nil {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_, _ = w.Write(data)
		return
	}
	if _, ok := catalog.Compose(slug); !ok {
		http.NotFound(w, r)
		return
	}
	letter := html.EscapeString(strings.ToUpper(slug[:1]))
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="0" fill="#1c1b18"/><text x="16" y="21" text-anchor="middle" font-family="system-ui,sans-serif" font-size="15" font-weight="600" fill="#fbfaf6">%s</text></svg>`, letter)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write([]byte(svg))
}

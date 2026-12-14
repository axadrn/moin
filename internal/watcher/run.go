package watcher

import (
	"bytes"
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/a-h/templ"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/report"
	"github.com/axadrn/moin/internal/ui/components"
)

// This file is `moin watcher run`: one Watcher, its config file, its
// database, and a small site: reports in, the pages out.

const (
	// checkEvery is how often the watcher looks for silent servers.
	checkEvery = 5 * time.Second
	// visitEvery is how often it visits every domain.
	visitEvery = time.Minute
	// visitsAtOnce is how many visits run at the same time.
	visitsAtOnce = 64
	// askLatestEvery is how often it asks GitHub for the newest release.
	askLatestEvery = time.Hour
	// reportLimit is the largest report it reads.
	reportLimit = 1 << 20
)

// DefaultDir is where the watcher keeps what it knows.
const DefaultDir = "/var/lib/" + build.Name + "/watcher"

// site is a watcher with its config, served on its own.
type site struct {
	// mu guards config.Servers: a rename changes it.
	mu      sync.Mutex
	config  Config
	watcher *Watcher
	visitor *Visitor
	db      *sql.DB
	// key signs the sign-in cookie. It is made from the password.
	key []byte
	// configPath is where the config is, for the sign-in to say.
	configPath string
}

// openDB opens watcher.db at path and creates its tables.
func openDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	if err := MakeTables(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// newSite opens watcher.db in dir and loads what the watcher knew.
func newSite(config Config, dir string, now time.Time) (*site, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// Old state.json held alert channels in clear text; remove it on start.
	if err := os.Remove(filepath.Join(dir, "state.json")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	db, err := openDB(filepath.Join(dir, "watcher.db"))
	if err != nil {
		return nil, err
	}
	servers := slices.Sorted(maps.Keys(config.Servers))
	w, err := newAt(servers, config.Alerts, db, "", now)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &site{config: config, watcher: w, visitor: NewVisitor(visitsAtOnce), db: db, key: signKey(config.Password)}, nil
}

// Run serves reports and the pages on listen, and alerts, until ctx ends.
func Run(ctx context.Context, listen, configPath, dir string) error {
	config, err := LoadConfig(configPath)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("no config at %s yet. Make one with `%s watcher token --server <server> --url https://watcher.example.com`", configPath, build.Name)
	}
	if err != nil {
		return err
	}
	s, err := newSite(config, dir, time.Now())
	if err != nil {
		return err
	}
	defer s.db.Close()
	s.configPath = configPath
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler:           s.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	loopCtx, stopLoop := context.WithCancel(ctx)
	loopDone := make(chan struct{})
	go func() {
		defer close(loopDone)
		s.loop(loopCtx)
	}()
	defer func() {
		stopLoop()
		<-loopDone
	}()
	go s.askLatest(loopCtx)
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	slog.Info("watcher listens", "address", listener.Addr().String(), "servers", len(config.Servers), "alerts", len(config.Alerts))
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// routes are reports in, and the pages out. Every page asks to sign in
// first. Only the sign-in itself and the look of the pages do not. No
// browser can post here from another site.
func (s *site) routes() http.Handler {
	pages := http.NewServeMux()
	pages.HandleFunc("GET /{$}", s.overview)
	pages.HandleFunc("GET /servers/{name}", s.server)
	pages.HandleFunc("GET /alerts", s.alerts)
	look := components.AssetURL("/assets/components/")
	files := http.StripPrefix(look, http.FileServerFS(components.Files))
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+report.Path, s.receive)
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("POST /logout", s.logout)
	mux.HandleFunc("GET "+look, func(rw http.ResponseWriter, r *http.Request) {
		// A release has its own path, so a browser keeps its files for good.
		if build.IsRelease(build.Version) {
			rw.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(rw, r)
	})
	mux.Handle("/", s.locked(pages))
	return http.NewCrossOriginProtection().Handler(mux)
}

// locked lets through only a browser that signed in, and sends any other
// to the sign-in. A page behind it loads itself again every minute, as
// the pages of moin cloud do.
func (s *site) locked(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if !s.signedIn(r) {
			http.Redirect(rw, r, "/login", http.StatusSeeOther)
			return
		}
		rw.Header().Set("Refresh", "60")
		next.ServeHTTP(rw, r)
	})
}

// overview is /: what needs you, the servers, the alerts, the restores.
func (s *site) overview(rw http.ResponseWriter, r *http.Request) {
	show(rw, r, siteOverview(OverviewProps{View: s.watcher.View()}))
}

// server is /servers/{name}: one server.
func (s *site) server(rw http.ResponseWriter, r *http.Request) {
	page, ok := s.watcher.View().ServerPage(r.PathValue("name"))
	if !ok {
		http.NotFound(rw, r)
		return
	}
	show(rw, r, siteServer(page))
}

// alerts is /alerts: every outage and restore check.
func (s *site) alerts(rw http.ResponseWriter, r *http.Request) {
	show(rw, r, siteAlerts(s.watcher.View()))
}

// show writes a page. Nothing may frame it, and it loads nothing from
// anywhere else.
func show(rw http.ResponseWriter, r *http.Request, page templ.Component) {
	var body bytes.Buffer
	if err := page.Render(r.Context(), &body); err != nil {
		http.Error(rw, err.Error(), http.StatusInternalServerError)
		return
	}
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	rw.Header().Set("Cache-Control", "no-store")
	rw.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self' 'unsafe-inline'; font-src 'self'; img-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
	_, _ = body.WriteTo(rw)
}

// receive takes a report. The token names the server; an unknown token
// gets 401. The answer is a status code and nothing a daemon could act on.
func (s *site) receive(rw http.ResponseWriter, r *http.Request) {
	token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	name, ok := s.serverOf(token)
	if !bearer || !ok {
		http.Error(rw, "unknown token", http.StatusUnauthorized)
		return
	}
	var got report.Report
	if err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, reportLimit)).Decode(&got); err != nil {
		http.Error(rw, "not a report", http.StatusBadRequest)
		return
	}
	// The token says which server this is. Its name is what it says.
	if got.Server != name {
		if err := s.rename(token, got.Server); err != nil {
			http.Error(rw, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if err := s.watcher.Receive(got.Server, got); err != nil {
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	rw.WriteHeader(http.StatusNoContent)
}

// rename follows the server of token, which reports with a new name
// after `moin servers rename`: its line in the config takes the name,
// and the watcher moves all it knows of it there. A name another server
// has here is refused.
func (s *site) rename(token, name string) error {
	if err := CheckName(name); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Looked up again: another report of it may have renamed it meanwhile.
	old, ok := s.nameOf(token)
	switch {
	case !ok:
		return errors.New("unknown token")
	case old == name:
		return nil
	}
	if _, taken := s.config.Servers[name]; taken {
		return fmt.Errorf("this token is for server %s, and %s is another server here", old, name)
	}
	if err := renameInConfig(s.configPath, old, name); err != nil {
		slog.Error("follow a renamed server", "server", old, "name", name, "error", err)
		return fmt.Errorf("this watcher cannot write the new name %s into its config", name)
	}
	delete(s.config.Servers, old)
	s.config.Servers[name] = token
	s.watcher.Rename(old, name)
	slog.Info("a server has a new name", "server", old, "name", name)
	return nil
}

// serverOf is the server whose token a report carries.
func (s *site) serverOf(token string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nameOf(token)
}

// nameOf is the server of token, with s.mu held. Every token is
// compared, in constant time.
func (s *site) nameOf(token string) (string, bool) {
	if token == "" {
		return "", false
	}
	found := ""
	for name, want := range s.config.Servers {
		if subtle.ConstantTimeCompare([]byte(token), []byte(want)) == 1 {
			found = name
		}
	}
	return found, found != ""
}

// loop looks for silent servers every few seconds and visits every
// domain every minute, until ctx ends. After each round it saves.
func (s *site) loop(ctx context.Context) {
	checks := time.NewTicker(checkEvery)
	visits := time.NewTicker(visitEvery)
	defer checks.Stop()
	defer visits.Stop()
	for {
		select {
		case <-ctx.Done():
			s.save()
			return
		case <-checks.C:
			s.watcher.Tick(ctx)
		case <-visits.C:
			s.watcher.Visit(ctx, s.visitor)
			s.watcher.Tick(ctx)
		}
		s.save()
	}
}

// askLatest asks GitHub for the newest release now and then once an
// hour, in the background, so the pages mark a server that runs an older
// moin as outdated. A page view never asks. MOIN_NO_UPDATE_CHECK=1 turns
// it off.
func (s *site) askLatest(ctx context.Context) {
	if build.Getenv("NO_UPDATE_CHECK") != "" {
		return
	}
	for {
		asking, cancel := context.WithTimeout(ctx, 10*time.Second)
		if latest, err := build.AskLatest(asking); err == nil {
			s.watcher.SetLatest(latest)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-time.After(askLatestEvery):
		}
	}
}

// save writes the watcher's state to watcher.db when it changed.
func (s *site) save() {
	if err := s.watcher.Save(); err != nil {
		slog.Error("save state", "error", err)
	}
}

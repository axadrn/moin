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

const (
	checkEvery     = 5 * time.Second
	visitEvery     = time.Minute
	visitsAtOnce   = 64
	askLatestEvery = time.Hour
	reportLimit    = 1 << 20
)

const DefaultDir = "/var/lib/" + build.Name + "/watcher"

type site struct {
	mu         sync.Mutex
	config     Config
	watcher    *Watcher
	visitor    *Visitor
	db         *sql.DB
	key        []byte
	configPath string
}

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

func newSite(config Config, dir string, now time.Time) (*site, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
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
		if build.IsRelease(build.Version) {
			rw.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(rw, r)
	})
	mux.Handle("/", s.locked(pages))
	return http.NewCrossOriginProtection().Handler(mux)
}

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

func (s *site) overview(rw http.ResponseWriter, r *http.Request) {
	show(rw, r, siteOverview(OverviewProps{View: s.watcher.View()}))
}

func (s *site) server(rw http.ResponseWriter, r *http.Request) {
	page, ok := s.watcher.View().ServerPage(r.PathValue("name"))
	if !ok {
		http.NotFound(rw, r)
		return
	}
	show(rw, r, siteServer(page))
}

func (s *site) alerts(rw http.ResponseWriter, r *http.Request) {
	show(rw, r, siteAlerts(s.watcher.View()))
}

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

func (s *site) rename(token, name string) error {
	if err := CheckName(name); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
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

func (s *site) serverOf(token string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nameOf(token)
}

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

func (s *site) save() {
	if err := s.watcher.Save(); err != nil {
		slog.Error("save state", "error", err)
	}
}

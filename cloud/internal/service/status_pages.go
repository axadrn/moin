package service

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/protocol"
)

const (
	maxStatusPages       = 20
	maxStatusPageDomains = 50
	maxStatusPageTitle   = 100
	publicIncidentsShown = 20
)

var (
	ErrSlugTaken         = errors.New("that status page slug is already taken")
	ErrInvalidStatusPage = errors.New("invalid status page")
)

var reservedSlugs = map[string]bool{
	"api":      true,
	"assets":   true,
	"auth":     true,
	"billing":  true,
	"cli":      true,
	"cloud":    true,
	"docs":     true,
	"done":     true,
	"favicon":  true,
	"hb":       true,
	"health":   true,
	"healthz":  true,
	"help":     true,
	"login":    true,
	"logout":   true,
	"metrics":  true,
	"robots":   true,
	"s":        true,
	"sitemap":  true,
	"static":   true,
	"status":   true,
	"webhooks": true,
	"www":      true,
}

type StatusPagePatch struct {
	Title   *string
	Domains *[]string
	Enabled *bool
}

func validateStatusPageSlug(slug string) error {
	if err := protocol.CheckName(slug); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidStatusPage, err)
	}
	if slug == build.Name || reservedSlugs[slug] {
		return fmt.Errorf("%w: slug %q is reserved", ErrInvalidStatusPage, slug)
	}
	return nil
}

func validateStatusPage(slug, title string, domains []string) (string, []string, error) {
	if err := validateStatusPageSlug(slug); err != nil {
		return "", nil, err
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = slug
	}
	if len(title) > maxStatusPageTitle || !utf8.ValidString(title) || strings.ContainsFunc(title, unicode.IsControl) {
		return "", nil, fmt.Errorf("%w: title must be plain text up to %d characters", ErrInvalidStatusPage, maxStatusPageTitle)
	}
	clean := make([]string, 0, len(domains))
	for _, raw := range domains {
		d := strings.ToLower(strings.TrimSpace(raw))
		if d == "" {
			continue
		}
		if !protocol.ValidDomain(d) {
			return "", nil, fmt.Errorf("%w: %q is not a plain domain name", ErrInvalidStatusPage, raw)
		}
		if !slices.Contains(clean, d) {
			clean = append(clean, d)
		}
	}
	if len(clean) > maxStatusPageDomains {
		return "", nil, fmt.Errorf("%w: at most %d domains per status page", ErrInvalidStatusPage, maxStatusPageDomains)
	}
	return title, clean, nil
}

func (s *Store) ListStatusPages(workspaceID string) ([]model.StatusPage, error) {
	rows, err := s.db.Query(
		`SELECT id, workspace_id, slug, title, domains, enabled, created FROM status_pages WHERE workspace_id = ? ORDER BY slug`,
		workspaceID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pages := []model.StatusPage{}
	for rows.Next() {
		page, err := scanStatusPage(rows)
		if err != nil {
			return nil, err
		}
		pages = append(pages, page)
	}
	return pages, rows.Err()
}

func (s *Store) StatusPageBySlug(slug string) (model.StatusPage, error) {
	page, err := scanStatusPage(s.db.QueryRow(
		`SELECT id, workspace_id, slug, title, domains, enabled, created FROM status_pages WHERE slug = ?`,
		slug,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return model.StatusPage{}, ErrNotFound
	}
	return page, err
}

func (s *Store) PatchStatusPage(workspaceID, slug string, patch StatusPagePatch) (model.StatusPage, error) {
	if err := validateStatusPageSlug(slug); err != nil {
		return model.StatusPage{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return model.StatusPage{}, err
	}
	defer tx.Rollback()

	existing, err := scanStatusPage(tx.QueryRow(
		`SELECT id, workspace_id, slug, title, domains, enabled, created FROM status_pages WHERE slug = ?`,
		slug,
	))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return model.StatusPage{}, err
	}
	found := err == nil
	if found && existing.WorkspaceID != workspaceID {
		return model.StatusPage{}, ErrSlugTaken
	}

	title, domains, enabled := slug, []string{}, true
	if found {
		title, domains, enabled = existing.Title, existing.Domains, existing.Enabled
	}
	if patch.Title != nil {
		title = *patch.Title
	}
	if patch.Domains != nil {
		domains = *patch.Domains
	}
	if patch.Enabled != nil {
		enabled = *patch.Enabled
	}

	title, domains, err = validateStatusPage(slug, title, domains)
	if err != nil {
		return model.StatusPage{}, err
	}
	rawDomains, err := json.Marshal(domains)
	if err != nil {
		return model.StatusPage{}, err
	}

	if found {
		if _, err := tx.Exec(
			`UPDATE status_pages SET title = ?, domains = ?, enabled = ? WHERE id = ?`,
			title, string(rawDomains), toInt(enabled), existing.ID,
		); err != nil {
			return model.StatusPage{}, err
		}
		if err := tx.Commit(); err != nil {
			return model.StatusPage{}, err
		}
		return model.StatusPage{
			ID:          existing.ID,
			WorkspaceID: workspaceID,
			Slug:        slug,
			Title:       title,
			Domains:     domains,
			Enabled:     enabled,
			Created:     existing.Created,
		}, nil
	}

	var count int
	if err := tx.QueryRow(`SELECT count(*) FROM status_pages WHERE workspace_id = ?`, workspaceID).Scan(&count); err != nil {
		return model.StatusPage{}, err
	}
	if count >= maxStatusPages {
		return model.StatusPage{}, fmt.Errorf("%w: at most %d status pages per workspace", ErrInvalidStatusPage, maxStatusPages)
	}
	now := time.Now().UTC().Truncate(time.Second)
	id := newToken()
	if _, err := tx.Exec(
		`INSERT INTO status_pages (id, workspace_id, slug, title, domains, enabled, created) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, workspaceID, slug, title, string(rawDomains), toInt(enabled), now.Unix(),
	); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return model.StatusPage{}, ErrSlugTaken
		}
		return model.StatusPage{}, err
	}
	if err := tx.Commit(); err != nil {
		return model.StatusPage{}, err
	}
	return model.StatusPage{
		ID:          id,
		WorkspaceID: workspaceID,
		Slug:        slug,
		Title:       title,
		Domains:     domains,
		Enabled:     enabled,
		Created:     now,
	}, nil
}

func (s *Store) DeleteStatusPage(workspaceID, slug string) error {
	result, err := s.db.Exec(`DELETE FROM status_pages WHERE workspace_id = ? AND slug = ?`, workspaceID, slug)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrNotFound
	}
	return nil
}

func scanStatusPage(row interface{ Scan(...any) error }) (model.StatusPage, error) {
	var page model.StatusPage
	var rawDomains string
	var enabled int
	var created int64
	if err := row.Scan(&page.ID, &page.WorkspaceID, &page.Slug, &page.Title, &rawDomains, &enabled, &created); err != nil {
		return model.StatusPage{}, err
	}
	page.Domains = []string{}
	if rawDomains != "" {
		if err := json.Unmarshal([]byte(rawDomains), &page.Domains); err != nil {
			return model.StatusPage{}, err
		}
	}
	page.Enabled = enabled != 0
	page.Created = unix(created)
	return page, nil
}

func (w *WorkspaceCloud) PublicStatus(page model.StatusPage, now time.Time) model.PublicStatusView {
	w.mu.Lock()
	defer w.mu.Unlock()

	view := model.PublicStatusView{
		Slug:      page.Slug,
		Title:     page.Title,
		Domains:   make([]model.PublicDomainView, 0, len(page.Domains)),
		Incidents: w.publicIncidents(page.Domains, now),
	}
	var latest time.Time
	checkedCount := 0
	for _, name := range page.Domains {
		item, visited := w.publicDomainView(name, now)
		if !item.Unknown {
			checkedCount++
		}
		if !item.Unknown && !item.OK {
			view.AnyDown = true
		}
		if visited.After(latest) {
			latest = visited
		}
		view.Domains = append(view.Domains, item)
	}
	view.AllOK = !view.AnyDown && checkedCount > 0
	if !latest.IsZero() {
		view.UpdatedAt = latest
		view.Updated = human.Ago(latest, now)
	}
	return view
}

func (w *WorkspaceCloud) publicDomainView(name string, now time.Time) (model.PublicDomainView, time.Time) {
	d := w.state.Domains[name]
	if d == nil || d.Visited.IsZero() {
		srv := ""
		if d != nil {
			srv = d.Server
		}
		return model.PublicDomainView{
			Name:    name,
			State:   "not checked yet",
			Unknown: true,
			Uptime:  computeUptime(w.state.Outages, srv, name, now),
		}, time.Time{}
	}
	visited := d.Visited.UTC()
	item := model.PublicDomainView{
		Name:       name,
		State:      "up",
		OK:         true,
		CheckedAt:  visited,
		Checked:    human.Ago(d.Visited, now),
		StatusCode: d.StatusCode,
		Uptime:     computeUptime(w.state.Outages, d.Server, name, now),
	}
	srv := w.state.Servers[d.Server]
	if d.Down || (srv != nil && srv.Silent) {
		item.State = "down"
		item.OK = false
	}
	return item, visited
}

func (w *WorkspaceCloud) publicIncidents(domains []string, now time.Time) []model.PublicIncidentView {
	cutoff := now.Add(-outageRetention)
	incidents := []model.PublicIncidentView{}
	for _, o := range slices.Backward(w.state.Outages) {
		if o.Domain == "" || !slices.Contains(domains, o.Domain) {
			continue
		}
		if !o.Ended.IsZero() && o.Ended.Before(cutoff) {
			continue
		}
		inc := model.PublicIncidentView{
			Domain:  o.Domain,
			Reason:  publicIncidentReason(o.Code, o.Reason),
			From:    human.Date(o.Started),
			Started: o.Started,
			Ended:   o.Ended,
			Open:    o.Ended.IsZero(),
		}
		if inc.Open {
			inc.Lasted = human.Duration(now.Sub(o.Started)) + " so far"
		} else {
			inc.Lasted = human.Duration(o.Ended.Sub(o.Started))
		}
		incidents = append(incidents, inc)
		if len(incidents) >= publicIncidentsShown {
			break
		}
	}
	return incidents
}

func publicIncidentReason(code, reason string) string {
	low := strings.ToLower(reason)
	switch {
	case code == "status" || strings.HasPrefix(low, "http 5"):
		return "HTTP 5xx"
	case code == "tls" || strings.Contains(low, "tls") || strings.Contains(low, "x509") || strings.Contains(low, "certificate"):
		return "TLS error"
	case code == "timeout" || strings.Contains(low, "timeout") || strings.Contains(low, "deadline exceeded"):
		return "timeout"
	case code == "dns" || strings.Contains(low, "no such host") || strings.Contains(low, "lookup ") || strings.Contains(low, "dns"):
		return "DNS error"
	case code == "silent" || strings.Contains(low, "stopped reporting") || strings.Contains(low, "server unreachable"):
		return "server unreachable"
	default:
		return "unreachable"
	}
}

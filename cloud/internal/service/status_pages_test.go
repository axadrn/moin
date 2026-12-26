package service

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/report"
)

func TestStatusPageCRUDAndLimits(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	space1, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	space2, err := store.SignIn("bob@example.com")
	if err != nil {
		t.Fatal(err)
	}

	for _, badSlug := range []string{"", "API", "a b", "api", "login", "healthz", "s", "hb", build.Name} {
		_, err := store.PatchStatusPage(space1.ID, badSlug, StatusPagePatch{Title: new("Test"), Domains: new([]string{"app.example.com"}), Enabled: new(true)})
		if !errors.Is(err, ErrInvalidStatusPage) {
			t.Errorf("slug %q: err = %v, want ErrInvalidStatusPage", badSlug, err)
		}
	}
	for _, badDomain := range []string{"127.0.0.1", "https://example.com", "localhost", "a/b"} {
		_, err := store.PatchStatusPage(space1.ID, "acme", StatusPagePatch{Title: new("Acme"), Domains: new([]string{badDomain}), Enabled: new(true)})
		if !errors.Is(err, ErrInvalidStatusPage) {
			t.Errorf("domain %q: err = %v, want ErrInvalidStatusPage", badDomain, err)
		}
	}

	saved, err := store.PatchStatusPage(space1.ID, "acme", StatusPagePatch{
		Title:   new("Acme Status"),
		Domains: new([]string{"APP.Example.com", "api.example.com", "app.example.com"}),
		Enabled: new(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Slug != "acme" || saved.Title != "Acme Status" || len(saved.Domains) != 2 || saved.Domains[0] != "app.example.com" || !saved.Enabled {
		t.Fatalf("saved = %+v", saved)
	}

	if _, err := store.PatchStatusPage(space2.ID, "acme", StatusPagePatch{Title: new("Hijack"), Domains: new([]string{"evil.example.com"}), Enabled: new(true)}); !errors.Is(err, ErrSlugTaken) {
		t.Errorf("other workspace same slug: err = %v, want ErrSlugTaken", err)
	}

	updated, err := store.PatchStatusPage(space1.ID, "acme", StatusPagePatch{
		Title:   new("Acme Updated"),
		Domains: new([]string{"api.example.com"}),
		Enabled: new(false),
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.ID != saved.ID || updated.Title != "Acme Updated" || len(updated.Domains) != 1 || updated.Enabled {
		t.Fatalf("updated = %+v", updated)
	}

	list, err := store.ListStatusPages(space1.ID)
	if err != nil || len(list) != 1 || list[0].Slug != "acme" {
		t.Fatalf("list = %+v, err = %v", list, err)
	}

	tooManyDomains := make([]string, maxStatusPageDomains+1)
	for i := range tooManyDomains {
		tooManyDomains[i] = fmt.Sprintf("d%d.example.com", i)
	}
	if _, err := store.PatchStatusPage(space1.ID, "acme", StatusPagePatch{Title: new("Many"), Domains: &tooManyDomains, Enabled: new(true)}); !errors.Is(err, ErrInvalidStatusPage) {
		t.Errorf("too many domains: err = %v, want ErrInvalidStatusPage", err)
	}

	for i := 1; i < maxStatusPages; i++ {
		if _, err := store.PatchStatusPage(space1.ID, fmt.Sprintf("page-%d", i), StatusPagePatch{Title: new("Page"), Enabled: new(true)}); err != nil {
			t.Fatalf("page %d: %v", i, err)
		}
	}
	if _, err := store.PatchStatusPage(space1.ID, "page-overflow", StatusPagePatch{Title: new("Overflow"), Enabled: new(true)}); !errors.Is(err, ErrInvalidStatusPage) {
		t.Errorf("too many pages: err = %v, want ErrInvalidStatusPage", err)
	}

	if err := store.DeleteStatusPage(space2.ID, "acme"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete by wrong workspace: err = %v, want ErrNotFound", err)
	}
	if err := store.DeleteStatusPage(space1.ID, "acme"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.StatusPageBySlug("acme"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted page lookup: err = %v, want ErrNotFound", err)
	}
}

func TestStatusPagePartialUpdatePreservesUnsetFields(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}

	title := "Acme Status"
	domains := []string{"app.example.com", "api.example.com"}
	created, err := store.PatchStatusPage(space.ID, "acme", StatusPagePatch{
		Title:   &title,
		Domains: &domains,
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Title != "Acme Status" || len(created.Domains) != 2 || !created.Enabled {
		t.Fatalf("created = %+v", created)
	}

	disabled := false
	turnedOff, err := store.PatchStatusPage(space.ID, "acme", StatusPagePatch{
		Enabled: &disabled,
	})
	if err != nil {
		t.Fatal(err)
	}
	if turnedOff.ID != created.ID || turnedOff.Title != "Acme Status" || len(turnedOff.Domains) != 2 || turnedOff.Domains[0] != "app.example.com" || turnedOff.Domains[1] != "api.example.com" || turnedOff.Enabled {
		t.Fatalf("turnedOff = %+v, want preserved title and domains with enabled=false", turnedOff)
	}

	newTitle := "Acme Live"
	renamed, err := store.PatchStatusPage(space.ID, "acme", StatusPagePatch{
		Title: &newTitle,
	})
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Title != "Acme Live" || len(renamed.Domains) != 2 || renamed.Enabled {
		t.Fatalf("renamed = %+v, want updated title with preserved domains and enabled=false", renamed)
	}

	emptyDomains := []string{}
	cleared, err := store.PatchStatusPage(space.ID, "acme", StatusPagePatch{
		Domains: &emptyDomains,
	})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.Title != "Acme Live" || len(cleared.Domains) != 0 || cleared.Enabled {
		t.Fatalf("cleared = %+v, want cleared domains with preserved title and enabled=false", cleared)
	}

	minimal, err := store.PatchStatusPage(space.ID, "defaults", StatusPagePatch{})
	if err != nil {
		t.Fatal(err)
	}
	if minimal.Title != "defaults" || len(minimal.Domains) != 0 || !minimal.Enabled {
		t.Fatalf("minimal = %+v, want slug title, empty domains, enabled=true", minimal)
	}
}

func TestPublicStatusPrivacyIsolation(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	cloud := NewCloud(store, NewCounts(database), &outbox{})
	space, err := store.SignIn("secret-owner@example.com")
	if err != nil {
		t.Fatal(err)
	}
	token, err := store.ConnectServer(space.ID, "secret-eu-box")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	err = cloud.Receive(token, report.Report{
		Server:       "secret-eu-box",
		Version:      "v1.0.0",
		EverySeconds: 60,
		Apps: []report.App{
			{Name: "secret-billing-app", Deploy: 2, Running: true, Domains: []string{"public.example.com", "private-admin.example.com"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	w, err := cloud.of(space.ID)
	if err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	w.state.Domains["public.example.com"].visited("", "", http.StatusOK, now)
	w.state.Domains["private-admin.example.com"].visited("status", "HTTP 500", http.StatusInternalServerError, now)
	w.state.addOutage(outage{
		Server: "secret-eu-box", App: "secret-billing-app", Domain: "private-admin.example.com",
		Started: now.Add(-20 * time.Minute), Ended: now.Add(-10 * time.Minute), Code: "status", Reason: "HTTP 500",
	}, now)
	w.state.addOutage(outage{
		Server:  "secret-eu-box",
		Started: now.Add(-2 * time.Hour),
		Ended:   now.Add(-1 * time.Hour),
	}, now)
	w.state.addOutage(outage{
		Server: "secret-eu-box", App: "secret-billing-app", Domain: "public.example.com",
		Started: now.Add(-30 * time.Minute), Ended: now.Add(-25 * time.Minute), Code: "status", Reason: "HTTP 502 for public.example.com",
	}, now)
	w.mu.Unlock()

	if _, err := store.PatchStatusPage(space.ID, "acme", StatusPagePatch{
		Title:   new("Acme"),
		Domains: new([]string{"public.example.com"}),
		Enabled: new(true),
	}); err != nil {
		t.Fatal(err)
	}

	view, err := cloud.PublicStatus("acme")
	if err != nil {
		t.Fatal(err)
	}
	if !view.AllOK || view.AnyDown || len(view.Domains) != 1 || view.Domains[0].Name != "public.example.com" || !view.Domains[0].OK {
		t.Fatalf("view = %+v", view)
	}
	if len(view.Incidents) != 1 || view.Incidents[0].Domain != "public.example.com" {
		t.Fatalf("incidents = %+v, want only public.example.com", view.Incidents)
	}
	dump := fmt.Sprintf("%+v", view)
	for _, secret := range []string{"secret-eu-box", "secret-billing-app", "private-admin.example.com", "secret-owner@example.com"} {
		if strings.Contains(dump, secret) {
			t.Errorf("public status view leaked %q: %s", secret, dump)
		}
	}

	if _, err := store.PatchStatusPage(space.ID, "acme", StatusPagePatch{
		Title:   new("Acme"),
		Domains: new([]string{"public.example.com"}),
		Enabled: new(false),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := cloud.PublicStatus("acme"); !errors.Is(err, ErrNotFound) {
		t.Errorf("disabled page: err = %v, want ErrNotFound", err)
	}
}

func TestPublicStatusIncidentReasonsDoNotLeakErrors(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	cloud := NewCloud(store, NewCounts(database), &outbox{})
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	token, err := store.ConnectServer(space.ID, "prod")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if err := cloud.Receive(token, report.Report{
		Server:       "prod",
		Version:      "v1.0.0",
		EverySeconds: 60,
		Apps: []report.App{
			{Name: "web", Deploy: 1, Running: true, Domains: []string{"public.example.com"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	w, err := cloud.of(space.ID)
	if err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	w.state.Domains["public.example.com"].visited("", "", http.StatusOK, now)
	cases := []struct {
		code   string
		reason string
		want   string
	}{
		{"", "dial tcp 203.0.113.42:443: connect: connection refused", "unreachable"},
		{"", "tls: failed to verify certificate: x509: certificate is valid for admin.example.com, not public.example.com", "TLS error"},
		{"", "lookup public.example.com on 10.0.0.53:53: no such host", "DNS error"},
		{"", "dial tcp 203.0.113.42:443: i/o timeout", "timeout"},
		{"status", "HTTP 502", "HTTP 5xx"},
	}
	for i, tc := range cases {
		started := now.Add(-time.Duration(len(cases)-i) * 10 * time.Minute)
		w.state.addOutage(outage{
			Server:  "prod",
			App:     "web",
			Domain:  "public.example.com",
			Started: started,
			Ended:   started.Add(2 * time.Minute),
			Code:    tc.code,
			Reason:  tc.reason,
		}, now)
	}
	w.mu.Unlock()

	if _, err := store.PatchStatusPage(space.ID, "acme", StatusPagePatch{
		Title:   new("Acme"),
		Domains: new([]string{"public.example.com"}),
		Enabled: new(true),
	}); err != nil {
		t.Fatal(err)
	}

	view, err := cloud.PublicStatus("acme")
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Incidents) != len(cases) {
		t.Fatalf("incidents = %d, want %d", len(view.Incidents), len(cases))
	}
	for i, tc := range cases {
		got := view.Incidents[len(cases)-1-i].Reason
		if got != tc.want {
			t.Errorf("case %d (%q): reason = %q, want %q", i, tc.reason, got, tc.want)
		}
	}
	dump := fmt.Sprintf("%+v", view)
	for _, secret := range []string{"203.0.113.42", "admin.example.com", "10.0.0.53", "dial tcp", "x509"} {
		if strings.Contains(dump, secret) {
			t.Errorf("public status view leaked %q: %s", secret, dump)
		}
	}
}

func TestPublicStatusTenantIsolation(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	cloud := NewCloud(store, NewCounts(database), &outbox{})

	spaceA, err := store.SignIn("alice@alpha.example")
	if err != nil {
		t.Fatal(err)
	}
	spaceB, err := store.SignIn("bob@beta.example")
	if err != nil {
		t.Fatal(err)
	}
	tokenA, err := store.ConnectServer(spaceA.ID, "alpha-prod")
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	if err := cloud.Receive(tokenA, report.Report{
		Server:       "alpha-prod",
		Version:      "v1.0.0",
		EverySeconds: 60,
		Apps: []report.App{
			{Name: "alpha-app", Deploy: 1, Running: true, Domains: []string{"alpha.example.com"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	wA, err := cloud.of(spaceA.ID)
	if err != nil {
		t.Fatal(err)
	}
	wA.mu.Lock()
	for range inARow {
		wA.state.Domains["alpha.example.com"].visited("status", "HTTP 500", http.StatusInternalServerError, now)
	}
	wA.state.addOutage(outage{
		Server:  "alpha-prod",
		App:     "alpha-app",
		Domain:  "alpha.example.com",
		Started: now.Add(-6 * time.Hour),
		Ended:   now.Add(-1 * time.Hour),
		Code:    "status",
		Reason:  "HTTP 500",
	}, now)
	wA.mu.Unlock()

	if _, err := store.PatchStatusPage(spaceA.ID, "alpha", StatusPagePatch{
		Title:   new("Alpha Status"),
		Domains: new([]string{"alpha.example.com"}),
		Enabled: new(true),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PatchStatusPage(spaceB.ID, "beta", StatusPagePatch{
		Title:   new("Beta Status"),
		Domains: new([]string{"alpha.example.com"}),
		Enabled: new(true),
	}); err != nil {
		t.Fatal(err)
	}

	viewA, err := cloud.PublicStatus("alpha")
	if err != nil {
		t.Fatal(err)
	}
	if !viewA.AnyDown || len(viewA.Incidents) != 1 || viewA.Domains[0].Uptime.H24 >= 100 {
		t.Fatalf("workspace A positive control failed: %+v", viewA)
	}

	viewB, err := cloud.PublicStatus("beta")
	if err != nil {
		t.Fatal(err)
	}
	if viewB.AllOK || viewB.AnyDown || !viewB.UpdatedAt.IsZero() {
		t.Fatalf("workspace B status leaked state: %+v", viewB)
	}
	if len(viewB.Incidents) != 0 {
		t.Fatalf("workspace B status leaked incidents: %+v", viewB.Incidents)
	}
	if len(viewB.Domains) != 1 {
		t.Fatalf("workspace B domains = %+v, want 1", viewB.Domains)
	}
	got := viewB.Domains[0]
	if !got.Unknown || got.OK || got.State != "not checked yet" || got.StatusCode != 0 || !got.CheckedAt.IsZero() {
		t.Fatalf("workspace B domain leaked state: %+v", got)
	}
	if got.Uptime.H24 != 100 || got.Uptime.D7 != 100 || got.Uptime.D30 != 100 || got.Uptime.D90 != 100 {
		t.Fatalf("workspace B domain leaked uptime from workspace A: %+v", got.Uptime)
	}
	dump := fmt.Sprintf("%+v", viewB)
	for _, secret := range []string{"alpha-prod", "alpha-app", "alice@alpha.example", "HTTP 5xx"} {
		if strings.Contains(dump, secret) {
			t.Errorf("workspace B status view leaked %q: %s", secret, dump)
		}
	}
}

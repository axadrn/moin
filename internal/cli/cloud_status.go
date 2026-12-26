package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

func statusPageURL(slug string) string {
	return build.StatusPageURL(build.CloudURL(), slug)
}

func splitCSV(raw string) []string {
	list := []string{}
	for part := range strings.SplitSeq(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			list = append(list, trimmed)
		}
	}
	return list
}

func cloudStatusList(ctx context.Context, c *Call) error {
	if len(c.Args) > 0 {
		return c.wrong()
	}
	var pages []cloudStatusPage
	if _, err := cloudCall(ctx, c.Stdin, cloudLog(c), http.MethodGet, "/api/cloud/status-pages", nil, &pages); err != nil {
		return err
	}
	if pages == nil {
		pages = []cloudStatusPage{}
	}
	if c.JSON() {
		return printJSON(c.Stdout, pages)
	}
	if len(pages) == 0 {
		fmt.Fprintln(c.Stdout, "No status pages yet.")
		hint(c.Stdout, "Create one with", build.Name+" cloud status add <slug> --title \"My App\" --domains app.example.com")
		return nil
	}
	rows := make([][]string, 0, len(pages))
	for _, page := range pages {
		domains := terminal.Muted.Render("none")
		if len(page.Domains) > 0 {
			domains = strings.Join(page.Domains, ", ")
		}
		state := terminal.Muted.Render("off")
		if page.Enabled {
			state = terminal.Success.Render("public")
		}
		rows = append(rows, []string{
			terminal.Bold.Render(page.Slug),
			page.Title,
			domains,
			state,
			statusPageURL(page.Slug),
		})
	}
	table(c.Stdout, []string{"NAME", "TITLE", "DOMAINS", "STATE", "URL"}, rows)
	return nil
}

func cloudStatusAdd(ctx context.Context, c *Call) error {
	slug := c.Args[0]
	if err := protocol.CheckName(slug); err != nil {
		return err
	}
	var payload struct {
		Title   *string   `json:"title,omitempty"`
		Domains *[]string `json:"domains,omitempty"`
		Enabled *bool     `json:"enabled,omitempty"`
	}
	if c.given("title") {
		title := strings.TrimSpace(c.Flag("title"))
		payload.Title = &title
	}
	if c.given("domains") {
		domains := splitCSV(strings.TrimSpace(c.Flag("domains")))
		payload.Domains = &domains
	}
	if c.given("on") && c.given("off") {
		return errors.New("pick either --on or --off, not both")
	}
	if c.given("on") {
		enabled := c.On("on")
		payload.Enabled = &enabled
	}
	if c.given("off") {
		enabled := !c.On("off")
		payload.Enabled = &enabled
	}
	if on, ok := onTerminal(ctx); ok && !c.given("title") && !c.given("domains") && !c.given("off") && !c.given("on") {
		answer, err := on.input(ctx, "Title for the status page?", "")
		if err != nil {
			return err
		}
		if title := strings.TrimSpace(answer); title != "" {
			payload.Title = &title
		}
		answer, err = on.input(ctx, "Domains to show, comma-separated?", "")
		if err != nil {
			return err
		}
		if domains := splitCSV(strings.TrimSpace(answer)); len(domains) > 0 {
			payload.Domains = &domains
		}
	}
	var saved cloudStatusPage
	if _, err := cloudCall(ctx, c.Stdin, cloudLog(c), http.MethodPut, "/api/cloud/status-pages/"+url.PathEscape(slug), payload, &saved); err != nil {
		return err
	}
	if c.JSON() {
		return printJSON(c.Stdout, saved)
	}
	if saved.Enabled {
		done(c.Stdout, "Saved status page %s: %s", saved.Slug, statusPageURL(saved.Slug))
	} else {
		done(c.Stdout, "Saved status page %s (off)", saved.Slug)
	}
	if len(saved.Domains) > 0 {
		note(c.Stdout, "Domains: "+strings.Join(saved.Domains, ", "))
	}
	return nil
}

func cloudStatusRemove(ctx context.Context, c *Call) error {
	slug := c.Args[0]
	if err := confirm(ctx, c.Yes(), fmt.Sprintf("Remove status page %s from %s?", slug, cloudName)); err != nil {
		return err
	}
	status, err := cloudCall(ctx, c.Stdin, c.Stdout, http.MethodDelete, "/api/cloud/status-pages/"+url.PathEscape(slug), nil, nil)
	if status == http.StatusNotFound {
		return fmt.Errorf("status page %s is not in %s", slug, cloudName)
	}
	if err != nil {
		return err
	}
	done(c.Stdout, "Removed status page %s from %s", slug, cloudName)
	return nil
}

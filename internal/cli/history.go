package cli

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"time"

	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

var historyThing = Thing{Name: "history", Does: "See who changed what on your servers", Actions: []Action{
	{Reads: true, Does: "See who changed what on your servers", Flags: []Flag{
		{"limit", "<n>", "how many entries to show (default 50, max 500)"},
		flagApp,
		flagServer,
		flagJSON,
	}, Run: serverHistoryCommand},
}}

type serverHistoryEntry struct {
	Server string `json:"server"`
	daemon.HistoryEntry
}

func serverHistoryCommand(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	if len(c.Args) > 0 {
		return c.wrong()
	}
	app := c.App()
	if app != "" {
		if err := protocol.CheckName(app); err != nil {
			return err
		}
	}
	limit, err := c.Int("limit", 50)
	if err != nil {
		return err
	}
	if limit < 1 {
		return usageError(fmt.Sprintf("--limit must be at least 1. Usage: `%s`", c.usage()))
	}
	limit = min(limit, 500)
	args := []string{"history", "--limit", strconv.Itoa(limit)}
	if app != "" {
		args = append(args, "--app", app)
	}
	entries := []serverHistoryEntry{}
	seen := 0
	err = eachServer(ctx, c, args, func(server string, list []daemon.HistoryEntry) {
		seen++
		for _, entry := range list {
			entries = append(entries, serverHistoryEntry{Server: server, HistoryEntry: entry})
		}
	})
	if err != nil {
		return err
	}
	slices.SortFunc(entries, func(a, b serverHistoryEntry) int {
		return cmp.Or(b.At.Compare(a.At), cmp.Compare(b.ID, a.ID), cmp.Compare(a.Server, b.Server))
	})
	if len(entries) > limit {
		entries = entries[:limit]
	}
	if c.JSON() {
		return printJSON(stdout, entries)
	}
	if seen == 0 {
		noServers(stdout)
		return nil
	}
	if len(entries) == 0 {
		if app != "" {
			fmt.Fprintln(stdout, terminal.Muted.Render("No changes for "+app+" yet."))
		} else {
			fmt.Fprintln(stdout, terminal.Muted.Render("No changes yet."))
		}
		return nil
	}
	printServerHistory(stdout, entries, time.Now())
	return nil
}

func printServerHistory(stdout io.Writer, entries []serverHistoryEntry, now time.Time) {
	rows := make([][]string, 0, len(entries))
	for _, entry := range entries {
		result, detail := historyOutcome(stdout, entry)
		rows = append(rows, []string{
			human.Ago(entry.At, now),
			terminal.Bold.Render(entry.Server),
			entry.Who,
			entry.App,
			entry.Action,
			result,
			detail,
		})
	}
	table(stdout, []string{"WHEN", "SERVER", "WHO", "APP", "ACTION", "RESULT", "DETAIL"}, rows)
}

func historyOutcome(stdout io.Writer, entry serverHistoryEntry) (result, detail string) {
	if entry.OK {
		return badge(stdout, terminal.Badge(terminal.StatusOK, "ok"), "ok"), entry.Detail
	}
	result = badge(stdout, terminal.Badge(terminal.StatusFailed, "failed"), "failed")
	if entry.Detail != "" && entry.Error != "" {
		return result, entry.Detail + " · " + entry.Error
	}
	return result, cmp.Or(entry.Error, entry.Detail)
}

func onServerHistory(dir string, args []string, stdout io.Writer) error {
	flags := newOnServerFlags("on-server history", "on-server history [--app <app>] [--limit 50]")
	app := flags.String("app", "", "the app")
	limit := flags.Int("limit", 50, "how many entries")
	if err := flags.parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return flags.wrong()
	}
	value, err := daemon.HistoryOnServer(dir, *app, *limit)
	return respond(stdout, value, err)
}

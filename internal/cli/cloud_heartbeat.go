package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/state"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

type cloudHeartbeatCreated struct {
	cloudHeartbeat
	Token string `json:"token"`
	URL   string `json:"url"`
}

const (
	minHeartbeatEvery = 60
	maxHeartbeatEvery = 31 * 24 * 3600
	maxHeartbeatGrace = 24 * 3600
)

var (
	errHeartbeatRange      = errors.New("pick a time from 1 minute to 31 days")
	errHeartbeatGraceRange = errors.New("pick a grace time from 0 to 24 hours")
)

func parseHeartbeatDuration(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, errors.New("Type a time, like 5m, 1h or 1d")
	}
	invalid := fmt.Errorf("%q is not a time. Type a time, like 5m, 1h or 1d", raw)
	total, err := parseDurationWithDays(s, invalid)
	if err != nil {
		return 0, err
	}
	if (total > 0 && total < time.Second) || total > maxHeartbeatEvery*time.Second {
		return 0, errHeartbeatRange
	}
	return int(total / time.Second), nil
}

func parseDurationWithDays(s string, invalid error) (time.Duration, error) {
	before, after, hasDays := strings.Cut(s, "d")
	if !hasDays {
		d, err := time.ParseDuration(s)
		if err != nil || d < 0 {
			return 0, invalid
		}
		return d, nil
	}
	if before == "" || strings.Contains(after, "d") || strings.ContainsAny(before[:1], "+-") {
		return 0, invalid
	}
	if after != "" && strings.ContainsAny(after[:1], "+-") {
		return 0, invalid
	}
	days, err := strconv.Atoi(before)
	if errors.Is(err, strconv.ErrRange) {
		return 0, errHeartbeatRange
	}
	if err != nil || days < 0 {
		return 0, invalid
	}
	if days > 31 {
		return 0, errHeartbeatRange
	}
	total := time.Duration(days) * 24 * time.Hour
	if after == "" {
		return total, nil
	}
	rest, err := time.ParseDuration(after)
	if err != nil || rest < 0 {
		return 0, invalid
	}
	return total + rest, nil
}

func cloudHeartbeatList(ctx context.Context, c *Call) error {
	if len(c.Args) > 0 {
		return c.wrong()
	}
	var list []cloudHeartbeat
	if _, err := cloudCall(ctx, c.Stdin, cloudLog(c), http.MethodGet, "/api/cloud/heartbeats", nil, &list); err != nil {
		return err
	}
	if list == nil {
		list = []cloudHeartbeat{}
	}
	if c.JSON() {
		return printJSON(c.Stdout, list)
	}
	if len(list) == 0 {
		fmt.Fprintln(c.Stdout, "No heartbeats yet.")
		hint(c.Stdout, "Create one with", build.Name+" cloud heartbeat add <name> --every 1h")
		return nil
	}
	now := time.Now()
	rows := make([][]string, 0, len(list))
	for _, hb := range list {
		status := state.HeartbeatState(hb.LastPing, hb.Down)
		rendered := terminal.Success.Render(status)
		switch status {
		case "overdue":
			rendered = terminal.Danger.Render(status)
		case "waiting":
			rendered = terminal.Muted.Render(status)
		}
		lastPing := terminal.Muted.Render("never")
		if !hb.LastPing.IsZero() {
			lastPing = human.Ago(hb.LastPing, now)
		}
		rows = append(rows, []string{
			terminal.Bold.Render(hb.Name),
			human.Every(hb.EverySeconds),
			cmp.Or(human.Every(hb.GraceSeconds), "0s"),
			rendered,
			lastPing,
		})
	}
	table(c.Stdout, []string{"NAME", "EVERY", "GRACE", "STATE", "LAST PING"}, rows)
	return nil
}

func askHeartbeatEvery(ctx context.Context, name, raw string) (string, error) {
	if raw != "" {
		return raw, nil
	}
	on, ok := onTerminal(ctx)
	if !ok {
		return "", fmt.Errorf("%s cloud heartbeat add needs --every, like `%s cloud heartbeat add %s --every 1h`", build.Name, build.Name, name)
	}
	return on.input(ctx, "How often should it ping, like 1h or 1d?", "1h")
}

func cloudHeartbeatAdd(ctx context.Context, c *Call) error {
	name := c.Args[0]
	if err := protocol.CheckName(name); err != nil {
		return err
	}
	everyRaw, err := askHeartbeatEvery(ctx, name, strings.TrimSpace(c.Flag("every")))
	if err != nil {
		return err
	}
	everySeconds, err := parseHeartbeatDuration(everyRaw)
	if err != nil {
		return err
	}
	if everySeconds < minHeartbeatEvery || everySeconds > maxHeartbeatEvery {
		return errHeartbeatRange
	}
	graceRaw := strings.TrimSpace(c.Flag("grace"))
	var graceSeconds *int
	if graceRaw != "" {
		n, err := parseHeartbeatDuration(graceRaw)
		if errors.Is(err, errHeartbeatRange) {
			return errHeartbeatGraceRange
		}
		if err != nil {
			return err
		}
		if n > maxHeartbeatGrace {
			return errHeartbeatGraceRange
		}
		graceSeconds = &n
	}
	payload := struct {
		Name         string `json:"name"`
		EverySeconds int    `json:"every_seconds"`
		GraceSeconds *int   `json:"grace_seconds,omitempty"`
	}{
		Name:         name,
		EverySeconds: everySeconds,
		GraceSeconds: graceSeconds,
	}
	var created cloudHeartbeatCreated
	if _, err := cloudCall(ctx, c.Stdin, cloudLog(c), http.MethodPost, "/api/cloud/heartbeats", payload, &created); err != nil {
		return err
	}
	if c.JSON() {
		return printJSON(c.Stdout, created)
	}
	done(c.Stdout, "Created heartbeat %s (every %s, grace %s)", created.Name, human.Every(created.EverySeconds), cmp.Or(human.Every(created.GraceSeconds), "0s"))
	fmt.Fprintln(c.Stdout, "Ping URL (shown only once): "+created.URL)
	note(c.Stdout, "Have your job run: curl -fsS "+created.URL)
	return nil
}

func cloudHeartbeatRemove(ctx context.Context, c *Call) error {
	name := c.Args[0]
	if err := confirm(ctx, c.Yes(), fmt.Sprintf("Remove heartbeat %s from %s?", name, cloudName)); err != nil {
		return err
	}
	status, err := cloudCall(ctx, c.Stdin, c.Stdout, http.MethodDelete, "/api/cloud/heartbeats/"+url.PathEscape(name), nil, nil)
	if status == http.StatusNotFound {
		return fmt.Errorf("heartbeat %s is not in %s", name, cloudName)
	}
	if err != nil {
		return err
	}
	done(c.Stdout, "Removed heartbeat %s from %s", name, cloudName)
	return nil
}

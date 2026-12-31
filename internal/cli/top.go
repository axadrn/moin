package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

var topThing = Thing{Name: "stats", Does: "Live CPU, memory, and disk for your servers and apps", Actions: []Action{
	{Reads: true, Does: "Live CPU, memory, and disk for your servers and apps", Flags: []Flag{
		flagApp, flagServer, flagJSON,
	}, Run: topCommand},
}}

var (
	statsEvery = time.Second
	fetchTop   = quietTop
	streamTop  = streamServerStats
)

type topRow struct {
	server string
	top    daemon.ServerTop
	err    error
	spark  string
}

type topServerJSON struct {
	Server      string          `json:"server"`
	At          time.Time       `json:"at,omitzero"`
	CPU         float64         `json:"cpu"`
	CPUs        int             `json:"cpus"`
	Load1       float64         `json:"load1"`
	MemUsed     int64           `json:"mem_used"`
	MemTotal    int64           `json:"mem_total"`
	MemPercent  float64         `json:"mem_percent"`
	DiskUsed    int64           `json:"disk_used"`
	DiskTotal   int64           `json:"disk_total"`
	DiskPercent float64         `json:"disk_percent"`
	Apps        []daemon.AppTop `json:"apps"`
	Error       string          `json:"error,omitempty"`
}

func topCommand(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	if len(c.Args) > 0 {
		return c.wrong()
	}
	if app := c.App(); app != "" {
		if err := protocol.CheckName(app); err != nil {
			return err
		}
	}
	servers, err := loadServers()
	if err != nil {
		return err
	}
	if server := c.Server(); server != "" {
		servers = []string{server}
	}
	if len(servers) == 0 {
		if c.JSON() {
			return printJSON(stdout, topJSON(nil))
		}
		noServers(stdout)
		return nil
	}
	if c.JSON() || !isTTY(stdout) {
		rows := filterTopRows(askTopServers(ctx, servers), c.App())
		if c.JSON() {
			return printJSON(stdout, topJSON(rows))
		}
		if len(rows) == 0 {
			fmt.Fprintln(stdout, noApps(c, "apps"))
			return nil
		}
		renderTop(stdout, rows, c.App(), false, time.Now())
		return nil
	}
	return watchTop(ctx, c, servers)
}

func watchTop(ctx context.Context, c *Call, servers []string) error {
	stdout := c.Stdout
	updates := make(chan topRow, len(servers)*4)
	var wait sync.WaitGroup
	for _, server := range servers {
		wait.Go(func() {
			streamForever(ctx, server, updates)
		})
	}
	rows := map[string]topRow{}
	history := map[string][]float64{}
	order := slices.Clone(servers)
	first := true
	if isTTY(stdout) {
		fmt.Fprint(stdout, "\x1b[?25l")
		defer fmt.Fprint(stdout, "\x1b[?25h")
	}
	render := func() {
		list := make([]topRow, len(order))
		for i, name := range order {
			list[i] = rows[name]
		}
		filtered := filterTopRows(list, c.App())
		if isTTY(stdout) {
			fmt.Fprint(stdout, "\x1b[H")
		} else if !first {
			fmt.Fprintln(stdout)
		}
		first = false
		if len(filtered) == 0 {
			fmt.Fprintln(stdout, noApps(c, "apps"))
		} else {
			renderTop(stdout, filtered, c.App(), true, time.Now())
		}
		if isTTY(stdout) {
			fmt.Fprint(stdout, "\x1b[J")
		}
	}
	for {
		row, ok := nextUpdate(ctx, updates)
		if !ok {
			wait.Wait()
			return nil
		}
		rows[row.server] = row
		if row.err == nil {
			values := append(history[row.server], row.top.CPU)
			if len(values) > 60 {
				values = values[len(values)-60:]
			}
			history[row.server] = values
			row.spark = sparkline(values)
			rows[row.server] = row
		}
		render()
	}
}

func streamForever(ctx context.Context, server string, updates chan<- topRow) {
	for {
		err := streamTop(ctx, server, func(top daemon.ServerTop) {
			select {
			case updates <- topRow{server: server, top: top}:
			case <-ctx.Done():
			}
		})
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			select {
			case updates <- topRow{server: server, err: err}:
			case <-ctx.Done():
				return
			}
		}
		timer := time.NewTimer(statsEvery)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func nextUpdate(ctx context.Context, updates <-chan topRow) (topRow, bool) {
	select {
	case <-ctx.Done():
		return topRow{}, false
	case row := <-updates:
		return row, true
	}
}

func sparkline(values []float64) string {
	bars := []rune("▁▂▃▄▅▆▇█")
	if len(values) == 0 {
		return ""
	}
	out := make([]rune, len(values))
	for i, value := range values {
		index := int(value / 100 * float64(len(bars)-1))
		index = min(max(index, 0), len(bars)-1)
		out[i] = bars[index]
	}
	return string(out)
}

func streamServerStats(ctx context.Context, server string, onTop func(daemon.ServerTop)) error {
	line := onServerLine("stats", "--stream")
	command := sshCommand(ctx, server, asRoot(line), false)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	pipe, err := command.StdoutPipe()
	if err != nil {
		return err
	}
	if err := command.Start(); err != nil {
		return err
	}
	scanner := bufio.NewScanner(pipe)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		var top daemon.ServerTop
		if json.Unmarshal(scanner.Bytes(), &top) == nil {
			onTop(top)
		}
	}
	_, _ = io.Copy(io.Discard, pipe)
	if err := command.Wait(); err != nil {
		mapped := sshError(server, line, err)
		if text := strings.TrimSpace(stderr.String()); text != "" {
			return fmt.Errorf("%w: %s", mapped, text)
		}
		return mapped
	}
	return nil
}

func askTopServers(ctx context.Context, servers []string) []topRow {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	rows := make([]topRow, len(servers))
	var wait sync.WaitGroup
	for i, server := range servers {
		wait.Go(func() {
			top, err := fetchTop(ctx, server)
			rows[i] = topRow{server: server, top: top, err: err}
		})
	}
	wait.Wait()
	return rows
}

func quietTop(ctx context.Context, server string) (daemon.ServerTop, error) {
	var top daemon.ServerTop
	err := quietJSON(ctx, server, []string{"stats"}, &top)
	if ctx.Err() != nil {
		return daemon.ServerTop{}, errors.New("no answer in time")
	}
	return top, err
}

func filterTopRows(rows []topRow, app string) []topRow {
	if app == "" {
		return rows
	}
	filtered := make([]topRow, len(rows))
	copy(filtered, rows)
	for index := range filtered {
		filtered[index].top.Apps = slices.DeleteFunc(slices.Clone(filtered[index].top.Apps), func(each daemon.AppTop) bool {
			return each.Name != app
		})
	}
	return slices.DeleteFunc(filtered, func(row topRow) bool {
		return row.err == nil && len(row.top.Apps) == 0
	})
}

func topJSON(rows []topRow) []topServerJSON {
	list := []topServerJSON{}
	for _, row := range rows {
		entry := topServerJSON{
			Server:      row.server,
			At:          row.top.At,
			CPU:         row.top.CPU,
			CPUs:        row.top.CPUs,
			Load1:       row.top.Load1,
			MemUsed:     row.top.MemUsed,
			MemTotal:    row.top.MemTotal,
			MemPercent:  row.top.MemPercent,
			DiskUsed:    row.top.DiskUsed,
			DiskTotal:   row.top.DiskTotal,
			DiskPercent: row.top.DiskPercent,
			Apps:        row.top.Apps,
		}
		if row.err != nil {
			entry.Error = row.err.Error()
		}
		if entry.Apps == nil {
			entry.Apps = []daemon.AppTop{}
		}
		list = append(list, entry)
	}
	return list
}

func renderTop(w io.Writer, rows []topRow, appFilter string, watching bool, now time.Time) {
	if appFilter == "" {
		printTopServers(w, rows)
		if slices.ContainsFunc(rows, func(row topRow) bool { return row.err == nil && len(row.top.Apps) > 0 }) {
			fmt.Fprintln(w)
			printTopApps(w, rows, false)
		}
	} else {
		printTopApps(w, rows, true)
	}
	printTopErrors(w, rows)
	if watching {
		fmt.Fprintln(w)
		fmt.Fprintln(w, terminal.Muted.Render("Updated "+now.Format("15:04:05")+" · Ctrl-C to stop"))
	}
}

func printTopServers(w io.Writer, rows []topRow) {
	lines := [][]string{}
	for _, row := range rows {
		if row.err != nil {
			lines = append(lines, []string{
				terminal.Bold.Render(row.server),
				badge(w, terminal.Badge(terminal.StatusFailed, unreachable(row.err)), unreachable(row.err)),
				"", "", "",
			})
			continue
		}
		cpu := styledPercent(w, row.top.CPU)
		if row.spark != "" {
			cpu += " " + row.spark
		}
		lines = append(lines, []string{
			terminal.Bold.Render(row.server),
			cpu,
			human.Load(row.top.Load1, row.top.CPUs),
			styledUsage(w, row.top.MemUsed, row.top.MemTotal, row.top.MemPercent),
			styledUsage(w, row.top.DiskUsed, row.top.DiskTotal, row.top.DiskPercent),
		})
	}
	table(w, []string{"SERVER", "CPU", "LOAD", "MEMORY", "DISK"}, lines)
}

func printTopApps(w io.Writer, rows []topRow, includeErrors bool) {
	lines := [][]string{}
	for _, row := range rows {
		if row.err != nil && includeErrors {
			lines = append(lines, topErrorRow(w, row))
			continue
		}
		if row.err != nil {
			continue
		}
		for _, app := range row.top.Apps {
			lines = append(lines, topAppRow(w, row.server, app))
		}
	}
	table(w, []string{"SERVER", "APP", "CONTAINERS", "CPU", "MEMORY", "DISK"}, lines)
}

func topErrorRow(w io.Writer, row topRow) []string {
	status := unreachable(row.err)
	return []string{
		terminal.Bold.Render(row.server),
		"",
		badge(w, terminal.Badge(terminal.StatusFailed, status), status),
		"", "", "",
	}
}

func topAppRow(w io.Writer, server string, app daemon.AppTop) []string {
	containers := strconv.Itoa(app.Containers)
	if app.Containers == 0 {
		containers = terminal.Muted.Render(containers)
	}
	mem := human.AppMem(app.MemUsed, 0, 0)
	if app.MemLimit > 0 {
		mem = styledUsage(w, app.MemUsed, app.MemLimit, app.MemPercent)
	}
	disk := "-"
	if app.DiskUsed > 0 {
		disk = human.Size(float64(app.DiskUsed))
	}
	return []string{
		terminal.Bold.Render(server),
		app.Name,
		containers,
		styledPercent(w, app.CPU),
		mem,
		disk,
	}
}

func printTopErrors(w io.Writer, rows []topRow) {
	var lines []string
	for _, row := range rows {
		if row.err != nil {
			lines = append(lines, terminal.Failed(commands(w, row.err.Error())))
		}
	}
	if len(lines) == 0 {
		return
	}
	fmt.Fprintln(w)
	for _, line := range lines {
		fmt.Fprintln(w, line)
	}
}

func styledPercent(w io.Writer, value float64) string {
	text := human.Percent(value)
	if !hasColor(w) {
		return text
	}
	switch {
	case value >= 90:
		return terminal.Danger.Render(text)
	case value >= 75:
		return terminal.Warning.Render(text)
	}
	return text
}

func styledUsage(w io.Writer, used, total int64, pct float64) string {
	text := human.Usage(used, total, pct)
	if total <= 0 || !hasColor(w) || pct < 75 {
		return text
	}
	return strings.Replace(text, "("+human.Percent(pct)+")", "("+styledPercent(w, pct)+")", 1)
}

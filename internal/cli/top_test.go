package cli

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/daemon"
)

func stubFetchTop(t *testing.T, fn func(context.Context, string) (daemon.ServerTop, error)) {
	t.Helper()
	prev := fetchTop
	fetchTop = fn
	t.Cleanup(func() { fetchTop = prev })
}

func runTopCall(ctx context.Context, args []string) (string, error) {
	var out strings.Builder
	c, err := parse(topThing, topThing.Actions[0], args, strings.NewReader(""), &out)
	if err != nil {
		return out.String(), err
	}
	err = topCommand(ctx, c)
	return out.String(), err
}

func TestTopRejectsJSONWithWatch(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_, err := runTopCall(context.Background(), []string{"--json", "--watch"})
	if err == nil {
		t.Fatal("expected error for --json with --watch")
	}
	if !strings.Contains(err.Error(), "--watch") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestTopRejectsExtraArgs(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_, err := runTopCall(context.Background(), []string{"extra"})
	if err == nil {
		t.Fatal("expected error for positional argument")
	}
}

func TestTopFormatsEmptyAndUnlimitedMetrics(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := writeServers([]serverLine{
		{name: "web-1", target: "root@203.0.113.1"},
		{name: "web-2", target: "root@203.0.113.2"},
	}); err != nil {
		t.Fatal(err)
	}
	stubFetchTop(t, func(_ context.Context, server string) (daemon.ServerTop, error) {
		if server == "web-2" {
			return daemon.ServerTop{}, errors.New("cannot reach web-2 over SSH")
		}
		return daemon.ServerTop{
			Server: "web-1",
			CPU:    12.5,
			Load1:  0.42,
			Apps: []daemon.AppTop{
				{Name: "api", Containers: 1, CPU: 4.0, MemUsed: 128 << 20, MemLimit: 1 << 30, MemPercent: 12.5, DiskUsed: 0},
				{Name: "idle", Containers: 0, CPU: 0, MemUsed: 0, MemLimit: 0, DiskUsed: 0},
			},
		}, nil
	})

	out, err := runTopCall(context.Background(), nil)
	if err != nil {
		t.Fatalf("top failed: %v", err)
	}
	for _, want := range []string{"12.5%", "0.42", "128 MB / 1.0 GB (12.5%)", "idle", "web-2"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "0 B") {
		t.Errorf("empty disk should render as '-', not 0 B:\n%s", out)
	}

	filteredOut, err := runTopCall(context.Background(), []string{"--app", "api"})
	if err != nil {
		t.Fatalf("top --app api failed: %v", err)
	}
	for _, want := range []string{"api", "web-2", "cannot reach web-2 over SSH"} {
		if !strings.Contains(filteredOut, want) {
			t.Errorf("filtered output missing %q:\n%s", want, filteredOut)
		}
	}
}

func TestTopJSONStructureAndFilter(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := writeServers([]serverLine{
		{name: "web-1", target: "root@203.0.113.1"},
		{name: "web-2", target: "root@203.0.113.2"},
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	stubFetchTop(t, func(_ context.Context, server string) (daemon.ServerTop, error) {
		if server == "web-2" {
			return daemon.ServerTop{}, errors.New("cannot reach web-2 over SSH")
		}
		return daemon.ServerTop{
			Server:      "web-1",
			At:          now,
			CPU:         14.2,
			CPUs:        4,
			Load1:       0.55,
			MemUsed:     2 << 30,
			MemTotal:    8 << 30,
			MemPercent:  25.0,
			DiskUsed:    10 << 30,
			DiskTotal:   40 << 30,
			DiskPercent: 25.0,
			Apps: []daemon.AppTop{
				{Name: "shop", Containers: 2, CPU: 8.5, MemUsed: 256 << 20, MemLimit: 8 << 30, MemPercent: 3.1, DiskUsed: 500 << 20},
				{Name: "blog", Containers: 1, CPU: 1.0, MemUsed: 64 << 20, MemLimit: 8 << 30, MemPercent: 0.8, DiskUsed: 50 << 20},
			},
		}, nil
	})

	out, err := runTopCall(context.Background(), []string{"--json"})
	if err != nil {
		t.Fatalf("top --json failed: %v", err)
	}
	var got []topServerJSON
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if len(got) != 2 {
		t.Fatalf("got %d servers, want 2", len(got))
	}
	if got[0].Server != "web-1" || got[0].CPU != 14.2 || got[0].CPUs != 4 || len(got[0].Apps) != 2 {
		t.Fatalf("unexpected web-1 entry: %+v", got[0])
	}
	if got[1].Server != "web-2" || got[1].Error == "" || got[1].Apps == nil {
		t.Fatalf("unexpected web-2 entry: %+v", got[1])
	}

	filteredOut, err := runTopCall(context.Background(), []string{"--app", "shop", "--json"})
	if err != nil {
		t.Fatalf("top --app shop --json failed: %v", err)
	}
	var filtered []topServerJSON
	if err := json.Unmarshal([]byte(filteredOut), &filtered); err != nil {
		t.Fatalf("invalid filtered json: %v", err)
	}
	if len(filtered) != 2 || len(filtered[0].Apps) != 1 || filtered[0].Apps[0].Name != "shop" {
		t.Fatalf("unexpected filtered result: %+v", filtered)
	}
}

func TestTopTableAndWatch(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := writeServers([]serverLine{{name: "web-1", target: "root@203.0.113.1"}}); err != nil {
		t.Fatal(err)
	}
	stubFetchTop(t, func(_ context.Context, server string) (daemon.ServerTop, error) {
		return daemon.ServerTop{
			Server:      server,
			CPU:         22.5,
			CPUs:        2,
			Load1:       0.75,
			MemUsed:     1 << 30,
			MemTotal:    4 << 30,
			MemPercent:  25.0,
			DiskUsed:    10 << 30,
			DiskTotal:   20 << 30,
			DiskPercent: 50.0,
			Apps: []daemon.AppTop{
				{Name: "shop", Containers: 2, CPU: 10.0, MemUsed: 256 << 20, MemLimit: 4 << 30, MemPercent: 6.3, DiskUsed: 100 << 20},
			},
		}, nil
	})

	out, err := runTopCall(context.Background(), nil)
	if err != nil {
		t.Fatalf("top failed: %v", err)
	}
	for _, want := range []string{"SERVER", "CPU", "LOAD", "MEMORY", "DISK", "web-1", "22.5%", "0.75 / 2", "APP", "CONTAINERS", "shop"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}

	prevInterval := topWatchEvery
	topWatchEvery = 10 * time.Millisecond
	t.Cleanup(func() { topWatchEvery = prevInterval })

	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	stubFetchTop(t, func(_ context.Context, server string) (daemon.ServerTop, error) {
		calls++
		if calls >= 2 {
			cancel()
		}
		return daemon.ServerTop{Server: server, CPUs: 2}, nil
	})

	watchOut, err := runTopCall(ctx, []string{"--watch"})
	if err != nil {
		t.Fatalf("top --watch failed: %v", err)
	}
	if !strings.Contains(watchOut, "Ctrl-C to stop") {
		t.Errorf("watch output missing footer:\n%s", watchOut)
	}
}

package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/axadrn/moin/internal/daemon"
)

func stubServerStatus(t *testing.T, fn func(context.Context, string) (daemon.Status, error)) {
	t.Helper()
	prev := serverStatus
	serverStatus = fn
	t.Cleanup(func() { serverStatus = prev })
}

func setupServerForRemove(t *testing.T, name string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := writeServers([]serverLine{{name: name, target: "root@203.0.113.7"}}); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveServerBlocksWhenMultipleAppsRunning(t *testing.T) {
	setupServerForRemove(t, "web-1")
	stubServerStatus(t, func(context.Context, string) (daemon.Status, error) {
		return daemon.Status{
			Name: "web-1",
			Apps: []daemon.AppStatus{{Name: "shop"}, {Name: "blog"}},
		}, nil
	})

	var out strings.Builder
	err := run(context.Background(), []string{"server", "rm", "--server", "web-1", "--yes"}, strings.NewReader(""), &out)
	if err == nil {
		t.Fatal("expected error when 2 apps exist")
	}
	if !strings.Contains(err.Error(), "still has 2 apps. Remove them first") {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := findServer("web-1"); !ok {
		t.Fatal("server web-1 should not have been forgotten")
	}
}

func TestRemoveServerBlocksWhenOneAppRunning(t *testing.T) {
	setupServerForRemove(t, "web-1")
	stubServerStatus(t, func(context.Context, string) (daemon.Status, error) {
		return daemon.Status{
			Name: "web-1",
			Apps: []daemon.AppStatus{{Name: "shop"}},
		}, nil
	})

	var out strings.Builder
	err := run(context.Background(), []string{"server", "rm", "--server", "web-1", "--yes"}, strings.NewReader(""), &out)
	if err == nil {
		t.Fatal("expected error when 1 app exists")
	}
	if !strings.Contains(err.Error(), "still has 1 app. Remove them first") {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := findServer("web-1"); !ok {
		t.Fatal("server web-1 should not have been forgotten")
	}
}

func TestRemoveServerBlocksWhenUnreachable(t *testing.T) {
	setupServerForRemove(t, "web-1")
	stubServerStatus(t, func(context.Context, string) (daemon.Status, error) {
		return daemon.Status{}, errors.New("connection refused")
	})

	var out strings.Builder
	err := run(context.Background(), []string{"server", "rm", "--server", "web-1", "--yes"}, strings.NewReader(""), &out)
	if err == nil {
		t.Fatal("expected error when server is unreachable")
	}
	if !strings.Contains(err.Error(), "--force") {
		t.Fatalf("expected --force hint, got: %v", err)
	}
	if _, ok := findServer("web-1"); !ok {
		t.Fatal("server web-1 should not have been forgotten")
	}
}

func TestRemoveServerForceWithAppsOrUnreachable(t *testing.T) {
	cases := []struct {
		name string
		fn   func(context.Context, string) (daemon.Status, error)
	}{
		{
			name: "with apps",
			fn: func(context.Context, string) (daemon.Status, error) {
				return daemon.Status{Apps: []daemon.AppStatus{{Name: "shop"}}}, nil
			},
		},
		{
			name: "unreachable",
			fn: func(context.Context, string) (daemon.Status, error) {
				return daemon.Status{}, errors.New("unreachable")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupServerForRemove(t, "web-1")
			called := false
			stubServerStatus(t, func(ctx context.Context, server string) (daemon.Status, error) {
				called = true
				return tc.fn(ctx, server)
			})

			var out strings.Builder
			if err := run(context.Background(), []string{"server", "rm", "--server", "web-1", "--force", "--yes"}, strings.NewReader(""), &out); err != nil {
				t.Fatalf("expected --force --yes to succeed, got: %v", err)
			}
			if called {
				t.Fatal("serverStatus should not be called when --force is set")
			}
			if _, ok := findServer("web-1"); ok {
				t.Fatal("server web-1 should have been forgotten")
			}
		})
	}
}

func TestRemoveServerEmptyServerWithYes(t *testing.T) {
	setupServerForRemove(t, "web-1")
	stubServerStatus(t, func(context.Context, string) (daemon.Status, error) {
		return daemon.Status{Name: "web-1"}, nil
	})

	var out strings.Builder
	if err := run(context.Background(), []string{"server", "rm", "--server", "web-1", "--yes"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("expected empty server removal to succeed, got: %v", err)
	}
	if _, ok := findServer("web-1"); ok {
		t.Fatal("server web-1 should have been forgotten")
	}
}

func TestRemoveServerRequiresYesWithoutTerminal(t *testing.T) {
	setupServerForRemove(t, "web-1")
	stubServerStatus(t, func(context.Context, string) (daemon.Status, error) {
		return daemon.Status{Name: "web-1"}, nil
	})

	var out strings.Builder
	err := run(context.Background(), []string{"server", "rm", "--server", "web-1"}, strings.NewReader(""), &out)
	if err == nil {
		t.Fatal("expected error without --yes on non-terminal")
	}
	if !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("expected --yes hint, got: %v", err)
	}
	if _, ok := findServer("web-1"); !ok {
		t.Fatal("server web-1 should not have been forgotten")
	}
}

func TestRemoveServerMissingOrOtherVersionSuggestsForce(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{"other version", otherVersion("web-1")},
		{"no moin", noMoin("web-1")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupServerForRemove(t, "web-1")
			stubServerStatus(t, func(context.Context, string) (daemon.Status, error) {
				return daemon.Status{}, tc.err
			})
			var out strings.Builder
			err := run(context.Background(), []string{"server", "rm", "--server", "web-1", "--yes"}, strings.NewReader(""), &out)
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), "server rm --server web-1 --force") {
				t.Fatalf("expected --force hint for %s, got: %v", tc.name, err)
			}
			if !errors.Is(err, tc.err) {
				t.Fatalf("err = %v, want %v", err, tc.err)
			}
		})
	}
}

func TestSaveServerConcurrentLocked(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Go(func() {
			name := fmt.Sprintf("web-%d", i)
			target := fmt.Sprintf("root@203.0.113.%d", i+1)
			if err := saveServer(serverLine{name: name, target: target}); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("saveServer failed: %v", err)
	}
	names, err := loadServers()
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != workers {
		t.Fatalf("saved %d servers (%v), want %d", len(names), names, workers)
	}
}

package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestDeploysTakeTurnsAcrossProcesses(t *testing.T) {
	dir := t.TempDir()
	byHand, byDaemon := newApps(dir), newApps(dir)
	done, err := byHand.takeTurn(t.Context(), "shop", func(format string, args ...any) { t.Errorf(format, args...) })
	if err != nil {
		t.Fatal(err)
	}
	waits, got := make(chan string, 1), make(chan error, 1)
	go func() {
		next, err := byDaemon.takeTurn(t.Context(), "blog", func(format string, args ...any) { waits <- fmt.Sprintf(format, args...) })
		if err == nil {
			next()
		}
		got <- err
	}()
	if line := <-waits; !strings.Contains(line, "shop first") {
		t.Fatalf("the log says %q, want the app it waits for", line)
	}
	select {
	case err := <-got:
		t.Fatalf("blog did not wait: %v", err)
	default:
	}
	done()
	if err := <-got; err != nil {
		t.Fatal(err)
	}
}

func TestCanceledDeployLeavesTheQueue(t *testing.T) {
	a := newApps(t.TempDir())
	done, err := a.takeTurn(t.Context(), "shop", t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	if _, err := a.takeTurn(ctx, "blog", func(string, ...any) { cancel() }); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want it canceled", err)
	}
	done()
	last, err := a.takeTurn(t.Context(), "docs", t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	last()
}

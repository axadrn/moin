package daemon

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/axadrn/moin/protocol"
)

func fastSwapTimers(t *testing.T) {
	t.Helper()
	oldDrainCap, oldDrainTick, oldWait := drainCap, drainTick, swapWait
	oldRoutedWait, oldRoutedTick, oldProbe := routedWait, routedTick, probeProxyRoute
	oldStableFor, oldStartWindow, oldStableTick := stableFor, startWindow, stableTick
	drainCap = 50 * time.Millisecond
	drainTick = 5 * time.Millisecond
	swapWait = 2 * time.Second
	routedWait = 2 * time.Second
	routedTick = 5 * time.Millisecond
	probeProxyRoute = func(context.Context, string) bool { return true }
	stableFor = 30 * time.Millisecond
	startWindow = 5 * time.Second
	stableTick = 10 * time.Millisecond
	t.Cleanup(func() {
		drainCap, drainTick, swapWait = oldDrainCap, oldDrainTick, oldWait
		routedWait, routedTick, probeProxyRoute = oldRoutedWait, oldRoutedTick, oldProbe
		stableFor, startWindow, stableTick = oldStableFor, oldStartWindow, oldStableTick
	})
}

func TestSwapNeverStopsOldBeforeRouteConfirmed(t *testing.T) {
	fastSwapTimers(t)
	prev := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
	next := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:2"}}}
	detected := protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}
	a, d := setupSwapFixture(t, prev, next, detected, App{Current: 1})
	if err := a.writeRoutes("shop"); err != nil {
		t.Fatal(err)
	}
	_, oldMarker, err := a.buildRoutes("shop")
	if err != nil {
		t.Fatal(err)
	}

	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
echo "$*" >> "$dir/calls.log"
case "$*" in
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False --filter status=running")
	echo "cid-old"
	;;
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False")
	if [ -f "$dir/started" ]; then
		printf "cid-old\ncid-new\n"
	else
		echo "cid-old"
	fi
	;;
"network ls"*)
	;;
compose*"up -d --no-recreate --no-deps --scale web=2 web")
	touch "$dir/started"
	;;
"inspect -f {{.Name}} {{if .State.Health}}yes{{else}}no{{end}} cid-new")
	echo "/shop-web-2 yes"
	;;
"inspect -f {{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{end}} cid-new")
	echo "running healthy"
	;;
"inspect -f"*moin-traefik*)
	exit 1
	;;
"stop cid-old"|"rm -f cid-old")
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`)

	var probes atomic.Int32
	var stoppedEarly atomic.Bool
	var sawNewMarker atomic.Bool
	probeProxyRoute = func(_ context.Context, marker string) bool {
		if marker != oldMarker {
			sawNewMarker.Store(true)
		}
		n := probes.Add(1)
		calls, _ := os.ReadFile(filepath.Join(bin, "calls.log"))
		if strings.Contains(string(calls), "stop cid-old") {
			stoppedEarly.Store(true)
		}
		return n >= 4
	}

	if err := a.startDeploy(t.Context(), nil, d); err != nil {
		t.Fatalf("startDeploy: %v", err)
	}
	if stoppedEarly.Load() {
		t.Fatal("docker stop cid-old ran before proxy confirmed the new route")
	}
	if !sawNewMarker.Load() {
		t.Fatal("waitRouted did not probe the new marker")
	}
	if probes.Load() < 4 {
		t.Fatalf("probe count = %d, want at least 4", probes.Load())
	}
	calls, _ := os.ReadFile(filepath.Join(bin, "calls.log"))
	if !strings.Contains(string(calls), "stop cid-old") {
		t.Fatalf("old container was not stopped after confirmation; calls:\n%s", calls)
	}
}

func TestSwapRollsBackAndKeepsOldWhenProxyRejectsRoute(t *testing.T) {
	cases := []struct {
		name            string
		confirmRollback bool
		wantRemoveNew   bool
	}{
		{name: "rollback confirmed removes new container", confirmRollback: true, wantRemoveNew: true},
		{name: "rollback unconfirmed keeps both containers", confirmRollback: false, wantRemoveNew: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fastSwapTimers(t)
			routedWait = 40 * time.Millisecond
			routedTick = 5 * time.Millisecond

			prev := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
			next := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:2"}}}
			detected := protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}
			a, d := setupSwapFixture(t, prev, next, detected, App{Current: 1})
			if err := a.writeRoutes("shop"); err != nil {
				t.Fatal(err)
			}
			_, oldMarker, err := a.buildRoutes("shop")
			if err != nil {
				t.Fatal(err)
			}

			probeProxyRoute = func(_ context.Context, marker string) bool {
				return tc.confirmRollback && marker == oldMarker
			}

			bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
echo "$*" >> "$dir/calls.log"
case "$*" in
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False --filter status=running")
	echo "cid-old"
	;;
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False")
	if [ -f "$dir/started" ]; then
		printf "cid-old\ncid-new\n"
	else
		echo "cid-old"
	fi
	;;
"network ls"*)
	;;
compose*"up -d --no-recreate --no-deps --scale web=2 web")
	touch "$dir/started"
	;;
"inspect -f {{.Name}} {{if .State.Health}}yes{{else}}no{{end}} cid-new")
	echo "/shop-web-2 yes"
	;;
"inspect -f {{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{end}} cid-new")
	echo "running healthy"
	;;
"inspect -f"*moin-traefik*)
	exit 1
	;;
"rm -f cid-new")
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`)

			err = a.startDeploy(t.Context(), nil, d)
			if err == nil {
				t.Fatal("expected startDeploy to fail when proxy rejects the new route")
			}
			callsRaw, _ := os.ReadFile(filepath.Join(bin, "calls.log"))
			calls := string(callsRaw)
			if strings.Contains(calls, "stop cid-old") || strings.Contains(calls, "rm -f cid-old") {
				t.Fatalf("old container was touched on failed route switch; calls:\n%s", calls)
			}
			removedNew := strings.Contains(calls, "rm -f cid-new")
			if removedNew != tc.wantRemoveNew {
				t.Fatalf("removed cid-new = %v, want %v; calls:\n%s", removedNew, tc.wantRemoveNew, calls)
			}
			state, err := a.load("shop")
			if err != nil {
				t.Fatal(err)
			}
			if state.Current != 1 || state.Containers != nil {
				t.Fatalf("state was not restored: %+v", state)
			}
			routesBody, err := os.ReadFile(a.routesFile("shop"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(routesBody), "http://shop-web-1:8080") || !strings.Contains(string(routesBody), oldMarker) {
				t.Fatalf("routes were not restored to old marker %s:\n%s", oldMarker, routesBody)
			}
		})
	}
}

func TestWriteRoutesStagesTempOutsideRoutesDir(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "shop")
	if err := os.MkdirAll(filepath.Dir(a.tempDir()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.tempDir(), []byte("blocker"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.writeRoutes("shop"); err == nil {
		t.Fatal("writeRoutes succeeded even though tempDir was blocked; it staged inside routesDir")
	}
	entries, err := os.ReadDir(a.routesDir())
	if err == nil && len(entries) != 0 {
		t.Fatalf("routesDir had leftover files after failed staging: %v", entries)
	}

	if err := os.Remove(a.tempDir()); err != nil {
		t.Fatal(err)
	}
	if err := a.writeRoutes("shop"); err != nil {
		t.Fatalf("writeRoutes: %v", err)
	}
	entries, err = os.ReadDir(a.routesDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "shop.yml" {
		t.Fatalf("routesDir entries = %v, want only shop.yml", entries)
	}
	tmpEntries, err := os.ReadDir(a.tempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(tmpEntries) != 0 {
		t.Fatalf("tempDir kept leftover staging files: %v", tmpEntries)
	}
}

func procHexIPv4(ip [4]byte) string {
	return fmt.Sprintf("%08X", binary.NativeEndian.Uint32(ip[:]))
}

func procHexIPv6(ip [16]byte) string {
	return fmt.Sprintf("%08X%08X%08X%08X",
		binary.NativeEndian.Uint32(ip[0:4]),
		binary.NativeEndian.Uint32(ip[4:8]),
		binary.NativeEndian.Uint32(ip[8:12]),
		binary.NativeEndian.Uint32(ip[12:16]),
	)
}

func TestWaitDrainedReadsProcNetTCP(t *testing.T) {
	fastSwapTimers(t)
	oldProc := procRoot
	procRoot = t.TempDir()
	t.Cleanup(func() { procRoot = oldProc })

	netDir := filepath.Join(procRoot, "4242", "net")
	if err := os.MkdirAll(netDir, 0o700); err != nil {
		t.Fatal(err)
	}
	targetV4 := procHexIPv4([4]byte{172, 18, 0, 5})
	otherV4 := procHexIPv4([4]byte{172, 18, 0, 9})
	mappedV6 := procHexIPv6([16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff, 172, 18, 0, 5})
	localV4 := procHexIPv4([4]byte{172, 18, 0, 2})
	localV6 := procHexIPv6([16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff, 172, 18, 0, 2})

	tcpBody := strings.Join([]string{
		"  sl  local_address rem_address   st tx_queue rx_queue",
		"   0: " + localV4 + ":A000 " + targetV4 + ":1F90 01 00000000:00000000",
		"   1: " + localV4 + ":A001 " + targetV4 + ":1F90 06 00000000:00000000",
		"   2: " + localV4 + ":A002 " + targetV4 + ":2382 01 00000000:00000000",
		"   3: " + localV4 + ":A003 " + otherV4 + ":1F90 01 00000000:00000000",
	}, "\n") + "\n"
	tcp6Body := strings.Join([]string{
		"  sl  local_address                         remote_address                        st",
		"   0: " + localV6 + ":A010 " + mappedV6 + ":1F90 02 00000000:00000000",
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(netDir, "tcp"), []byte(tcpBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(netDir, "tcp6"), []byte(tcp6Body), 0o600); err != nil {
		t.Fatal(err)
	}

	ips := []netip.Addr{netip.MustParseAddr("172.18.0.5")}
	active, ok := activeConnectionsTo(4242, ips, 8080)
	if !ok || active != 2 {
		t.Fatalf("activeConnectionsTo = (%d, %v), want (2, true)", active, ok)
	}

	a := newApps(t.TempDir())
	fakeCommand(t, "docker", `case "$*" in
"inspect -f {{.State.Pid}} moin-traefik")
	echo "4242"
	;;
"inspect -f {{range .NetworkSettings.Networks}}{{.IPAddress}} {{.GlobalIPv6Address}} {{end}} cid-old")
	echo "172.18.0.5  "
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`)

	drainCap = 5 * time.Second
	drainTick = 5 * time.Millisecond
	done := make(chan struct{})
	go func() {
		a.waitDrained(t.Context(), "cid-old", 8080, nil)
		close(done)
	}()

	select {
	case <-done:
		t.Fatal("waitDrained returned while active connections were still present")
	case <-time.After(30 * time.Millisecond):
	}

	idleTCP := "  sl  local_address rem_address   st\n   0: " + localV4 + ":A000 " + targetV4 + ":1F90 06\n"
	if err := writeWhole(filepath.Join(netDir, "tcp"), []byte(idleTCP)); err != nil {
		t.Fatal(err)
	}
	if err := writeWhole(filepath.Join(netDir, "tcp6"), []byte("  sl  local_address remote_address st\n")); err != nil {
		t.Fatal(err)
	}

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("waitDrained did not return after active connections drained")
	}

	if err := writeWhole(filepath.Join(netDir, "tcp"), []byte(tcpBody)); err != nil {
		t.Fatal(err)
	}
	drainCap = 30 * time.Millisecond
	var logged []string
	a.waitDrained(t.Context(), "cid-old", 8080, func(format string, args ...any) {
		logged = append(logged, fmt.Sprintf(format, args...))
	})
	if !strings.Contains(strings.Join(logged, "\n"), "open connection") {
		t.Fatalf("expected drain cap log message, got %v", logged)
	}
}

func TestStableWithinAllowsSlowStartBeyondReadyWindow(t *testing.T) {
	oldStableFor, oldStableTick := stableFor, stableTick
	stableFor = 40 * time.Millisecond
	stableTick = 5 * time.Millisecond
	t.Cleanup(func() { stableFor, stableTick = oldStableFor, oldStableTick })

	a := newApps(t.TempDir())
	start := time.Now()
	ok, err := a.stableWithin(t.Context(), 50*time.Millisecond, func() (bool, string) {
		if time.Since(start) < 35*time.Millisecond {
			return false, "0 cid"
		}
		return true, "0 cid"
	})
	if err != nil || !ok {
		t.Fatalf("stableWithin(slow start) = (%v, %v), want (true, nil)", ok, err)
	}

	var restarts atomic.Int32
	ok, err = a.stableWithin(t.Context(), 30*time.Millisecond, func() (bool, string) {
		return true, fmt.Sprintf("%d cid", restarts.Add(1))
	})
	if err != nil || ok {
		t.Fatalf("stableWithin(crash loop) = (%v, %v), want (false, nil)", ok, err)
	}
}

func TestStartSkipsStableWhenContainerHasHealthcheck(t *testing.T) {
	oldStableFor, oldStartWindow := stableFor, startWindow
	stableFor = 10 * time.Second
	startWindow = 30 * time.Second
	t.Cleanup(func() { stableFor, startWindow = oldStableFor, oldStartWindow })

	prev := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
	detected := protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}
	a, d := setupSwapFixture(t, prev, prev, detected, App{Current: 1})

	fakeCommand(t, "docker", `case "$*" in
"network ls"*)
	;;
compose*"up -d --remove-orphans"*)
	;;
compose*"ps --status running -q web")
	echo "cid-1"
	;;
"inspect -f {{if .State.Health}}yes{{else}}no{{end}} cid-1")
	echo "yes"
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`)

	started := time.Now()
	if err := a.start(t.Context(), d, false); err != nil {
		t.Fatalf("start: %v", err)
	}
	if time.Since(started) > 2*time.Second {
		t.Fatalf("start waited %v despite container healthcheck", time.Since(started))
	}
}

func setupSwapFixture(t *testing.T, prevCompose, nextCompose map[string]any, detected protocol.Detected, appState App) (*apps, *deployRun) {
	t.Helper()
	a := newApps(t.TempDir())
	v1 := a.deployDir("shop", 1)
	v2 := a.deployDir("shop", 2)
	for _, dir := range []string{v1, v2} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	saveJSON(filepath.Join(v1, "compose.json"), prevCompose)
	writeDeploy(t, v1, deployJSON{Detected: detected})
	saveJSON(filepath.Join(v2, "compose.json"), nextCompose)
	writeDeploy(t, v2, deployJSON{Detected: detected})
	if err := writeState(a.appFile("shop"), appState); err != nil {
		t.Fatal(err)
	}
	d := &deployRun{
		start:       protocol.DeployStart{App: "shop", Number: 2, SourceFile: "source.tar.gz", NoBackup: true},
		dir:         v2,
		composeJSON: filepath.Join(v2, "compose.json"),
		detected:    detected,
		logf:        func(string, ...any) {},
	}
	return a, d
}

func TestAppRoutesUsesContainerOverride(t *testing.T) {
	a := newApps(t.TempDir())
	liveApp(t, a, "shop")
	if err := a.writeRoutes("shop"); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(a.routesFile("shop"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "http://shop-web-1:8080") {
		t.Fatalf("routes without override = %s", body)
	}
	err = a.change("shop", func(state *App) error {
		state.Containers = map[string][]string{"web": {"shop-web-2"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.writeRoutes("shop"); err != nil {
		t.Fatal(err)
	}
	body, err = os.ReadFile(a.routesFile("shop"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "http://shop-web-2:8080") || strings.Contains(string(body), "http://shop-web-1:8080") {
		t.Fatalf("routes with override = %s", body)
	}
}

func composeWith(services map[string]any) map[string]any {
	return map[string]any{"services": services}
}

func TestCanSwapConditions(t *testing.T) {
	web1 := map[string]any{"image": "shop:1"}
	web2 := map[string]any{"image": "shop:2"}
	db := map[string]any{"image": "postgres:16"}
	baseDetected := protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}

	cases := []struct {
		name         string
		previous     int
		restart      bool
		appState     App
		prevDetected *protocol.Detected
		detected     protocol.Detected
		prev         map[string]any
		next         map[string]any
		prevEnv      string
		nextEnv      string
		running      string
		wantOK       bool
		wantEmpty    bool
	}{
		{
			name:     "healthy single service deploy",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1}),
			next:     composeWith(map[string]any{"web": web2}),
			running:  "cid-old",
			wantOK:   true,
		},
		{
			name:     "healthy single service with pending restart",
			previous: 1,
			appState: App{Current: 1, NeedsRestart: true},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1}),
			next:     composeWith(map[string]any{"web": web2}),
			running:  "cid-old",
			wantOK:   true,
		},
		{
			name:     "healthy single service restart",
			previous: 1,
			restart:  true,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1}),
			next:     composeWith(map[string]any{"web": web1}),
			running:  "cid-old",
			wantOK:   true,
		},
		{
			name:     "multi service on a new commit",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1, "db": db}),
			next:     composeWith(map[string]any{"web": web2, "db": db}),
			prevEnv:  "A=1\nMOIN_COMMIT=one\n",
			nextEnv:  "A=1\nMOIN_COMMIT=two\n",
			running:  "cid-old",
			wantOK:   true,
		},
		{
			name:     "multi service whose sidecar reads the commit",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1, "job": map[string]any{"image": "job:1", "environment": map[string]any{"V": "${MOIN_COMMIT}"}}}),
			next:     composeWith(map[string]any{"web": web2, "job": map[string]any{"image": "job:1", "environment": map[string]any{"V": "${MOIN_COMMIT}"}}}),
			prevEnv:  "MOIN_COMMIT=one\n",
			nextEnv:  "MOIN_COMMIT=two\n",
			running:  "cid-old",
		},
		{
			name:     "multi service with unchanged sidecar",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1, "db": db}),
			next:     composeWith(map[string]any{"web": web2, "db": db}),
			prevEnv:  "A=1\n",
			nextEnv:  "A=1\n",
			running:  "cid-old",
			wantOK:   true,
		},
		{
			name:     "multi service with pending restart",
			previous: 1,
			appState: App{Current: 1, NeedsRestart: true},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1, "db": db}),
			next:     composeWith(map[string]any{"web": web2, "db": db}),
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "multi service with changed dotenv",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1, "db": db}),
			next:     composeWith(map[string]any{"web": web2, "db": db}),
			prevEnv:  "A=1\n",
			nextEnv:  "A=2\n",
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "multi service with changed volumes",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     map[string]any{"services": map[string]any{"web": web1, "db": db}, "volumes": map[string]any{"data": map[string]any{}}},
			next:     map[string]any{"services": map[string]any{"web": web2, "db": db}, "volumes": map[string]any{"data": map[string]any{}, "extra": map[string]any{}}},
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "multi service with changed configs",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     map[string]any{"services": map[string]any{"web": web1, "db": db}},
			next:     map[string]any{"services": map[string]any{"web": web2, "db": db}, "configs": map[string]any{"cfg": map[string]any{"content": "a"}}},
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "multi service with changed secrets",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     map[string]any{"services": map[string]any{"web": web1, "db": db}},
			next:     map[string]any{"services": map[string]any{"web": web2, "db": db}, "secrets": map[string]any{"sec": map[string]any{"content": "s"}}},
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:         "main service changed while both services exist",
			previous:     1,
			appState:     App{Current: 1},
			prevDetected: &baseDetected,
			detected:     protocol.Detected{Service: "api", Port: 8080, Domains: []string{"shop.example.com"}},
			prev:         composeWith(map[string]any{"web": web1, "api": db}),
			next:         composeWith(map[string]any{"web": web1, "api": db}),
			running:      "cid-old",
			wantOK:       false,
		},
		{
			name:     "network_mode set on main",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1}),
			next:     composeWith(map[string]any{"web": map[string]any{"image": "shop:2", "network_mode": "host"}}),
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "scale zero",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1}),
			next:     composeWith(map[string]any{"web": map[string]any{"image": "shop:2", "scale": 0}}),
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "deploy replicas zero",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1}),
			next:     composeWith(map[string]any{"web": map[string]any{"image": "shop:2", "deploy": map[string]any{"replicas": 0}}}),
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:      "first deploy",
			previous:  0,
			appState:  App{Current: 0},
			detected:  baseDetected,
			prev:      composeWith(map[string]any{"web": web1}),
			next:      composeWith(map[string]any{"web": web1}),
			running:   "cid-old",
			wantOK:    false,
			wantEmpty: true,
		},
		{
			name:      "stopped on purpose",
			previous:  1,
			appState:  App{Current: 1, Stopped: true},
			detected:  baseDetected,
			prev:      composeWith(map[string]any{"web": web1}),
			next:      composeWith(map[string]any{"web": web1}),
			running:   "cid-old",
			wantOK:    false,
			wantEmpty: true,
		},
		{
			name:     "no proxy needed",
			previous: 1,
			appState: App{Current: 1},
			detected: protocol.Detected{Service: "web", Port: 8080},
			prev:     composeWith(map[string]any{"web": web1}),
			next:     composeWith(map[string]any{"web": web1}),
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "multiple service domains",
			previous: 1,
			appState: App{Current: 1},
			detected: protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}, ServiceDomains: map[string][]string{"api": {"api.example.com"}}},
			prev:     composeWith(map[string]any{"web": web1}),
			next:     composeWith(map[string]any{"web": web1}),
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "network changes",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1}),
			next:     map[string]any{"services": map[string]any{"web": web1}, "networks": map[string]any{"extra": map[string]any{}}},
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "shared networks",
			previous: 1,
			appState: App{Current: 1, Networks: []Network{{Name: "mesh"}}},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1}),
			next:     composeWith(map[string]any{"web": web1}),
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "host ports bound on main",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1}),
			next:     composeWith(map[string]any{"web": map[string]any{"image": "shop:2", "ports": []any{map[string]any{"published": "8080", "target": 8080}}}}),
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "fixed container_name",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1}),
			next:     composeWith(map[string]any{"web": map[string]any{"image": "shop:2", "container_name": "my-web"}}),
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "scale greater than 1",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1}),
			next:     composeWith(map[string]any{"web": map[string]any{"image": "shop:2", "scale": 2}}),
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "deploy replicas greater than 1",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1}),
			next:     composeWith(map[string]any{"web": map[string]any{"image": "shop:2", "deploy": map[string]any{"replicas": 3}}}),
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "non-main service added",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1}),
			next:     composeWith(map[string]any{"web": web2, "worker": web2}),
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "non-main service removed",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1, "worker": web1}),
			next:     composeWith(map[string]any{"web": web1}),
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "non-main service changed",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1, "worker": web1}),
			next:     composeWith(map[string]any{"web": web2, "worker": web2}),
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "non-main service depends on main map",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1, "worker": map[string]any{"image": "worker:1", "depends_on": map[string]any{"web": map[string]any{"condition": "service_started"}}}}),
			next:     composeWith(map[string]any{"web": web2, "worker": map[string]any{"image": "worker:1", "depends_on": map[string]any{"web": map[string]any{"condition": "service_started"}}}}),
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "non-main service depends on main list",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1, "worker": map[string]any{"image": "worker:1", "depends_on": []any{"web"}}}),
			next:     composeWith(map[string]any{"web": web2, "worker": map[string]any{"image": "worker:1", "depends_on": []any{"web"}}}),
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "restart with multiple services",
			previous: 1,
			restart:  true,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1, "db": db}),
			next:     composeWith(map[string]any{"web": web1, "db": db}),
			running:  "cid-old",
			wantOK:   false,
		},
		{
			name:     "zero running containers",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1}),
			next:     composeWith(map[string]any{"web": web1}),
			running:  "",
			wantOK:   false,
		},
		{
			name:     "two running containers",
			previous: 1,
			appState: App{Current: 1},
			detected: baseDetected,
			prev:     composeWith(map[string]any{"web": web1}),
			next:     composeWith(map[string]any{"web": web1}),
			running:  "cid-1\ncid-2",
			wantOK:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fakeCommand(t, "docker", "case \"$1\" in\nps) cat <<'EOF'\n"+tc.running+"\nEOF\n;;\nesac\n")
			a, d := setupSwapFixture(t, tc.prev, tc.next, tc.detected, tc.appState)
			if tc.prevDetected != nil {
				writeDeploy(t, a.deployDir("shop", 1), deployJSON{Detected: *tc.prevDetected})
			}
			if tc.prevEnv != "" {
				if err := os.WriteFile(filepath.Join(a.deployDir("shop", 1), ".env"), []byte(tc.prevEnv), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.nextEnv != "" {
				if err := os.WriteFile(filepath.Join(d.dir, ".env"), []byte(tc.nextEnv), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			oldID, reason, ok := a.canSwap(t.Context(), d, tc.previous, tc.restart)
			if ok != tc.wantOK {
				t.Fatalf("canSwap ok = %v (oldID=%q, reason=%q), want %v", ok, oldID, reason, tc.wantOK)
			}
			if tc.wantOK && oldID != "cid-old" {
				t.Fatalf("oldID = %q, want cid-old", oldID)
			}
			if !tc.wantOK && tc.wantEmpty && reason != "" {
				t.Fatalf("reason = %q, want empty", reason)
			}
			if !tc.wantOK && !tc.wantEmpty && reason == "" {
				t.Fatalf("reason = empty, want non-empty")
			}
		})
	}
}

func TestSwapStartHealthyHealthcheckAndRouteSwitchOrder(t *testing.T) {
	fastSwapTimers(t)
	prev := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
	next := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:2"}}}
	detected := protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}
	appState := App{Current: 1, NeedsRestart: true, PendingChanges: []string{"env"}, PendingCount: 2}
	a, d := setupSwapFixture(t, prev, next, detected, appState)
	if err := a.writeRoutes("shop"); err != nil {
		t.Fatal(err)
	}
	routesPath := a.routesFile("shop")
	bin := fakeCommand(t, "docker", fmt.Sprintf(`dir=$(dirname "$0")
echo "$*" >> "$dir/calls.log"
case "$*" in
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False --filter status=running")
	echo "cid-old"
	;;
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False")
	if [ -f "$dir/started" ]; then
		printf "cid-old\ncid-new\n"
	else
		printf "cid-old\ncid-exited\n"
	fi
	;;
"network ls"*)
	;;
compose*"up -d --no-recreate --no-deps --scale web=2 web")
	touch "$dir/started"
	;;
"inspect -f {{.Name}} {{if .State.Health}}yes{{else}}no{{end}} cid-new")
	echo "/shop-web-2 yes"
	;;
"inspect -f {{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{end}} cid-new")
	if [ ! -f "$dir/polled" ]; then
		touch "$dir/polled"
		echo "running starting"
	else
		echo "running healthy"
	fi
	;;
"inspect -f"*moin-traefik*)
	exit 1
	;;
"stop cid-old")
	cp %q "$dir/routes-at-stop.yml"
	;;
"rm -f cid-exited"|"rm -f cid-old")
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`, routesPath))

	if err := a.startDeploy(t.Context(), nil, d); err != nil {
		t.Fatalf("startDeploy error: %v", err)
	}

	routesAtStop, err := os.ReadFile(filepath.Join(bin, "routes-at-stop.yml"))
	if err != nil {
		t.Fatalf("docker stop cid-old was not called: %v", err)
	}
	if !strings.Contains(string(routesAtStop), "http://shop-web-2:8080") {
		t.Fatalf("routes before stopping old container = %s, want shop-web-2", routesAtStop)
	}
	if strings.Contains(string(routesAtStop), "http://shop-web-1:8080") {
		t.Fatalf("routes before stopping old container still referenced shop-web-1: %s", routesAtStop)
	}

	callsRaw, _ := os.ReadFile(filepath.Join(bin, "calls.log"))
	calls := strings.Split(strings.TrimSpace(string(callsRaw)), "\n")
	if !slices.Contains(calls, "rm -f cid-exited") {
		t.Fatalf("exited container was not pruned; calls:\n%s", callsRaw)
	}
	stopIdx := slices.Index(calls, "stop cid-old")
	rmIdx := slices.Index(calls, "rm -f cid-old")
	if stopIdx < 0 || rmIdx < 0 || stopIdx >= rmIdx {
		t.Fatalf("expected stop cid-old before rm -f cid-old; calls:\n%s", callsRaw)
	}

	state, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if state.Current != 2 || !slices.Equal(state.Containers["web"], []string{"shop-web-2"}) {
		t.Fatalf("state = %+v, want Current=2 Containers[web]=[shop-web-2]", state)
	}
	if state.NeedsRestart || len(state.PendingChanges) != 0 || state.PendingCount != 0 {
		t.Fatalf("pending restart fields were not cleared: %+v", state)
	}
}

func TestSwapStartHealthyWithoutHealthcheckTCPAndStable(t *testing.T) {
	fastSwapTimers(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port

	prev := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
	next := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:2"}}}
	detected := protocol.Detected{Service: "web", Port: port, Domains: []string{"shop.example.com"}}
	a, d := setupSwapFixture(t, prev, next, detected, App{Current: 1})

	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
echo "$*" >> "$dir/calls.log"
case "$*" in
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False --filter status=running")
	echo "cid-old"
	;;
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False")
	if [ -f "$dir/started" ]; then
		printf "cid-old\ncid-new\n"
	else
		echo "cid-old"
	fi
	;;
"network ls"*)
	;;
compose*"up -d --no-recreate --no-deps --scale web=2 web")
	touch "$dir/started"
	;;
"inspect -f {{.Name}} {{if .State.Health}}yes{{else}}no{{end}} cid-new")
	echo "/shop-web-2 no"
	;;
"inspect -f {{.State.Status}} {{.RestartCount}} {{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}} cid-new")
	echo "running 0 127.0.0.1 "
	;;
"inspect -f"*moin-traefik*)
	exit 1
	;;
"stop cid-old"|"rm -f cid-old")
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`)

	if err := a.startDeploy(t.Context(), nil, d); err != nil {
		t.Fatalf("startDeploy error: %v", err)
	}
	body, err := os.ReadFile(a.routesFile("shop"))
	if err != nil {
		t.Fatal(err)
	}
	wantURL := fmt.Sprintf("http://shop-web-2:%d", port)
	if !strings.Contains(string(body), wantURL) {
		t.Fatalf("routes = %s, want %s", body, wantURL)
	}
	calls, _ := os.ReadFile(filepath.Join(bin, "calls.log"))
	if !strings.Contains(string(calls), "stop cid-old") || !strings.Contains(string(calls), "rm -f cid-old") {
		t.Fatalf("old container not stopped and removed; calls:\n%s", calls)
	}
}

func TestSwapStartFailedHealthcheckKeepsOldServing(t *testing.T) {
	fastSwapTimers(t)
	prev := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
	next := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:2"}}}
	detected := protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}
	a, d := setupSwapFixture(t, prev, next, detected, App{Current: 1})
	if err := a.writeRoutes("shop"); err != nil {
		t.Fatal(err)
	}
	var logged []string
	d.logf = func(format string, args ...any) {
		logged = append(logged, fmt.Sprintf(format, args...))
	}

	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
echo "$*" >> "$dir/calls.log"
case "$*" in
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False --filter status=running")
	echo "cid-old"
	;;
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False")
	if [ -f "$dir/started" ]; then
		printf "cid-old\ncid-new\n"
	else
		echo "cid-old"
	fi
	;;
"network ls"*)
	;;
compose*"up -d --no-recreate --no-deps --scale web=2 web")
	touch "$dir/started"
	;;
"inspect -f {{.Name}} {{if .State.Health}}yes{{else}}no{{end}} cid-new")
	echo "/shop-web-2 yes"
	;;
"inspect -f {{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{end}} cid-new")
	echo "running unhealthy"
	;;
"logs --tail 20 cid-new")
	echo "boom: db connection refused"
	;;
"rm -f cid-new")
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`)

	err := a.startDeploy(t.Context(), nil, d)
	if err == nil {
		t.Fatal("expected startDeploy to fail on unhealthy container")
	}
	if !strings.Contains(strings.Join(logged, "\n"), "boom: db connection refused") {
		t.Fatalf("new container logs were not captured: %v", logged)
	}
	callsRaw, _ := os.ReadFile(filepath.Join(bin, "calls.log"))
	calls := string(callsRaw)
	if !strings.Contains(calls, "rm -f cid-new") {
		t.Fatalf("failed new container was not removed; calls:\n%s", calls)
	}
	if strings.Contains(calls, "stop cid-old") || strings.Contains(calls, "rm cid-old") || strings.Contains(calls, "--remove-orphans") {
		t.Fatalf("old container or previous deploy was touched on failed swap; calls:\n%s", calls)
	}
	state, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if state.Current != 1 || state.Containers != nil {
		t.Fatalf("app state changed on failed swap: %+v", state)
	}
	routesBody, err := os.ReadFile(a.routesFile("shop"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(routesBody), "http://shop-web-1:8080") {
		t.Fatalf("routes changed on failed swap: %s", routesBody)
	}
}

func TestSwapStartFailedTCPKeepsOldServing(t *testing.T) {
	fastSwapTimers(t)
	swapWait = 200 * time.Millisecond
	port := 0

	prev := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
	next := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:2"}}}
	detected := protocol.Detected{Service: "web", Port: port, Domains: []string{"shop.example.com"}}
	a, d := setupSwapFixture(t, prev, next, detected, App{Current: 1})
	if err := a.writeRoutes("shop"); err != nil {
		t.Fatal(err)
	}

	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
echo "$*" >> "$dir/calls.log"
case "$*" in
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False --filter status=running")
	echo "cid-old"
	;;
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False")
	if [ -f "$dir/started" ]; then
		printf "cid-old\ncid-new\n"
	else
		echo "cid-old"
	fi
	;;
"network ls"*)
	;;
compose*"up -d --no-recreate --no-deps --scale web=2 web")
	touch "$dir/started"
	;;
"inspect -f {{.Name}} {{if .State.Health}}yes{{else}}no{{end}} cid-new")
	echo "/shop-web-2 no"
	;;
"inspect -f {{.State.Status}} {{.RestartCount}} {{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}} cid-new")
	echo "running 0 127.0.0.1 "
	;;
"logs --tail 20 cid-new")
	echo "listening on wrong port"
	;;
"rm -f cid-new")
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`)

	if err := a.startDeploy(t.Context(), nil, d); err == nil {
		t.Fatal("expected startDeploy to fail when container port is unreachable")
	}
	callsRaw, err := os.ReadFile(filepath.Join(bin, "calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	calls := string(callsRaw)
	if !strings.Contains(calls, "rm -f cid-new") {
		t.Fatalf("failed new container was not removed; calls:\n%s", calls)
	}
	if strings.Contains(calls, "stop cid-old") || strings.Contains(calls, "rm -f cid-old") || strings.Contains(calls, "rm cid-old") || strings.Contains(calls, "--remove-orphans") {
		t.Fatalf("old container or previous deploy was touched on failed swap; calls:\n%s", calls)
	}
	state, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if state.Current != 1 || state.Containers != nil {
		t.Fatalf("app state changed on failed swap: %+v", state)
	}
	routesBody, err := os.ReadFile(a.routesFile("shop"))
	if err != nil {
		t.Fatal(err)
	}
	wantURL := fmt.Sprintf("http://shop-web-1:%d", port)
	if !strings.Contains(string(routesBody), wantURL) || strings.Contains(string(routesBody), "shop-web-2") {
		t.Fatalf("routes changed on failed swap: %s", routesBody)
	}
}

func TestFallbackAndEndDeployClearContainers(t *testing.T) {
	fastSwapTimers(t)
	prev := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
	next := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:2"}, "worker": map[string]any{"image": "shop:2"}}}
	detected := protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}
	a, d := setupSwapFixture(t, prev, next, detected, App{Current: 1, Containers: map[string][]string{"web": {"shop-web-2"}}})
	var logged []string
	d.logf = func(format string, args ...any) {
		logged = append(logged, fmt.Sprintf(format, args...))
	}

	fakeCommand(t, "docker", `case "$*" in
"network ls"*)
	;;
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False --filter status=running")
	echo "cid-1"
	;;
"inspect -f {{.Name}} cid-1")
	echo "/shop-web-1"
	;;
"inspect -f {{if .State.Health}}yes{{else}}no{{end}} cid-1")
	echo "no"
	;;
compose*"ps --status running -q web")
	echo "cid-1"
	;;
compose*"ps -a -q web")
	echo "cid-1"
	;;
"inspect -f {{.RestartCount}} cid-1")
	echo "0"
	;;
"inspect -f"*moin-traefik*)
	exit 1
	;;
compose*"up -d --remove-orphans"*)
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`)

	if err := a.startDeploy(t.Context(), nil, d); err != nil {
		t.Fatalf("fallback startDeploy error: %v", err)
	}
	if !strings.Contains(strings.Join(logged, "\n"), "service worker added") {
		t.Fatalf("expected fallback reason in logs, got %v", logged)
	}
	state, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if state.Current != 2 || state.Containers != nil {
		t.Fatalf("state after fallback = %+v, want Current=2 Containers=nil", state)
	}
	body, _ := os.ReadFile(a.routesFile("shop"))
	if !strings.Contains(string(body), "http://shop-web-1:8080") {
		t.Fatalf("routes after fallback = %s, want shop-web-1", body)
	}

	err = a.change("shop", func(state *App) error {
		state.Containers = map[string][]string{"web": {"shop-web-2"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a.endDeploy(t.Context(), "shop", 3)
	state, err = a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if state.Containers != nil {
		t.Fatalf("state.Containers after endDeploy = %v, want nil", state.Containers)
	}
	body, _ = os.ReadFile(a.routesFile("shop"))
	if !strings.Contains(string(body), "http://shop-web-1:8080") {
		t.Fatalf("routes after endDeploy = %s, want shop-web-1", body)
	}
}

func TestSyncLiveContainers(t *testing.T) {
	prev := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
	detected := protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}
	a, _ := setupSwapFixture(t, prev, prev, detected, App{Current: 1})

	fakeCommand(t, "docker", `case "$*" in
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False --filter status=running")
	echo "cid-2"
	;;
"inspect -f {{.Name}} cid-2")
	echo "/shop-web-2"
	;;
"network ls"*)
	;;
"inspect -f"*moin-traefik*)
	exit 1
	;;
compose*"up -d --remove-orphans"*)
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`)

	if err := a.syncLiveContainers(t.Context(), "shop", detected); err != nil {
		t.Fatalf("syncLiveContainers: %v", err)
	}
	state, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(state.Containers["web"], []string{"shop-web-2"}) {
		t.Fatalf("state.Containers = %v, want web=[shop-web-2]", state.Containers)
	}
	if err := a.writeRoutes("shop"); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(a.routesFile("shop"))
	if !strings.Contains(string(body), "http://shop-web-2:8080") {
		t.Fatalf("routes = %s, want shop-web-2", body)
	}

	a.endDeploy(t.Context(), "shop", 2)
	state, _ = a.load("shop")
	if !slices.Equal(state.Containers["web"], []string{"shop-web-2"}) {
		t.Fatalf("endDeploy lost live container shop-web-2: %v", state.Containers)
	}

	fakeCommand(t, "docker", `case "$*" in
"network ls"*)
	;;
"inspect -f"*moin-traefik*)
	exit 1
	;;
compose*"up -d --remove-orphans"*)
	echo "up failed" >&2
	exit 1
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`)

	a.endDeploy(t.Context(), "shop", 3)
	state, _ = a.load("shop")
	if !slices.Equal(state.Containers["web"], []string{"shop-web-2"}) {
		t.Fatalf("failed endDeploy cleared state.Containers: %v", state.Containers)
	}

	fakeCommand(t, "docker", `case "$*" in
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False --filter status=running")
	echo "cid-1"
	;;
"inspect -f {{.Name}} cid-1")
	echo "/shop-web-1"
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`)

	if err := a.syncLiveContainers(t.Context(), "shop", detected); err != nil {
		t.Fatalf("syncLiveContainers default: %v", err)
	}
	state, _ = a.load("shop")
	if state.Containers != nil {
		t.Fatalf("state.Containers = %v, want nil for default container", state.Containers)
	}
}

func TestEndDeployCleansExtraSwapContainers(t *testing.T) {
	fastSwapTimers(t)
	prev := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
	next := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:2"}}}
	detected := protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}
	a, _ := setupSwapFixture(t, prev, next, detected, App{Current: 2, Containers: map[string][]string{"web": {"shop-web-2"}}})

	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
echo "$*" >> "$dir/calls.log"
case "$*" in
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False")
	printf "cid-old\ncid-new\n"
	;;
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False --filter status=running")
	echo "cid-new"
	;;
"inspect -f {{.Name}} cid-old")
	echo "/shop-web-1"
	;;
"inspect -f {{.Name}} cid-new")
	echo "/shop-web-2"
	;;
"inspect -f"*moin-traefik*)
	exit 1
	;;
"stop cid-old"|"rm -f cid-old")
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`)

	a.endDeploy(t.Context(), "shop", 2)
	callsRaw, err := os.ReadFile(filepath.Join(bin, "calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	calls := string(callsRaw)
	if !strings.Contains(calls, "stop cid-old") || !strings.Contains(calls, "rm -f cid-old") {
		t.Fatalf("endDeploy did not remove stale swap container; calls:\n%s", calls)
	}
	if strings.Contains(calls, "stop cid-new") || strings.Contains(calls, "rm -f cid-new") {
		t.Fatalf("endDeploy touched live swap container; calls:\n%s", calls)
	}
	state, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(state.Containers["web"], []string{"shop-web-2"}) {
		t.Fatalf("state.Containers = %v, want web=[shop-web-2]", state.Containers)
	}
}

func TestInspectNewContainerKinderbuchError(t *testing.T) {
	fakeCommand(t, "docker", `echo "only-one-field"`)
	a := newApps(t.TempDir())
	_, _, err := a.inspectNewContainer(t.Context(), "cid-1")
	if err == nil || !strings.Contains(err.Error(), "Docker gave an answer") || !strings.Contains(err.Error(), "cannot read. Deploy again") {
		t.Fatalf("inspectNewContainer err = %v, want Kinderbuch error", err)
	}
}

func TestStartPreviousAgainRunsWithCancelledContext(t *testing.T) {
	prev := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
	next := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:2"}}}
	detected := protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}
	a, d := setupSwapFixture(t, prev, next, detected, App{Current: 1})

	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
echo "$*" >> "$dir/calls.log"
case "$*" in
"network ls"*)
	;;
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False --filter status=running")
	echo "cid-1"
	;;
"inspect -f {{.Name}} cid-1")
	echo "/shop-web-1"
	;;
"inspect -f"*moin-traefik*)
	exit 1
	;;
compose*"up -d --remove-orphans")
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := a.startPreviousAgain(ctx, d, 1, errors.New("start failed"))
	if err == nil || !strings.Contains(err.Error(), "v1 is running again") {
		t.Fatalf("startPreviousAgain with cancelled ctx = %v, want v1 running again", err)
	}
	callsRaw, readErr := os.ReadFile(filepath.Join(bin, "calls.log"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !strings.Contains(string(callsRaw), "up -d --remove-orphans") {
		t.Fatalf("rollback did not start previous deploy; calls:\n%s", callsRaw)
	}
	body, readErr := os.ReadFile(a.routesFile("shop"))
	if readErr != nil || !strings.Contains(string(body), "http://shop-web-1:8080") {
		t.Fatalf("routes after cancelled rollback = %q, %v", body, readErr)
	}
}

func TestEndDeployCurrentReconnectsProxyAndSyncsContainers(t *testing.T) {
	fastSwapTimers(t)
	prev := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
	next := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:2"}}}
	detected := protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}
	a, _ := setupSwapFixture(t, prev, next, detected, App{Current: 2})

	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
echo "$*" >> "$dir/calls.log"
case "$*" in
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False --filter status=running")
	echo "cid-2"
	;;
"inspect -f {{.Name}} cid-2")
	echo "/shop-web-2"
	;;
"inspect -f"*moin-traefik*)
	echo "moin-proxy "
	;;
"network ls --format {{.Name}}")
	printf "moin-proxy\nshop_default\n"
	;;
"network connect shop_default moin-traefik")
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`)

	a.endDeploy(t.Context(), "shop", 2)
	callsRaw, err := os.ReadFile(filepath.Join(bin, "calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(callsRaw), "network connect shop_default moin-traefik") {
		t.Fatalf("endDeploy did not reconnect proxy; calls:\n%s", callsRaw)
	}
	state, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(state.Containers["web"], []string{"shop-web-2"}) {
		t.Fatalf("state.Containers = %v, want web=[shop-web-2]", state.Containers)
	}
	body, err := os.ReadFile(a.routesFile("shop"))
	if err != nil || !strings.Contains(string(body), "http://shop-web-2:8080") {
		t.Fatalf("routes after endDeploy = %q, %v", body, err)
	}
}

func TestEndDeployKeepsBothContainersWhenProxyUnconfirmed(t *testing.T) {
	fastSwapTimers(t)
	routedWait = 40 * time.Millisecond
	routedTick = 5 * time.Millisecond
	probeProxyRoute = func(context.Context, string) bool { return false }

	prev := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
	next := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:2"}}}
	detected := protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}
	a, _ := setupSwapFixture(t, prev, next, detected, App{Current: 2, Containers: map[string][]string{"web": {"shop-web-2"}}})
	writeDeploy(t, a.deployDir("shop", 2), deployJSON{
		Detected: detected,
		Deploy:   &DeployRecord{Number: 2, Status: deployRunning},
	})

	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
echo "$*" >> "$dir/calls.log"
case "$*" in
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False")
	printf "cid-old\ncid-new\n"
	;;
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False --filter status=running")
	if [ -f "$dir/stopped-old" ]; then
		echo "cid-new"
	else
		printf "cid-old\ncid-new\n"
	fi
	;;
"inspect -f {{.Name}} cid-old")
	echo "/shop-web-1"
	;;
"inspect -f {{.Name}} cid-new")
	echo "/shop-web-2"
	;;
"inspect -f"*moin-traefik*)
	exit 1
	;;
"stop cid-old")
	touch "$dir/stopped-old"
	;;
"rm -f cid-old")
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`)

	a.endDeploy(t.Context(), "shop", 2)
	callsRaw, _ := os.ReadFile(filepath.Join(bin, "calls.log"))
	calls := string(callsRaw)
	if strings.Contains(calls, "stop cid-old") || strings.Contains(calls, "rm -f cid-old") {
		t.Fatalf("endDeploy stopped or removed cid-old while proxy was unconfirmed; calls:\n%s", calls)
	}
	state, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(state.Containers["web"], []string{"shop-web-2"}) {
		t.Fatalf("state.Containers = %v, want web=[shop-web-2]", state.Containers)
	}
	if a.record("shop", 2).Status != deployRunning || a.deploying("shop") != 2 {
		t.Fatalf("deploy record not kept recoverable: status=%q deploying=%d", a.record("shop", 2).Status, a.deploying("shop"))
	}

	probeProxyRoute = func(context.Context, string) bool { return true }
	a.endDeploy(t.Context(), "shop", 2)
	callsRaw, err = os.ReadFile(filepath.Join(bin, "calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	calls = string(callsRaw)
	if !strings.Contains(calls, "stop cid-old") || !strings.Contains(calls, "rm -f cid-old") {
		t.Fatalf("retry endDeploy did not remove stale swap container; calls:\n%s", calls)
	}
	state, err = a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(state.Containers["web"], []string{"shop-web-2"}) {
		t.Fatalf("state.Containers after retry = %v, want web=[shop-web-2]", state.Containers)
	}
	if a.record("shop", 2).Status != deployOK || a.deploying("shop") != 0 {
		t.Fatalf("deploy record not finished after retry: status=%q deploying=%d", a.record("shop", 2).Status, a.deploying("shop"))
	}
}

func TestSyncLiveContainersKeepsExistingOnDockerError(t *testing.T) {
	cases := []struct {
		name   string
		script string
	}{
		{
			name:   "docker ps fails",
			script: "echo 'docker daemon down' >&2\nexit 1\n",
		},
		{
			name: "zero running containers",
			script: `case "$*" in
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False --filter status=running")
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`,
		},
		{
			name: "docker inspect fails",
			script: `case "$*" in
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False --filter status=running")
	echo "cid-2"
	;;
"inspect -f {{.Name}} cid-2")
	echo "inspect failed" >&2
	exit 1
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`,
		},
	}

	prev := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
	detected := protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := setupSwapFixture(t, prev, prev, detected, App{
				Current:    1,
				Containers: map[string][]string{"web": {"shop-web-2"}},
			})
			fakeCommand(t, "docker", tc.script)
			if err := a.syncLiveContainers(t.Context(), "shop", detected); err != nil {
				t.Fatalf("syncLiveContainers: %v", err)
			}
			state, err := a.load("shop")
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(state.Containers["web"], []string{"shop-web-2"}) {
				t.Fatalf("state.Containers = %v, want web=[shop-web-2]", state.Containers)
			}
		})
	}
}

func TestScaleAfterSwapRoutesActualContainers(t *testing.T) {
	cases := []struct {
		name string
		web  map[string]any
	}{
		{
			name: "scale 2 after swap",
			web:  map[string]any{"image": "shop:2", "scale": 2},
		},
		{
			name: "deploy replicas 2 after swap",
			web:  map[string]any{"image": "shop:2", "deploy": map[string]any{"replicas": 2}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fastSwapTimers(t)
			prev := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
			next := map[string]any{"services": map[string]any{"web": tc.web}}
			detected := protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}
			a, d := setupSwapFixture(t, prev, next, detected, App{
				Current:    1,
				Containers: map[string][]string{"web": {"shop-web-2"}},
			})

			fakeCommand(t, "docker", `case "$*" in
"network ls"*)
	;;
compose*"up -d --remove-orphans"*)
	;;
compose*"ps --status running -q web")
	printf "cid-2\ncid-3\n"
	;;
"inspect -f {{if .State.Health}}yes{{else}}no{{end}} cid-2")
	echo "yes"
	;;
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False --filter status=running")
	printf "cid-3\ncid-2\n"
	;;
"inspect -f {{.Name}} cid-2")
	echo "/shop-web-2"
	;;
"inspect -f {{.Name}} cid-3")
	echo "/shop-web-3"
	;;
"inspect -f"*moin-traefik*)
	exit 1
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`)

			if err := a.startDeploy(t.Context(), nil, d); err != nil {
				t.Fatalf("startDeploy: %v", err)
			}
			state, err := a.load("shop")
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(state.Containers["web"], []string{"shop-web-2", "shop-web-3"}) {
				t.Fatalf("state.Containers = %v, want web=[shop-web-2 shop-web-3]", state.Containers)
			}
			body, err := os.ReadFile(a.routesFile("shop"))
			if err != nil {
				t.Fatal(err)
			}
			text := string(body)
			if !strings.Contains(text, "http://shop-web-2:8080") || !strings.Contains(text, "http://shop-web-3:8080") {
				t.Fatalf("routes missing scaled containers:\n%s", text)
			}
			if strings.Contains(text, "http://shop-web-1:8080") {
				t.Fatalf("routes still pointed at nonexistent shop-web-1:\n%s", text)
			}
		})
	}
}

func TestRecoverDeploysKeepsScaledReplicasAfterSwap(t *testing.T) {
	cases := []struct {
		name string
		web  map[string]any
	}{
		{
			name: "scale 2",
			web:  map[string]any{"image": "shop:2", "scale": 2},
		},
		{
			name: "deploy replicas 2",
			web:  map[string]any{"image": "shop:2", "deploy": map[string]any{"replicas": 2}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fastSwapTimers(t)
			prev := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
			next := map[string]any{"services": map[string]any{"web": tc.web}}
			detected := protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}
			a, _ := setupSwapFixture(t, prev, next, detected, App{
				Current:    2,
				Containers: map[string][]string{"web": {"shop-web-2"}},
			})
			writeDeploy(t, a.deployDir("shop", 2), deployJSON{
				Detected: detected,
				Deploy:   &DeployRecord{Number: 2, Status: deployRunning},
			})

			bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
echo "$*" >> "$dir/calls.log"
case "$*" in
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False --filter status=running")
	printf "cid-2\ncid-3\n"
	;;
"ps -aq --filter label=com.docker.compose.project=shop --filter label=com.docker.compose.service=web --filter label=com.docker.compose.oneoff=False")
	printf "cid-2\ncid-3\n"
	;;
"inspect -f {{.Name}} cid-2")
	echo "/shop-web-2"
	;;
"inspect -f {{.Name}} cid-3")
	echo "/shop-web-3"
	;;
"inspect -f"*moin-traefik*)
	exit 1
	;;
*)
	echo "unexpected docker call: $*" >&2
	exit 1
	;;
esac
`)

			a.recoverDeploys(t.Context())
			callsRaw, err := os.ReadFile(filepath.Join(bin, "calls.log"))
			if err != nil {
				t.Fatal(err)
			}
			calls := string(callsRaw)
			if strings.Contains(calls, "stop ") || strings.Contains(calls, "rm ") {
				t.Fatalf("recoverDeploys deleted healthy scaled replica; calls:\n%s", calls)
			}
			state, err := a.load("shop")
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(state.Containers["web"], []string{"shop-web-2", "shop-web-3"}) {
				t.Fatalf("state.Containers = %v, want web=[shop-web-2 shop-web-3]", state.Containers)
			}
			if a.record("shop", 2).Status != deployOK {
				t.Fatalf("deploy status = %q, want %q", a.record("shop", 2).Status, deployOK)
			}
			body, err := os.ReadFile(a.routesFile("shop"))
			if err != nil {
				t.Fatal(err)
			}
			text := string(body)
			if !strings.Contains(text, "http://shop-web-2:8080") || !strings.Contains(text, "http://shop-web-3:8080") {
				t.Fatalf("routes missing scaled replicas:\n%s", text)
			}
		})
	}
}

func TestStartJoinsNetworksBeforeTheContainersRun(t *testing.T) {
	compose := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
	detected := protocol.Detected{Service: "web", Port: 8080}
	a, d := setupSwapFixture(t, compose, compose, detected, App{Current: 1})
	d.networks = []Network{{Name: "shared"}}
	bin := fakeCommand(t, "docker", `echo "$*" >> "$(dirname "$0")/calls"
case "$*" in
"ps -a"*) echo "shop-web-1 web" ;;
*"ps --status running -q web") echo "cid-1" ;;
*"State.Health"*) echo "yes" ;;
esac
`)
	if err := a.start(t.Context(), d, false); err != nil {
		t.Fatalf("start: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(bin, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	calls := string(body)
	create := strings.Index(calls, "network create")
	connect := strings.Index(calls, "network connect")
	up := strings.Index(calls, " --wait ")
	if create < 0 || connect < create || up < connect {
		t.Fatalf("want network create, connect, then up:\n%s", calls)
	}
}

func TestDeployWithATakenDomainStartsThePreviousVersionAgain(t *testing.T) {
	compose := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1", "ports": []any{"9000:9000"}}}}
	detected := protocol.Detected{Service: "web", Port: 8080}
	a, d := setupSwapFixture(t, compose, compose, detected, App{Current: 1})
	taken := []Domain{{Domain: "shop.example.com"}}
	if err := writeState(a.appFile("other"), App{Current: 1, Domains: taken}); err != nil {
		t.Fatal(err)
	}
	d.manifest = &preparedManifest{domains: taken}
	bin := fakeCommand(t, "docker", `echo "$*" >> "$(dirname "$0")/calls"
case "$*" in
*"ps --status running -q web") echo "cid-1" ;;
*"State.Health"*) echo "yes" ;;
esac
`)
	err := a.startDeploy(t.Context(), nil, d)
	if err == nil || !strings.Contains(err.Error(), "belongs to other") || !strings.Contains(err.Error(), "v1 is running again") {
		t.Fatalf("err = %v, want the domain refused and v1 back", err)
	}
	if a.current("shop") != 1 {
		t.Fatalf("current = %d, want 1", a.current("shop"))
	}
	calls, err := os.ReadFile(filepath.Join(bin, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), a.composeJSON("shop")) {
		t.Fatalf("v1 was not started again:\n%s", calls)
	}
}

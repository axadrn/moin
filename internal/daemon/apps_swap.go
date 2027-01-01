package daemon

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

const stopContainerTimeout = 2 * time.Minute

var (
	drainCap  = 10 * time.Second
	drainTick = 200 * time.Millisecond
	swapWait  = waitTimeout
	procRoot  = "/proc"
)

func (a *apps) canSwap(ctx context.Context, d *deployRun, previous int, restart bool) (string, string, bool) {
	app := d.start.App
	if previous == 0 || a.stoppedOnPurpose(app) {
		return "", "", false
	}
	if reason := a.swapBlocker(d, previous, restart); reason != "" {
		return "", reason, false
	}
	main := d.detected.Service
	ids, err := a.serviceContainers(ctx, app, main, "running")
	if err != nil {
		return "", "cannot check running containers", false
	}
	if len(ids) != 1 {
		return "", fmt.Sprintf("expected 1 running container for %s, found %d", main, len(ids)), false
	}
	return ids[0], "", true
}

func (a *apps) swapBlocker(d *deployRun, previous int, restart bool) string {
	app := d.start.App
	switch {
	case !needsProxy(d.detected):
		return "no web routes"
	case len(d.detected.ServiceDomains) > 0:
		return "domains on multiple services"
	case a.changesNetworks(app, d.composeJSON, d.detected):
		return "networks changed"
	case len(d.networks) > 0 || len(a.networkList(app)) > 0:
		return "shared networks"
	}
	state, err := a.load(app)
	if err != nil {
		return "cannot read app state"
	}
	prevDir := a.deployDir(app, previous)
	prevConfig, err := readJSON(filepath.Join(prevDir, "compose.json"))
	if err != nil {
		return "previous compose file is missing"
	}
	nextConfig, err := readJSON(d.composeJSON)
	if err != nil {
		return "compose file is missing"
	}
	prevServices, _ := prevConfig["services"].(map[string]any)
	nextServices, _ := nextConfig["services"].(map[string]any)
	main := d.detected.Service
	mainSvc, ok := nextServices[main].(map[string]any)
	if !ok {
		return "main service missing"
	}
	if a.live(app).Service != main {
		return "main service changed"
	}
	if _, ok := prevServices[main]; !ok {
		return "main service changed"
	}
	if reason := mainSwapBlocker(mainSvc); reason != "" {
		return reason
	}
	if len(nextServices) > 1 {
		if reason := multiServiceSwapBlocker(prevDir, d.dir, prevConfig, nextConfig, main, state, restart); reason != "" {
			return reason
		}
	}
	return otherServicesBlocker(prevServices, nextServices, main)
}

func multiServiceSwapBlocker(prevDir, nextDir string, prevConfig, nextConfig map[string]any, main string, state App, restart bool) string {
	if restart {
		return "restarting multiple services"
	}
	if state.NeedsRestart {
		return "pending changes affect multiple services"
	}
	if !sameDeployEnv(prevDir, nextDir) {
		return ".env changed with multiple services"
	}
	if usesDeployVar(nextConfig, main) {
		return "another service uses " + protocol.CommitVar + " or " + protocol.TagVar
	}
	for _, key := range []string{"volumes", "configs", "secrets"} {
		if !reflect.DeepEqual(prevConfig[key], nextConfig[key]) {
			return key + " changed"
		}
	}
	return ""
}

func sameDeployEnv(prevDir, nextDir string) bool {
	prev, prevErr := readEnvFile(filepath.Join(prevDir, ".env"))
	next, nextErr := readEnvFile(filepath.Join(nextDir, ".env"))
	for _, err := range []error{prevErr, nextErr} {
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	delete(prev, protocol.CommitVar)
	delete(next, protocol.CommitVar)
	delete(prev, protocol.TagVar)
	delete(next, protocol.TagVar)
	return maps.Equal(prev, next)
}

func usesDeployVar(config map[string]any, except string) bool {
	services, _ := config["services"].(map[string]any)
	used := false
	for name, service := range services {
		if name == except {
			continue
		}
		walkStrings(service, func(text string) {
			names := neededVariables(text)
			used = used || slices.Contains(names, protocol.CommitVar) || slices.Contains(names, protocol.TagVar)
		})
	}
	return used
}

func mainSwapBlocker(service map[string]any) string {
	if ports, _ := service["ports"].([]any); len(ports) > 0 {
		return "main service uses host ports"
	}
	if name, _ := service["container_name"].(string); name != "" {
		return "main service sets container_name"
	}
	if mode, _ := service["network_mode"].(string); mode != "" {
		return "main service sets network_mode"
	}
	if scale, ok := numberField(service["scale"]); ok && scale != 1 {
		return "main service has scale other than 1"
	}
	if deploy, _ := service["deploy"].(map[string]any); deploy != nil {
		if replicas, ok := numberField(deploy["replicas"]); ok && replicas != 1 {
			return "main service has deploy.replicas other than 1"
		}
	}
	return ""
}

func numberField(value any) (int, bool) {
	switch number := value.(type) {
	case float64:
		return int(number), true
	case int:
		return number, true
	}
	return 0, false
}

func isSingleReplica(service map[string]any) bool {
	if raw := service["scale"]; raw != nil {
		scale, ok := numberField(raw)
		if !ok || scale != 1 {
			return false
		}
	}
	deploy, _ := service["deploy"].(map[string]any)
	raw := deploy["replicas"]
	if raw == nil {
		return true
	}
	replicas, ok := numberField(raw)
	return ok && replicas == 1
}

func otherServicesBlocker(prevServices, nextServices map[string]any, main string) string {
	for _, name := range slices.Sorted(maps.Keys(prevServices)) {
		if name == main {
			continue
		}
		if _, ok := nextServices[name]; !ok {
			return "service " + name + " removed"
		}
	}
	for _, name := range slices.Sorted(maps.Keys(nextServices)) {
		if name == main {
			continue
		}
		svc := nextServices[name]
		prevSvc, ok := prevServices[name]
		if !ok {
			return "service " + name + " added"
		}
		if !reflect.DeepEqual(prevSvc, svc) {
			return "service " + name + " changed"
		}
		if dependsOnService(svc, main) {
			return "service " + name + " depends on " + main
		}
	}
	return ""
}

func dependsOnService(svc any, target string) bool {
	fields, _ := svc.(map[string]any)
	switch deps := fields["depends_on"].(type) {
	case map[string]any:
		_, ok := deps[target]
		return ok
	case []any:
		return slices.ContainsFunc(deps, func(dep any) bool {
			name, _ := dep.(string)
			return name == target
		})
	}
	return false
}

func (a *apps) swapStart(ctx context.Context, d *deployRun, oldID string) error {
	app := d.start.App
	main := d.detected.Service
	a.removeOtherContainers(ctx, app, main, oldID)
	err := a.upApp(ctx, app, d.composeJSON, d.detected, d.networks, d.logf, "up", "-d", "--no-recreate", "--no-deps", "--scale", main+"=2", main)
	if err != nil {
		a.cleanupOtherContainers(ctx, app, main, oldID)
		return fmt.Errorf("start: %w", err)
	}
	newID, err := a.findNewContainer(ctx, app, main, oldID)
	if err != nil {
		a.cleanupOtherContainers(ctx, app, main, oldID)
		return err
	}
	newName, hasHealth, err := a.inspectNewContainer(ctx, newID)
	if err != nil {
		a.removeContainer(ctx, newID)
		return err
	}
	if err := a.waitSwapHealthy(ctx, newID, main, d.detected.Port, hasHealth); err != nil {
		d.logf("last logs of %s:", main)
		_ = a.run(ctx, d.logf, nil, "logs", "--tail", "20", newID)
		a.removeContainer(ctx, newID)
		return err
	}
	if err := a.connectProxy(ctx); err != nil {
		a.removeContainer(ctx, newID)
		return fmt.Errorf("connect the proxy: %w", err)
	}
	removeNew, err := a.switchSwapRoutes(ctx, d, newName)
	if err != nil {
		if removeNew {
			a.removeContainer(ctx, newID)
		}
		return err
	}
	if err := a.settleManifest(ctx, app, d.start.Number, d.oldNetworks); err != nil {
		d.logf("apply %s: %s", manifestFileName(), err)
	}
	a.stopOldSwapContainer(ctx, oldID, d.detected.Port, d.logf)
	return nil
}

func (a *apps) switchSwapRoutes(ctx context.Context, d *deployRun, newName string) (bool, error) {
	app := d.start.App
	prevState, err := a.load(app)
	if err != nil {
		return true, err
	}
	if err := a.markDeployLive(d, map[string][]string{d.detected.Service: {newName}}); err != nil {
		return true, err
	}
	if err := a.writeRoutes(app); err != nil {
		return a.rollbackSwapRoutes(ctx, app, prevState, "write the routes of the proxy", err)
	}
	if err := a.waitRouted(ctx, app); err != nil {
		return a.rollbackSwapRoutes(ctx, app, prevState, "switch the proxy to the new container", err)
	}
	return false, nil
}

func (a *apps) rollbackSwapRoutes(ctx context.Context, app string, prevState App, action string, cause error) (bool, error) {
	if restoreErr := a.restoreSwapState(app, prevState); restoreErr != nil {
		return false, fmt.Errorf("%s: %w; restoring the old route failed: %v", action, cause, restoreErr)
	}
	rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), routedWait)
	defer cancel()
	if confirmErr := a.waitRouted(rollbackCtx, app); confirmErr != nil {
		return false, fmt.Errorf("%s: %w; kept both containers running because the old route was not confirmed", action, cause)
	}
	return true, fmt.Errorf("%s: %w", action, cause)
}

func (a *apps) restoreSwapState(app string, prevState App) error {
	err := a.change(app, func(state *App) error {
		state.Current = prevState.Current
		state.Containers = prevState.Containers
		state.NeedsRestart = prevState.NeedsRestart
		state.PendingChanges = prevState.PendingChanges
		state.PendingCount = prevState.PendingCount
		state.Domains = prevState.Domains
		state.Networks = prevState.Networks
		state.Follow = prevState.Follow
		return nil
	})
	if err != nil {
		return err
	}
	return a.writeRoutes(app)
}

func (a *apps) stopOldSwapContainer(ctx context.Context, oldID string, port int, logf func(string, ...any)) {
	a.waitDrained(ctx, oldID, port, logf)
	base := context.WithoutCancel(ctx)
	stopCtx, stopCancel := context.WithTimeout(base, stopContainerTimeout)
	defer stopCancel()
	if _, err := a.output(stopCtx, "docker", "stop", oldID); err != nil {
		logf("stop old container: %s", err)
	}
	rmCtx, rmCancel := context.WithTimeout(base, 30*time.Second)
	defer rmCancel()
	if _, err := a.output(rmCtx, "docker", "rm", "-f", oldID); err != nil {
		logf("remove old container: %s", err)
	}
}

func (a *apps) waitDrained(ctx context.Context, oldID string, port int, logf func(string, ...any)) {
	if port <= 0 {
		return
	}
	pid := a.proxyPID(ctx)
	if pid == 0 {
		return
	}
	ips := a.containerIPs(ctx, oldID)
	if len(ips) == 0 {
		return
	}
	waitProcDrained(ctx, pid, ips, port, logf)
}

func (a *apps) proxyPID(ctx context.Context) int {
	out, err := a.output(ctx, "docker", "inspect", "-f", "{{.State.Pid}}", proxyName)
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

func (a *apps) containerIPs(ctx context.Context, id string) []netip.Addr {
	out, err := a.output(ctx, "docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}} {{.GlobalIPv6Address}} {{end}}", id)
	if err != nil {
		return nil
	}
	var ips []netip.Addr
	for _, field := range strings.Fields(out) {
		addr, err := netip.ParseAddr(field)
		if err != nil {
			continue
		}
		ips = append(ips, addr.Unmap())
	}
	return ips
}

func waitProcDrained(ctx context.Context, pid int, ips []netip.Addr, port int, logf func(string, ...any)) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	deadline := time.Now().Add(drainCap)
	clearChecks := 0
	for {
		active, ok := activeConnectionsTo(pid, ips, port)
		if !ok {
			return
		}
		if active == 0 {
			clearChecks++
		} else {
			clearChecks = 0
		}
		if clearChecks >= 2 {
			return
		}
		if time.Now().After(deadline) {
			logf("stopping the old container after %s with %d open connection(s)", drainCap.Round(time.Second), active)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(drainTick):
		}
	}
}

func activeConnectionsTo(pid int, ips []netip.Addr, port int) (int, bool) {
	dir := filepath.Join(procRoot, strconv.Itoa(pid), "net")
	total := 0
	readable := false
	for _, name := range []string{"tcp", "tcp6"} {
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		readable = true
		total += countProcTCPMatches(string(body), ips, port)
	}
	return total, readable
}

func countProcTCPMatches(body string, ips []netip.Addr, port int) int {
	count := 0
	lines := strings.Split(body, "\n")
	for _, line := range lines[1:] {
		addr, remPort, state, ok := parseProcTCPLine(line)
		if !ok || remPort != port {
			continue
		}
		if (state == "01" || state == "02") && slices.Contains(ips, addr) {
			count++
		}
	}
	return count
}

func parseProcTCPLine(line string) (netip.Addr, int, string, bool) {
	fields := strings.Fields(line)
	if len(fields) < 4 {
		return netip.Addr{}, 0, "", false
	}
	hexIP, hexPort, ok := strings.Cut(fields[2], ":")
	if !ok {
		return netip.Addr{}, 0, "", false
	}
	port, err := strconv.ParseUint(hexPort, 16, 16)
	if err != nil {
		return netip.Addr{}, 0, "", false
	}
	addr, ok := parseProcHexIP(hexIP)
	if !ok {
		return netip.Addr{}, 0, "", false
	}
	return addr, int(port), fields[3], true
}

func parseProcHexIP(hexIP string) (netip.Addr, bool) {
	if len(hexIP) == 8 {
		v, err := strconv.ParseUint(hexIP, 16, 32)
		if err != nil {
			return netip.Addr{}, false
		}
		var b [4]byte
		binary.NativeEndian.PutUint32(b[:], uint32(v))
		return netip.AddrFrom4(b), true
	}
	if len(hexIP) != 32 {
		return netip.Addr{}, false
	}
	var b [16]byte
	for i := range 4 {
		v, err := strconv.ParseUint(hexIP[i*8:(i+1)*8], 16, 32)
		if err != nil {
			return netip.Addr{}, false
		}
		binary.NativeEndian.PutUint32(b[i*4:], uint32(v))
	}
	return netip.AddrFrom16(b).Unmap(), true
}

func (a *apps) removeContainer(ctx context.Context, id string) {
	cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	_, _ = a.output(cleanCtx, "docker", "rm", "-f", id)
}

func (a *apps) cleanupOtherContainers(ctx context.Context, app, service, keepID string) {
	cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	a.removeOtherContainers(cleanCtx, app, service, keepID)
}

func (a *apps) liveContainers(ctx context.Context, app string, detected protocol.Detected, fallback map[string][]string) map[string][]string {
	containers := map[string][]string{}
	for _, service := range domainServices(detected) {
		names, ok := a.liveContainerNames(ctx, app, service)
		if !ok {
			names = fallback[service]
		}
		if len(names) > 0 {
			containers[service] = names
		}
	}
	if len(containers) == 0 {
		return nil
	}
	return containers
}

func (a *apps) syncLiveContainers(ctx context.Context, app string, detected protocol.Detected) error {
	prev, err := a.load(app)
	if err != nil {
		return err
	}
	containers := a.liveContainers(ctx, app, detected, prev.Containers)
	return a.change(app, func(state *App) error {
		state.Containers = containers
		return nil
	})
}

func (a *apps) liveContainerNames(ctx context.Context, app, service string) ([]string, bool) {
	if service == "" {
		return nil, false
	}
	ids, err := a.serviceContainers(ctx, app, service, "running")
	if err != nil || len(ids) == 0 {
		return nil, false
	}
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		out, err := a.output(ctx, "docker", "inspect", "-f", "{{.Name}}", id)
		if err != nil {
			return nil, false
		}
		name := strings.TrimPrefix(strings.TrimSpace(out), "/")
		if name == "" {
			return nil, false
		}
		names = append(names, name)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	if len(names) == 1 && names[0] == app+"-"+service+"-1" {
		return nil, true
	}
	return names, true
}

func (a *apps) serviceContainers(ctx context.Context, app, service, status string) ([]string, error) {
	args := []string{"ps", "-aq",
		"--filter", "label=com.docker.compose.project=" + app,
		"--filter", "label=com.docker.compose.service=" + service,
		"--filter", "label=com.docker.compose.oneoff=False",
	}
	if status != "" {
		args = append(args, "--filter", "status="+status)
	}
	out, err := a.output(ctx, "docker", args...)
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

func (a *apps) removeOtherContainers(ctx context.Context, app, service, keepID string) {
	ids, err := a.serviceContainers(ctx, app, service, "")
	if err != nil {
		return
	}
	for _, id := range ids {
		if id != keepID {
			_, _ = a.output(ctx, "docker", "rm", "-f", id)
		}
	}
}

func (a *apps) findNewContainer(ctx context.Context, app, service, oldID string) (string, error) {
	ids, err := a.serviceContainers(ctx, app, service, "")
	if err != nil {
		return "", fmt.Errorf("find new container: %w", err)
	}
	for _, id := range ids {
		if id != oldID {
			return id, nil
		}
	}
	return "", fmt.Errorf("new container for %s did not start", service)
}

func (a *apps) inspectNewContainer(ctx context.Context, id string) (string, bool, error) {
	out, err := a.output(ctx, "docker", "inspect", "-f", "{{.Name}} {{if .State.Health}}yes{{else}}no{{end}}", id)
	if err != nil {
		return "", false, fmt.Errorf("check the new container: %w", err)
	}
	fields := strings.Fields(out)
	if len(fields) < 2 {
		return "", false, errors.New("Docker gave an answer " + build.Name + " cannot read. Deploy again")
	}
	name := strings.TrimPrefix(fields[0], "/")
	if name == "" {
		return "", false, errors.New("Docker gave an answer " + build.Name + " cannot read. Deploy again")
	}
	return name, fields[1] == "yes", nil
}

func (a *apps) waitSwapHealthy(ctx context.Context, id, service string, port int, hasHealth bool) error {
	if hasHealth {
		return a.waitDockerHealth(ctx, id, service)
	}
	running, err := a.stableWithin(ctx, swapWait, func() (bool, string) {
		return a.containerReady(ctx, id, port)
	})
	if err != nil {
		return err
	}
	if !running {
		return fmt.Errorf("service %s did not stay ready on port %d; see the deploy log", service, port)
	}
	return nil
}

func (a *apps) waitDockerHealth(ctx context.Context, id, service string) error {
	deadline := time.Now().Add(swapWait)
	for {
		out, err := a.output(ctx, "docker", "inspect", "-f", "{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{end}}", id)
		if err != nil {
			return fmt.Errorf("check %s health: %w", service, err)
		}
		status, health, _ := strings.Cut(strings.TrimSpace(out), " ")
		switch {
		case status == "running" && health == "healthy":
			return nil
		case health == "unhealthy":
			return fmt.Errorf("service %s is unhealthy; see the deploy log", service)
		case status == "exited" || status == "dead":
			return fmt.Errorf("service %s stopped before it was ready; see the deploy log", service)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("service %s did not become ready in time; see the deploy log", service)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(stableTick):
		}
	}
}

func (a *apps) containerReady(ctx context.Context, id string, port int) (bool, string) {
	out, err := a.output(ctx, "docker", "inspect", "-f", "{{.State.Status}} {{.RestartCount}} {{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}", id)
	if err != nil {
		return false, ""
	}
	fields := strings.Fields(out)
	if len(fields) < 3 || fields[0] != "running" {
		return false, ""
	}
	restarts := fields[1]
	for _, ip := range fields[2:] {
		if tcpReady(ctx, ip, port) {
			return true, restarts + " " + id
		}
	}
	return false, restarts + " " + id
}

func tcpReady(ctx context.Context, ip string, port int) bool {
	if port <= 0 {
		return false
	}
	dialer := net.Dialer{Timeout: time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

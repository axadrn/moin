package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

const (
	proxyImage       = "traefik:v3.8.3"
	routeProbeHost   = ourName + ".invalid"
	routeProbePrefix = "/." + ourName + "-route/"
)

var (
	proxyPorts      = []string{"80", "443"}
	routedWait      = 30 * time.Second
	routedTick      = 100 * time.Millisecond
	probeProxyRoute func(ctx context.Context, marker string) bool
)

func setDomains(app string, detected protocol.Detected, domains *protocol.Domains) (protocol.Detected, error) {
	if domains == nil {
		domains = &protocol.Domains{}
	}
	detected.Domains = slices.Clone(domains.Domains)
	detected.ServiceDomains = nil
	for service, list := range domains.Services {
		if service == detected.Service {
			detected.Domains = append(detected.Domains, list...)
			continue
		}
		if detected.ServiceDomains == nil {
			detected.ServiceDomains = map[string][]string{}
		}
		detected.ServiceDomains[service] = slices.Clone(list)
	}
	seen := map[string]bool{}
	if err := cleanDomains(detected.Domains, seen); err != nil {
		return detected, err
	}
	for _, list := range detected.ServiceDomains {
		if err := cleanDomains(list, seen); err != nil {
			return detected, err
		}
	}
	detected.Instant = protocol.InstantHost(app, domains.InstantIP, domains.Instant)
	return detected, nil
}

func cleanDomains(list []string, seen map[string]bool) error {
	for index, domain := range list {
		domain = strings.ToLower(strings.TrimSpace(domain))
		if !protocol.ValidDomain(domain) {
			return fmt.Errorf("%q is not a domain name", domain)
		}
		if seen[domain] {
			return fmt.Errorf("%s is there twice", domain)
		}
		seen[domain] = true
		list[index] = domain
	}
	return nil
}

type routes struct {
	service string
	router  string
	domains []string
	instant string
	servers []string
	users   []string
}

func appRoutes(app string, detected protocol.Detected, services map[string]any, users []string, containers map[string][]string) []routes {
	list := []routes{}
	if len(detected.Domains) > 0 || detected.Instant != "" {
		service, _ := services[detected.Service].(map[string]any)
		list = append(list, routes{
			service: detected.Service,
			router:  app,
			domains: detected.Domains,
			instant: detected.Instant,
			servers: servers(app, detected.Service, service, detected.Port, containers[detected.Service]),
			users:   users,
		})
	}
	for _, other := range slices.Sorted(maps.Keys(detected.ServiceDomains)) {
		service, _ := services[other].(map[string]any)
		list = append(list, routes{
			service: other,
			router:  app + "_svc_" + other,
			domains: detected.ServiceDomains[other],
			servers: servers(app, other, service, servicePort("", service), containers[other]),
			users:   users,
		})
	}
	return list
}

func servers(name, service string, fields map[string]any, port int, containers []string) []string {
	if urls := containerURLs(containers, port); len(urls) > 0 {
		return urls
	}
	if container, _ := fields["container_name"].(string); container != "" {
		return []string{fmt.Sprintf("http://%s:%d", container, port)}
	}
	count := 1
	deploy, _ := fields["deploy"].(map[string]any)
	if replicas, ok := deploy["replicas"].(float64); ok {
		count = int(replicas)
	}
	if scale, ok := fields["scale"].(float64); ok {
		count = int(scale)
	}
	count = max(count, 1)
	list := []string{}
	for number := 1; number <= count; number++ {
		list = append(list, fmt.Sprintf("http://%s-%s-%d:%d", name, service, number, port))
	}
	return list
}

func containerURLs(containers []string, port int) []string {
	list := make([]string, 0, len(containers))
	for _, container := range containers {
		if container = strings.TrimPrefix(container, "/"); container != "" {
			list = append(list, fmt.Sprintf("http://%s:%d", container, port))
		}
	}
	return list
}

func routesMap(list []routes) map[string]any {
	routers, middlewares, services, transports := map[string]any{}, map[string]any{}, map[string]any{}, map[string]any{}
	for _, item := range list {
		item.add(routers, middlewares, services, transports)
	}
	httpMap := map[string]any{
		"routers":           routers,
		"services":          services,
		"serversTransports": transports,
	}
	if len(middlewares) > 0 {
		httpMap["middlewares"] = middlewares
	}
	return httpMap
}

func routesYAML(list []routes) ([]byte, error) {
	return yaml.Marshal(map[string]any{"http": routesMap(list)})
}

func (r routes) add(routers, middlewares, services, transports map[string]any) {
	name := r.router
	urls := make([]any, 0, len(r.servers))
	for _, url := range r.servers {
		urls = append(urls, map[string]any{"url": url})
	}
	transportName := name + "_swap"
	transports[transportName] = map[string]any{
		"forwardingTimeouts": map[string]any{"idleConnTimeout": "1s"},
	}
	services[name] = map[string]any{
		"loadBalancer": map[string]any{
			"servers":          urls,
			"serversTransport": transportName + "@file",
		},
	}
	auth := []string{}
	if len(r.users) > 0 {
		middlewares[name+"_auth"] = map[string]any{"basicAuth": map[string]any{"users": r.users}}
		auth = append(auth, name+"_auth")
	}
	if len(r.domains) > 0 {
		r.addDomainRouters(routers, middlewares, name, auth)
	}
	if r.instant != "" {
		routers[name+"_instant"] = router("Host(`"+r.instant+"`)", "websecure", name, auth)
	}
}

func (r routes) addDomainRouters(routers, middlewares map[string]any, name string, auth []string) {
	hosts := make([]string, 0, len(r.domains))
	for _, domain := range r.domains {
		hosts = append(hosts, "Host(`"+domain+"`)")
	}
	rule := strings.Join(hosts, " || ")
	chain := []string{}
	toApex, toWWW := wwwRedirects(r.domains)
	if len(toApex) > 0 {
		middlewares[name+"_www"] = map[string]any{"redirectRegex": map[string]any{
			"regex":       `^https?://www\.(` + strings.Join(toApex, "|") + `)(:[0-9]+)?(/.*)?$`,
			"replacement": "https://${1}${3}",
			"permanent":   true,
		}}
		chain = append(chain, name+"_www")
	}
	if len(toWWW) > 0 {
		middlewares[name+"_apex"] = map[string]any{"redirectRegex": map[string]any{
			"regex":       `^https?://(` + strings.Join(toWWW, "|") + `)(:[0-9]+)?(/.*)?$`,
			"replacement": "https://www.${1}${3}",
			"permanent":   true,
		}}
		chain = append(chain, name+"_apex")
	}
	chain = append(chain, auth...)
	routers[name] = router(rule, "websecure", name, chain)
	middlewares[name+"_https"] = map[string]any{"redirectScheme": map[string]any{"scheme": "https", "permanent": true}}
	routers[name+"_tunnel"] = router(rule, tunnelEntrypoint, name, append([]string{name + "_https"}, chain...))
}

func router(rule, entrypoint, service string, middlewares []string) map[string]any {
	router := map[string]any{"rule": rule, "entryPoints": []string{entrypoint}, "service": service}
	if len(middlewares) > 0 {
		router["middlewares"] = middlewares
	}
	return router
}

func wwwRedirects(domains []string) (toApex, toWWW []string) {
	for i, domain := range domains {
		if strings.HasPrefix(domain, "www.") {
			continue
		}
		wwwIdx := slices.Index(domains, "www."+domain)
		if wwwIdx < 0 {
			continue
		}
		if i < wwwIdx {
			toApex = append(toApex, regexp.QuoteMeta(domain))
		} else {
			toWWW = append(toWWW, regexp.QuoteMeta(domain))
		}
	}
	return toApex, toWWW
}

func (a *apps) proxyDir() string { return filepath.Join(filepath.Dir(a.dir), "traefik") }

func (a *apps) routesDir() string { return filepath.Join(filepath.Dir(a.dir), "routes") }

func (a *apps) routesFile(app string) string {
	return filepath.Join(a.routesDir(), app+".yml")
}

func routeEntrypoint() string {
	if tunnelOn() {
		return tunnelEntrypoint
	}
	return "websecure"
}

func addMarkerRoute(httpMap map[string]any, app, marker, entrypoint string) {
	routers := httpMap["routers"].(map[string]any)
	services := httpMap["services"].(map[string]any)
	serviceName := app + "_marker_svc"
	rule := "Host(`" + routeProbeHost + "`) && Path(`" + routeProbePrefix + marker + "`)"
	entry := router(rule, entrypoint, serviceName, nil)
	if entrypoint == "websecure" {
		entry["tls"] = map[string]any{}
	}
	routers[app+"_marker"] = entry
	services[serviceName] = map[string]any{"loadBalancer": map[string]any{"servers": []any{}}}
}

func (a *apps) buildRoutes(app string) ([]byte, string, error) {
	state, err := a.load(app)
	if err != nil {
		return nil, "", err
	}
	if state.Current == 0 {
		return nil, "", nil
	}
	config, err := readJSON(filepath.Join(a.deployDir(app, state.Current), "compose.json"))
	if err != nil {
		return nil, "", err
	}
	services, _ := config["services"].(map[string]any)
	saved, err := readDeploy(a.deployDir(app, state.Current))
	if err != nil {
		return nil, "", err
	}
	users, err := a.passwordUsers(app)
	if err != nil {
		return nil, "", err
	}
	list := appRoutes(app, saved.Detected, services, users, state.Containers)
	if len(list) == 0 {
		return nil, "", nil
	}
	httpMap := routesMap(list)
	base, err := yaml.Marshal(map[string]any{"http": httpMap})
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(base)
	marker := fmt.Sprintf("%x", sum[:8])
	addMarkerRoute(httpMap, app, marker, routeEntrypoint())
	body, err := yaml.Marshal(map[string]any{"http": httpMap})
	if err != nil {
		return nil, "", err
	}
	return body, marker, nil
}

func (a *apps) writeRoutes(app string) error {
	body, _, err := a.buildRoutes(app)
	if err != nil {
		return err
	}
	file := a.routesFile(app)
	if len(body) == 0 {
		return removeIfExists(file)
	}
	if existing, err := os.ReadFile(file); err == nil && bytes.Equal(existing, body) {
		return nil
	}
	return writeWholeFrom(a.tempDir(), file, body)
}

func (a *apps) waitRouted(ctx context.Context, app string) error {
	_, marker, err := a.buildRoutes(app)
	if err != nil {
		return err
	}
	if marker == "" {
		return nil
	}
	deadline := time.Now().Add(routedWait)
	for {
		if a.proxyServes(ctx, marker) {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("the proxy did not pick up the new route in time")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(routedTick):
		}
	}
}

func (a *apps) proxyServes(ctx context.Context, marker string) bool {
	if probeProxyRoute != nil {
		return probeProxyRoute(ctx, marker)
	}
	if tunnelOn() {
		ip := a.proxyIP(ctx)
		if ip == "" {
			return false
		}
		return probeRouteURL(ctx, "http://"+net.JoinHostPort(ip, tunnelPort)+routeProbePrefix+marker, false)
	}
	return probeRouteURL(ctx, "https://127.0.0.1:443"+routeProbePrefix+marker, true)
}

func (a *apps) proxyIP(ctx context.Context) string {
	out, err := a.output(ctx, "docker", "inspect", "-f", "{{with (index .NetworkSettings.Networks \""+proxyNetwork+"\")}}{{.IPAddress}}{{end}}", proxyName)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func probeRouteURL(ctx context.Context, target string, tlsSkipVerify bool) bool {
	reqCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	if err != nil {
		return false
	}
	req.Host = routeProbeHost
	transport := &http.Transport{DisableKeepAlives: true}
	if tlsSkipVerify {
		transport.TLSClientConfig = &tls.Config{ServerName: routeProbeHost, InsecureSkipVerify: true}
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusServiceUnavailable
}

func (a *apps) proxySetupLockFile() string { return a.lockFile(".proxy-setup") }

func (a *apps) inspectProxy(ctx context.Context) (string, bool) {
	running, err := a.output(ctx, "docker", "inspect", "-f", "{{.State.Running}} {{.Config.Image}} {{index .Config.Labels \""+labelMode+"\"}} {{index .Config.Labels \""+labelSetup+"\"}}", proxyName)
	return strings.TrimSpace(running), err == nil
}

func proxyHoldsDirectPorts(running string, found bool) bool {
	fields := strings.Fields(running)
	return found && len(fields) >= 3 && fields[0] == "true" && fields[2] == "direct"
}

func (a *apps) ensureProxy(ctx context.Context, locked string, logf func(string, ...any)) error {
	config, _, err := loadSecurity()
	if err != nil {
		return fmt.Errorf("the proxy stays as it is: %v", err)
	}
	mode := "direct"
	if config.TunnelToken != "" {
		mode = "tunnel"
	}
	subnets, err := a.ensureProxyNetwork(ctx)
	if err != nil {
		return err
	}
	network := "name=" + proxyNetwork + ",gw-priority=1"
	data, routesDir := a.proxyDir(), a.routesDir()
	mounts := []string{"-v", data + ":/data", "-v", routesDir + ":/routes:ro"}
	flags := proxyFlags(mode, subnets)
	setup := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(append(append([]string{network}, mounts...), flags...), "\n"))))[:12]
	want := "true " + proxyImage + " " + mode + " " + setup
	running, old := a.inspectProxy(ctx)
	if old && running == want {
		return nil
	}
	oldHoldsPorts := proxyHoldsDirectPorts(running, old)
	if err := checkDocker(ctx); err != nil {
		return err
	}
	if mode == "direct" && !oldHoldsPorts {
		if err := checkPortsFree(proxyPorts...); err != nil {
			return err
		}
	}
	if err := a.ensureProxyImage(ctx); err != nil {
		return err
	}
	for _, folder := range []string{data, routesDir} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			return err
		}
	}
	a.rewriteAllRoutes(locked, logf)
	unlock, err := fileLock(a.proxySetupLockFile())
	if err != nil {
		return err
	}
	defer unlock()
	running, old = a.inspectProxy(ctx)
	if old && running == want {
		return nil
	}
	oldHoldsPorts = proxyHoldsDirectPorts(running, old)
	if mode == "direct" && !oldHoldsPorts {
		if err := checkPortsFree(proxyPorts...); err != nil {
			return err
		}
	}
	if old {
		_, _ = a.output(ctx, "docker", "rm", "-f", proxyName)
	}
	if mode == "direct" && oldHoldsPorts {
		if err := checkPortsFree(proxyPorts...); err != nil {
			return err
		}
	}
	args := proxyRunArgs(mode, network, setup, mounts, flags, logf)
	if _, err := a.output(ctx, "docker", args...); err != nil {
		return err
	}
	return a.connectProxy(ctx)
}

func (a *apps) ensureProxyImage(ctx context.Context) error {
	if _, err := a.output(ctx, "docker", "image", "inspect", proxyImage); err == nil {
		return nil
	}
	_, err := a.output(ctx, "docker", "pull", proxyImage)
	return err
}

func (a *apps) ensureProxyNetwork(ctx context.Context) (string, error) {
	if _, err := a.output(ctx, "docker", "network", "inspect", proxyNetwork); err != nil {
		if _, err = a.output(ctx, "docker", "network", "create", proxyNetwork); err != nil {
			return "", err
		}
	}
	subnets, err := a.output(ctx, "docker", "network", "inspect", "-f", "{{range .IPAM.Config}}{{.Subnet}} {{end}}", proxyNetwork)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(subnets) == "" {
		return "", fmt.Errorf("the network %s has no subnet, so the proxy could not tell the tunnel from an app", proxyNetwork)
	}
	return strings.Join(strings.Fields(subnets), ","), nil
}

func (a *apps) rewriteAllRoutes(locked string, logf func(string, ...any)) {
	for _, app := range a.names() {
		unlock, ok := a.lockForRoutes(app, locked, logf)
		if !ok {
			continue
		}
		if err := a.writeRoutes(app); err != nil {
			logf("the routes of %s: %s", app, err)
		}
		unlock()
	}
}

func (a *apps) lockForRoutes(app, locked string, logf func(string, ...any)) (func(), bool) {
	if app == locked {
		return func() {}, true
	}
	if locked == "" {
		unlock, err := a.lockApp(app)
		if err != nil {
			logf("the routes of %s: %s", app, err)
			return nil, false
		}
		return unlock, true
	}
	return tryFileLock(a.lockFile(app))
}

func proxyRunArgs(mode, network, setup string, mounts, flags []string, logf func(string, ...any)) []string {
	args := []string{"run", "-d", "--name", proxyName, "--restart", "unless-stopped",
		"--network", network, "--label", labelMode + "=" + mode, "--label", labelSetup + "=" + setup}
	if mode == "direct" {
		logf("starting the proxy on ports 80 and 443")
		args = append(args, "-p", "80:80", "-p", "443:443")
	} else {
		logf("starting the proxy behind the Cloudflare Tunnel, with no open port")
	}
	args = append(args, mounts...)
	args = append(args, proxyImage)
	args = append(args, flags...)
	return args
}

func checkPortsFree(ports ...string) error {
	for _, port := range ports {
		if err := portFree(port); err != nil {
			return err
		}
	}
	return nil
}

const minDocker = 28

func checkDocker(ctx context.Context) error {
	out, err := exec.CommandContext(ctx, "docker", "version", "--format", "{{.Server.Version}}").Output()
	if err != nil {
		return fmt.Errorf("ask Docker for its version: %w", err)
	}
	return CheckDockerVersion(strings.TrimSpace(string(out)))
}

func CheckDockerVersion(version string) error {
	major, _, _ := strings.Cut(version, ".")
	if number, err := strconv.Atoi(major); err != nil || number < minDocker {
		return fmt.Errorf("this server runs Docker %s, and %s needs Docker %d or newer. Update Docker on the server with `curl -fsSL https://get.docker.com | sh`", version, build.Name, minDocker)
	}
	return nil
}

func portFree(port string) error {
	listener, err := net.Listen("tcp", ":"+port)
	if errors.Is(err, syscall.EADDRINUSE) {
		return fmt.Errorf("port %s of this server is taken by another program, like nginx, Apache or Caddy. Stop it, then deploy again", port)
	}
	if err == nil {
		listener.Close()
	}
	return nil
}

func proxyFlags(mode, trusted string) []string {
	flags := []string{
		"--providers.file.directory=/routes",
		"--entrypoints." + tunnelEntrypoint + ".address=:" + tunnelPort,
		"--entrypoints.web.address=:80",
		"--entrypoints.web.http.redirections.entrypoint.to=websecure",
		"--entrypoints.web.http.redirections.entrypoint.scheme=https",
		"--entrypoints.websecure.address=:443",
	}
	if trusted != "" {
		flags = append(flags, "--entrypoints."+tunnelEntrypoint+".forwardedheaders.trustedips="+trusted)
	}
	if mode == "tunnel" {
		return flags
	}
	return append(flags,
		"--entrypoints.websecure.http.tls.certresolver=le",
		"--certificatesresolvers.le.acme.httpchallenge=true",
		"--certificatesresolvers.le.acme.httpchallenge.entrypoint=web",
		"--certificatesresolvers.le.acme.storage=/data/acme.json",
	)
}

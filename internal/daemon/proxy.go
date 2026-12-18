package daemon

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"gopkg.in/yaml.v3"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

const proxyImage = "traefik:v3.6"

var domainPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

func route(app string, detected protocol.Detected, domains *protocol.Domains) (protocol.Detected, error) {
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
		if !domainPattern.MatchString(domain) {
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

func appRoutes(app, name string, detected protocol.Detected, services map[string]any, users []string) []routes {
	list := []routes{}
	if len(detected.Domains) > 0 || detected.Instant != "" {
		service, _ := services[detected.Service].(map[string]any)
		list = append(list, routes{
			service: detected.Service,
			router:  project(app),
			domains: detected.Domains,
			instant: detected.Instant,
			servers: servers(name, detected.Service, service, detected.Port),
			users:   users,
		})
	}
	for _, other := range slices.Sorted(maps.Keys(detected.ServiceDomains)) {
		service, _ := services[other].(map[string]any)
		list = append(list, routes{
			service: other,
			router:  project(app) + "-svc-" + other,
			domains: detected.ServiceDomains[other],
			servers: servers(name, other, service, servicePort("", service)),
			users:   users,
		})
	}
	return list
}

func servers(name, service string, fields map[string]any, port int) []string {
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

func routesYAML(list []routes) ([]byte, error) {
	routers, middlewares, services := map[string]any{}, map[string]any{}, map[string]any{}
	for _, item := range list {
		item.add(routers, middlewares, services)
	}
	http := map[string]any{"routers": routers, "services": services}
	if len(middlewares) > 0 {
		http["middlewares"] = middlewares
	}
	return yaml.Marshal(map[string]any{"http": http})
}

func (routes routes) add(routers, middlewares, services map[string]any) {
	name := routes.router
	urls := []any{}
	for _, url := range routes.servers {
		urls = append(urls, map[string]any{"url": url})
	}
	services[name] = map[string]any{"loadBalancer": map[string]any{"servers": urls}}
	auth := []string{}
	if len(routes.users) > 0 {
		middlewares[name+"-auth"] = map[string]any{"basicAuth": map[string]any{"users": routes.users}}
		auth = append(auth, name+"-auth")
	}
	if len(routes.domains) > 0 {
		hosts := make([]string, 0, len(routes.domains))
		for _, domain := range routes.domains {
			hosts = append(hosts, "Host(`"+domain+"`)")
		}
		rule := strings.Join(hosts, " || ")
		chain := []string{}
		if apexes := wwwApexes(routes.domains); len(apexes) > 0 {
			middlewares[name+"-www"] = map[string]any{"redirectRegex": map[string]any{
				"regex":       `^https?://www\.(` + strings.Join(apexes, "|") + `)(:[0-9]+)?(/.*)?$`,
				"replacement": "https://${1}${3}",
				"permanent":   true,
			}}
			chain = append(chain, name+"-www")
		}
		chain = append(chain, auth...)
		routers[name] = router(rule, "websecure", name, chain)
		middlewares[name+"-https"] = map[string]any{"redirectScheme": map[string]any{"scheme": "https", "permanent": true}}
		routers[name+"-tunnel"] = router(rule, tunnelEntrypoint, name, append([]string{name + "-https"}, chain...))
	}
	if routes.instant != "" {
		routers[name+"-instant"] = router("Host(`"+routes.instant+"`)", "websecure", name, auth)
	}
}

func router(rule, entrypoint, service string, middlewares []string) map[string]any {
	router := map[string]any{"rule": rule, "entryPoints": []string{entrypoint}, "service": service}
	if len(middlewares) > 0 {
		router["middlewares"] = middlewares
	}
	return router
}

func wwwApexes(domains []string) []string {
	apexes := []string{}
	for _, domain := range domains {
		if slices.Contains(domains, "www."+domain) {
			apexes = append(apexes, regexp.QuoteMeta(domain))
		}
	}
	return apexes
}

func (a *apps) proxyDir() string { return filepath.Join(filepath.Dir(a.dir), "traefik") }

func (a *apps) routesDir() string { return filepath.Join(filepath.Dir(a.dir), "routes") }

func (a *apps) routesFile(app string) string {
	return filepath.Join(a.routesDir(), app+".yml")
}

func (a *apps) writeRoutes(app string) error {
	list := []routes{}
	if current := a.current(app); current > 0 {
		config, err := readJSON(a.composeJSON(app))
		if err != nil {
			return err
		}
		services, _ := config["services"].(map[string]any)
		release, err := readRelease(a.releaseDir(app, current))
		if err != nil {
			return err
		}
		users, err := a.passwordUsers(app)
		if err != nil {
			return err
		}
		list = appRoutes(app, a.projectOf(app), release.Detected, services, users)
	}
	file := a.routesFile(app)
	if len(list) == 0 {
		err := os.Remove(file)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	body, err := routesYAML(list)
	if err != nil {
		return err
	}
	return writeWhole(file, body)
}

func (a *apps) ensureProxy(ctx context.Context, locked string, logf func(string, ...any)) error {
	mode := "direct"
	if a.proxyMode != nil {
		mode = a.proxyMode()
	}
	if mode == "" {
		_, _, err := loadSecurity(filepath.Dir(a.dir))
		return fmt.Errorf("the proxy stays as it is: %v", err)
	}
	if _, err := a.output(ctx, "docker", "network", "inspect", proxyNetwork); err != nil {
		_, err = a.output(ctx, "docker", "network", "create", proxyNetwork)
		if err != nil {
			return err
		}
	}
	subnets, err := a.output(ctx, "docker", "network", "inspect", "-f", "{{range .IPAM.Config}}{{.Subnet}} {{end}}", proxyNetwork)
	if err != nil {
		return err
	}
	if strings.TrimSpace(subnets) == "" {
		return fmt.Errorf("the network %s has no subnet, so the proxy could not tell the tunnel from an app", proxyNetwork)
	}
	network := "name=" + proxyNetwork + ",gw-priority=1"
	data := a.proxyDir()
	routesDir := a.routesDir()
	mounts := []string{"-v", data + ":/data", "-v", routesDir + ":/routes:ro"}
	flags := proxyFlags(mode, strings.Join(strings.Fields(subnets), ","))
	setup := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(append(append([]string{network}, mounts...), flags...), "\n"))))[:12]
	running, err := a.output(ctx, "docker", "inspect", "-f", "{{.State.Running}} {{.Config.Image}} {{index .Config.Labels \""+labelMode+"\"}} {{index .Config.Labels \""+labelSetup+"\"}}", proxyName)
	if err == nil && strings.TrimSpace(running) == "true "+proxyImage+" "+mode+" "+setup {
		return nil
	}
	old := err == nil
	if err := checkDocker(ctx); err != nil {
		return err
	}
	for _, folder := range []string{data, routesDir} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			return err
		}
	}
	for _, app := range a.names() {
		unlock := func() {}
		switch {
		case app == locked:
		case locked == "":
			unlock = a.lock(app)
		default:
			var ok bool
			if unlock, ok = tryFileLock(a.lockFile(app)); !ok {
				continue
			}
		}
		if err := a.writeRoutes(app); err != nil {
			logf("the routes of %s: %s", app, err)
		}
		unlock()
	}
	if old {
		_, _ = a.output(ctx, "docker", "rm", "-f", proxyName)
	}
	args := []string{"run", "-d", "--name", proxyName, "--restart", "unless-stopped",
		"--network", network, "--label", labelMode + "=" + mode, "--label", labelSetup + "=" + setup}
	if mode == "direct" {
		httpPort, httpsPort := envOr("HTTP_PORT", "80"), envOr("HTTPS_PORT", "443")
		for _, port := range []string{httpPort, httpsPort} {
			if err := portFree(port); err != nil {
				return err
			}
		}
		logf("starting the proxy on ports %s and %s", httpPort, httpsPort)
		args = append(args, "-p", httpPort+":80", "-p", httpsPort+":443")
	} else {
		logf("starting the proxy behind the Cloudflare Tunnel, with no open port")
	}
	args = append(args, mounts...)
	args = append(args, proxyImage)
	args = append(args, flags...)
	if _, err := a.output(ctx, "docker", args...); err != nil {
		return err
	}
	return a.connectProxy(ctx)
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

func (a *apps) serveWeb(ctx context.Context, app string, logf func(string, ...any)) error {
	if err := a.ensureProxy(ctx, app, logf); err != nil {
		return err
	}
	config, set, err := loadSecurity(filepath.Dir(a.dir))
	if err != nil || !set {
		return err
	}
	s := &security{apps: a, config: config}
	return setFirewall(ctx, s.rulesNow, false)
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

func envOr(key, fallback string) string {
	if value := build.Getenv(key); value != "" {
		return value
	}
	return fallback
}

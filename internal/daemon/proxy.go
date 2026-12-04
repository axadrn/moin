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

// Every server runs one Traefik container for all apps. It takes 80 and
// 443, gets certificates from Let's Encrypt and sends HTTP to HTTPS. It
// joins the network of each app it routes to (connectProxy); apps share no
// network. The proxy has no Docker access. It writes only its own
// folder, and reads the routes the daemon writes for each app, read-only
// (writeRoutes).
const proxyImage = "traefik:v3.6"

var domainPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

// route settles the domains of a deploy from the app's settings on the
// server, the only place they are set. Domains are the main service's;
// ServiceDomains the other services', by service; Instant its instant
// address.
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
	// A domain reaches one service.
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

// cleanDomains checks the domains of a list and writes them in lower case,
// in place. seen holds the domains so far.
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

// routes says how the proxy reaches one service of an app.
type routes struct {
	// service is the compose service the routes lead to.
	service string
	// router names its router, such as moin-my-app for the main service.
	router  string
	domains []string
	// instant is the instant address, "" for none, on a router of its own.
	instant string
	// servers are the addresses of the service's containers, such as
	// http://my-app-web-1:8080.
	servers []string
	// users are the lines of the app's password, user:hash, none for
	// an app without a password. Every router of the app asks for it.
	users []string
}

// appRoutes are the routes of an app that runs as the compose project
// name: the main service with its domains and instant address, another
// one with its own domains, on a router of its own and its own port.
// users are the lines of the app's password (passwordUsers).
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

// servers are the addresses of the containers of a service on its
// network, which the proxy joins: its container_name, else the names compose gives them,
// <project>-<service>-<n>, one for each of its scale or deploy.replicas.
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
	// None running answers like a stopped app: the proxy refuses a
	// service without a server, and then every app's routes.
	count = max(count, 1)
	list := []string{}
	for number := 1; number <= count; number++ {
		list = append(list, fmt.Sprintf("http://%s-%s-%d:%d", name, service, number, port))
	}
	return list
}

// routesYAML is the file of an app's routes, as the proxy reads it. It
// has no empty part: the proxy refuses a file with one, and then every
// app's routes.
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

// add adds the routers, middlewares and service of one service of an
// app. Every domain goes over HTTPS. When the app has both example.com
// and www.example.com, www redirects to example.com. An app with a
// password asks for it after that redirect.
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
				// Permanent: 301, and 308 for a method other than GET.
				"permanent": true,
			}}
			chain = append(chain, name+"-www")
		}
		chain = append(chain, auth...)
		routers[name] = router(rule, "websecure", name, chain)
		// The same routes for traffic from a Cloudflare Tunnel, which
		// arrives as HTTP on an entrypoint no port publishes. Cloudflare
		// says in X-Forwarded-Proto how the visitor came. One who came
		// over http goes to https, path and query kept.
		middlewares[name+"-https"] = map[string]any{"redirectScheme": map[string]any{"scheme": "https", "permanent": true}}
		routers[name+"-tunnel"] = router(rule, tunnelEntrypoint, name, append([]string{name + "-https"}, chain...))
	}
	if routes.instant != "" {
		routers[name+"-instant"] = router("Host(`"+routes.instant+"`)", "websecure", name, auth)
	}
}

// router is one router of the proxy. It sets no TLS of its own: one that
// did would hide the entrypoint's certresolver, and Let's Encrypt would
// never be asked for a new domain.
func router(rule, entrypoint, service string, middlewares []string) map[string]any {
	router := map[string]any{"rule": rule, "entryPoints": []string{entrypoint}, "service": service}
	if len(middlewares) > 0 {
		router["middlewares"] = middlewares
	}
	return router
}

// wwwApexes are the domains whose www. domain is in the list too, quoted
// for a regular expression.
func wwwApexes(domains []string) []string {
	apexes := []string{}
	for _, domain := range domains {
		if slices.Contains(domains, "www."+domain) {
			apexes = append(apexes, regexp.QuoteMeta(domain))
		}
	}
	return apexes
}

// proxyDir is the proxy's own folder, its certificates. It is the only
// folder the proxy writes.
func (a *apps) proxyDir() string { return filepath.Join(filepath.Dir(a.dir), "traefik") }

// routesDir holds a file for each app with an address, which only the
// daemon writes. The proxy reads it, read-only. It is not inside the
// proxy's own folder, so the proxy can't change it.
func (a *apps) routesDir() string { return filepath.Join(filepath.Dir(a.dir), "routes") }

// routesFile is the file of the app's routes.
func (a *apps) routesFile(app string) string {
	return filepath.Join(a.routesDir(), app+".yml")
}

// writeRoutes writes the routes of the app's live release, with its
// password, where the proxy reads them, and removes them when it has no
// address. The proxy sees a new file at once.
func (a *apps) writeRoutes(app string) error {
	list := []routes{}
	if current := a.current(app); current > 0 {
		config, err := readJSON(a.composeJSON(app))
		if err != nil {
			return err
		}
		services, _ := config["services"].(map[string]any)
		// A file it can't read keeps the routes as they are.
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

// ensureProxy starts the shared Traefik container when it does not run,
// runs an older image or another mode. In direct mode it takes 80 and 443;
// in tunnel mode it publishes no port and cloudflared reaches it on the
// tunnel entrypoint. MOIN_HTTP_PORT and MOIN_HTTPS_PORT move it off 80 and
// 443 for development. locked is the app whose lock the caller holds, ""
// for none.
func (a *apps) ensureProxy(ctx context.Context, locked string, logf func(string, ...any)) error {
	mode := "direct"
	if a.proxyMode != nil {
		mode = a.proxyMode()
	}
	// Without its config moin can't tell whether a tunnel brings the web.
	// The proxy stays as it is: it opens no port by mistake.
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
	// The proxy and cloudflared alone are on the proxy's network. Forwarded
	// headers count only from there: an app reaches the proxy from its own
	// network and can't fake how a visitor came.
	subnets, err := a.output(ctx, "docker", "network", "inspect", "-f", "{{range .IPAM.Config}}{{.Subnet}} {{end}}", proxyNetwork)
	if err != nil {
		return err
	}
	if strings.TrimSpace(subnets) == "" {
		return fmt.Errorf("the network %s has no subnet, so the proxy could not tell the tunnel from an app", proxyNetwork)
	}
	// Its own network is its gateway. Joining an app's network would
	// otherwise move the gateway, and Docker would drop every open
	// connection of every app.
	network := "name=" + proxyNetwork + ",gw-priority=1"
	data := a.proxyDir()
	routesDir := a.routesDir()
	// Its certificates in /data, the routes read-only: only the daemon
	// writes them.
	mounts := []string{"-v", data + ":/data", "-v", routesDir + ":/routes:ro"}
	// A proxy on an older image or with other mounts or flags is replaced,
	// so proxy updates reach every server. A label holds a hash of them.
	flags := proxyFlags(mode, strings.Join(strings.Fields(subnets), ","))
	setup := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(append(append([]string{network}, mounts...), flags...), "\n"))))[:12]
	running, err := a.output(ctx, "docker", "inspect", "-f", "{{.State.Running}} {{.Config.Image}} {{index .Config.Labels \""+labelMode+"\"}} {{index .Config.Labels \""+labelSetup+"\"}}", proxyName)
	if err == nil && strings.TrimSpace(running) == "true "+proxyImage+" "+mode+" "+setup {
		return nil
	}
	old := err == nil
	// Before the old proxy goes: one that can't start keeps it.
	if err := checkDocker(ctx); err != nil {
		return err
	}
	// The new proxy finds the routes of every app, also of an app deployed
	// before it. They are written before the old proxy goes.
	for _, folder := range []string{data, routesDir} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			return err
		}
	}
	// Each under the app's lock, one at a time. locked is the app whose
	// lock the caller holds, a deploy's, "" for none. A caller that holds
	// one waits for no other: an app whose lock another holds keeps its
	// file, and whoever holds it writes the routes it changes.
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
	// A new proxy is on its own network alone: it joins the apps' again.
	return a.connectProxy(ctx)
}

// minDocker is the oldest Docker moin runs on. Docker 28 brought
// gw-priority, which keeps the proxy's gateway on its own network.
const minDocker = 28

// checkDocker fails on a Docker older than minDocker.
func checkDocker(ctx context.Context) error {
	out, err := exec.CommandContext(ctx, "docker", "version", "--format", "{{.Server.Version}}").Output()
	if err != nil {
		return fmt.Errorf("ask Docker for its version: %w", err)
	}
	return CheckDockerVersion(strings.TrimSpace(string(out)))
}

// CheckDockerVersion fails on a version of Docker older than minDocker.
func CheckDockerVersion(version string) error {
	major, _, _ := strings.Cut(version, ".")
	if number, err := strconv.Atoi(major); err != nil || number < minDocker {
		return fmt.Errorf("this server runs Docker %s, and %s needs Docker %d or newer. Update Docker on the server with `curl -fsSL https://get.docker.com | sh`", version, build.Name, minDocker)
	}
	return nil
}

// portFree fails when another program listens on port of this server,
// like a web server that came with it: the proxy needs the port.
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

// serveWeb starts the proxy for a deploy and, behind moin's firewall,
// opens ports 80 and 443: the first app of a server opens them. The
// deploy holds the lock of app.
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

// proxyFlags configures Traefik for the mode. In direct mode the HTTPS
// entrypoint gets its certificates from Let's Encrypt. In tunnel mode
// Cloudflare serves HTTPS and no port is open, so Let's Encrypt could never
// reach the server: nothing asks it. trusted are the subnets of the proxy's
// network, "" for none.
func proxyFlags(mode, trusted string) []string {
	flags := []string{
		// The routes of the apps, a file each (writeRoutes). A new file
		// counts at once.
		"--providers.file.directory=/routes",
		"--entrypoints." + tunnelEntrypoint + ".address=:" + tunnelPort,
		"--entrypoints.web.address=:80",
		"--entrypoints.web.http.redirections.entrypoint.to=websecure",
		"--entrypoints.web.http.redirections.entrypoint.scheme=https",
		"--entrypoints.websecure.address=:443",
	}
	// cloudflared sends from the proxy's network. Its X-Forwarded-Proto is
	// kept, so the -https middleware sees how the visitor came. An app
	// that sends one from its own network is not believed.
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

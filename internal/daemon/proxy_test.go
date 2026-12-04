package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/axadrn/moin/protocol"
)

func TestProxyFlags(t *testing.T) {
	direct := strings.Join(proxyFlags("direct", "172.18.0.0/16"), " ")
	for _, want := range []string{"--entrypoints.websecure.http.tls.certresolver=le", "--certificatesresolvers.le.acme.httpchallenge=true", "--entrypoints." + tunnelEntrypoint + ".address",
		// Forwarded headers count from the proxy's own network alone.
		"--entrypoints." + tunnelEntrypoint + ".forwardedheaders.trustedips=172.18.0.0/16"} {
		if !strings.Contains(direct, want) {
			t.Errorf("direct flags miss %q: %s", want, direct)
		}
	}
	// Behind a tunnel Let's Encrypt can't reach the server, so asking it
	// for certificates only fails, again and again.
	tunnel := proxyFlags("tunnel", "")
	for _, flag := range tunnel {
		if strings.Contains(flag, "certresolver") || strings.Contains(flag, "certificatesresolvers") || strings.Contains(flag, "forwardedheaders") {
			t.Errorf("tunnel flags hold %q", flag)
		}
	}
	if !slices.Contains(tunnel, "--entrypoints."+tunnelEntrypoint+".address=:"+tunnelPort) {
		t.Errorf("tunnel flags miss the tunnel entrypoint: %v", tunnel)
	}
}

// TestRoutesFile: the routes file of an app with a domain and its www
// domain, its instant address, a password and a second service with a
// domain of its own, in two containers. Every router of the app asks for
// the password; www redirects first.
func TestRoutesFile(t *testing.T) {
	detected := protocol.Detected{
		Service:        "web",
		Port:           8080,
		Domains:        []string{"example.com", "www.example.com"},
		Instant:        "shop.203-0-113-7.sslip.io",
		ServiceDomains: map[string][]string{"api": {"api.example.com"}},
	}
	services := map[string]any{
		"web": map[string]any{"image": "shop:1"},
		"api": map[string]any{"image": "shop-api:1", "expose": []any{"4000"}, "deploy": map[string]any{"replicas": float64(2)}},
		"db":  map[string]any{"image": "postgres:17"},
	}
	body, err := routesYAML(appRoutes("shop", "shop", detected, services, []string{"moin:$2a$10$hash"}))
	if err != nil {
		t.Fatal(err)
	}
	want := `http:
    middlewares:
        moin-shop-auth:
            basicAuth:
                users:
                    - moin:$2a$10$hash
        moin-shop-https:
            redirectScheme:
                permanent: true
                scheme: https
        moin-shop-svc-api-auth:
            basicAuth:
                users:
                    - moin:$2a$10$hash
        moin-shop-svc-api-https:
            redirectScheme:
                permanent: true
                scheme: https
        moin-shop-www:
            redirectRegex:
                permanent: true
                regex: ^https?://www\.(example\.com)(:[0-9]+)?(/.*)?$
                replacement: https://${1}${3}
    routers:
        moin-shop:
            entryPoints:
                - websecure
            middlewares:
                - moin-shop-www
                - moin-shop-auth
            rule: Host(` + "`example.com`) || Host(`www.example.com`)" + `
            service: moin-shop
        moin-shop-instant:
            entryPoints:
                - websecure
            middlewares:
                - moin-shop-auth
            rule: Host(` + "`shop.203-0-113-7.sslip.io`)" + `
            service: moin-shop
        moin-shop-svc-api:
            entryPoints:
                - websecure
            middlewares:
                - moin-shop-svc-api-auth
            rule: Host(` + "`api.example.com`)" + `
            service: moin-shop-svc-api
        moin-shop-svc-api-tunnel:
            entryPoints:
                - tunnel
            middlewares:
                - moin-shop-svc-api-https
                - moin-shop-svc-api-auth
            rule: Host(` + "`api.example.com`)" + `
            service: moin-shop-svc-api
        moin-shop-tunnel:
            entryPoints:
                - tunnel
            middlewares:
                - moin-shop-https
                - moin-shop-www
                - moin-shop-auth
            rule: Host(` + "`example.com`) || Host(`www.example.com`)" + `
            service: moin-shop
    services:
        moin-shop:
            loadBalancer:
                servers:
                    - url: http://shop-web-1:8080
        moin-shop-svc-api:
            loadBalancer:
                servers:
                    - url: http://shop-api-1:4000
                    - url: http://shop-api-2:4000
`
	if string(body) != want {
		t.Errorf("the routes file:\n%s\nwant:\n%s", body, want)
	}
	// A router with a TLS section of its own ignores the entrypoint's,
	// certresolver included, so Let's Encrypt was never asked for a new
	// domain. No router sets one.
	if strings.Contains(string(body), "tls") {
		t.Errorf("a router sets TLS:\n%s", body)
	}
}

// TestRoutesFileWithoutPassword: an app without a password asks for none,
// and only the tunnel router has a middleware: it sends http to https.
func TestRoutesFileWithoutPassword(t *testing.T) {
	detected := protocol.Detected{Service: "web", Port: 3000, Domains: []string{"shop.example.net"}, Instant: "shop.203-0-113-7.sslip.io"}
	http := routesOf(t, appRoutes("shop", "shop", detected, nil, nil))
	if len(http["middlewares"]) != 1 || http["middlewares"]["moin-shop-https"] == nil {
		t.Errorf("middlewares: %v", http["middlewares"])
	}
	for name, router := range http["routers"] {
		if _, ok := router["middlewares"]; ok != (name == "moin-shop-tunnel") {
			t.Errorf("%s: %v", name, router)
		}
	}
	// An app with only its instant address has no router for domains.
	only := routesOf(t, appRoutes("idea", "idea", protocol.Detected{Service: "web", Port: 8080, Instant: "idea.203-0-113-7.sslip.io"}, nil, nil))
	if len(only["routers"]) != 1 || only["routers"]["moin-idea-instant"]["rule"] != "Host(`idea.203-0-113-7.sslip.io`)" {
		t.Errorf("instant only: %v", only["routers"])
	}
	// Traefik refuses an empty part, and with it every file.
	body, _ := routesYAML(appRoutes("idea", "idea", protocol.Detected{Service: "web", Port: 8080, Instant: "idea.203-0-113-7.sslip.io"}, nil, nil))
	if strings.Contains(string(body), "{}") || strings.Contains(string(body), "middlewares") {
		t.Errorf("instant only, an empty part:\n%s", body)
	}
	// A container_name is the container's one name.
	if got := servers("shop", "web", map[string]any{"container_name": "shop-site"}, 80); fmt.Sprint(got) != "[http://shop-site:80]" {
		t.Errorf("container_name: %v", got)
	}
	// A service with no container running still has one address.
	if got := servers("shop", "api", map[string]any{"scale": float64(0)}, 80); fmt.Sprint(got) != "[http://shop-api-1:80]" {
		t.Errorf("scale 0: %v", got)
	}
	// An app without an address has no routes.
	if list := appRoutes("quiet", "quiet", protocol.Detected{Service: "web", Port: 8080}, nil, nil); len(list) != 0 {
		t.Errorf("no address: %+v", list)
	}
}

// routesOf is the routes file of list as the proxy reads it: routers,
// middlewares and services by name.
func routesOf(t *testing.T, list []routes) map[string]map[string]map[string]any {
	t.Helper()
	body, err := routesYAML(list)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		HTTP map[string]map[string]map[string]any `yaml:"http"`
	}
	if err := yaml.Unmarshal(body, &file); err != nil {
		t.Fatal(err)
	}
	return file.HTTP
}

// TestWriteRoutes: the live release's routes go to the proxy's folder,
// with the app's password; an app without an address has no file.
func TestWriteRoutes(t *testing.T) {
	a := newApps(filepath.Join(t.TempDir(), "apps"))
	app := "shop"
	dir := a.releaseDir(app, 1)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	saveJSON(filepath.Join(dir, "compose.json"), map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}})
	writeRelease(t, dir, releaseJSON{Detected: protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}})
	writeState(a.appFile(app), App{Current: 1, Project: app, Password: &Password{User: "ada", Hash: "$2a$10$hash"}})
	if err := a.writeRoutes(app); err != nil {
		t.Fatal(err)
	}
	// The proxy writes its own folder: the routes are outside it.
	if a.routesFile(app) != filepath.Join(filepath.Dir(a.dir), "routes", "shop.yml") || strings.HasPrefix(a.routesFile(app), a.proxyDir()+string(filepath.Separator)) {
		t.Errorf("the routes file is %s", a.routesFile(app))
	}
	body, err := os.ReadFile(a.routesFile(app))
	if err != nil || !strings.Contains(string(body), "Host(`shop.example.com`)") || !strings.Contains(string(body), "ada:$2a$10$hash") || !strings.Contains(string(body), "http://shop-web-1:8080") {
		t.Fatalf("the routes file: %v\n%s", err, body)
	}
	for _, file := range []string{a.appFile(app), a.routesFile(app)} {
		if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", file, info, err)
		}
	}
	// Without its password the app asks for none.
	if err := writeState(a.appFile(app), App{Current: 1, Project: app}); err != nil {
		t.Fatal(err)
	}
	if err := a.writeRoutes(app); err != nil {
		t.Fatal(err)
	}
	if body, _ := os.ReadFile(a.routesFile(app)); strings.Contains(string(body), "basicAuth") {
		t.Errorf("no password, but:\n%s", body)
	}
	// A release it can't read keeps its routes.
	os.WriteFile(filepath.Join(dir, "release.json"), []byte("{"), 0o600)
	if err := a.writeRoutes(app); err == nil || !exists(a.routesFile(app)) {
		t.Errorf("a broken release.json: %v", err)
	}
	os.Remove(filepath.Join(dir, "release.json"))
	if err := a.writeRoutes(app); err == nil || !exists(a.routesFile(app)) {
		t.Errorf("a missing release.json: %v", err)
	}
	writeRelease(t, dir, releaseJSON{Detected: protocol.Detected{Service: "web", Port: 8080}})
	if err := a.writeRoutes(app); err != nil || exists(a.routesFile(app)) {
		t.Errorf("an app without an address keeps its routes file: %v", err)
	}
}

// A port another program listens on stops the proxy with what to do,
// before Docker fails on it.
func TestPortFree(t *testing.T) {
	taken, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(taken.Addr().String())
	if err := portFree(port); err == nil || !strings.Contains(err.Error(), "taken by another program") {
		t.Errorf("taken: %v", err)
	}
	taken.Close()
	if err := portFree(port); err != nil {
		t.Errorf("free: %v", err)
	}
}

// A command that fails gives its last line as the reason, like Docker's
// error after the lines of a pull.
func TestRunGivesTheLastLine(t *testing.T) {
	a := newApps(t.TempDir())
	_, err := a.output(t.Context(), "sh", "-c", "echo pulling >&2; echo 'port is already allocated' >&2; exit 1")
	if err == nil || err.Error() != "port is already allocated" {
		t.Errorf("output: %v", err)
	}
	dir := t.TempDir()
	fake := "#!/bin/sh\necho 'Pulling web'\necho 'manifest unknown' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	err = a.run(t.Context(), func(string, ...any) {}, nil, "pull")
	var exit *exec.ExitError
	if err == nil || !strings.HasPrefix(err.Error(), "manifest unknown: ") || !errors.As(err, &exit) {
		t.Errorf("run: %v", err)
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if err := a.run(stopped, func(string, ...any) {}, nil, "pull"); err == nil || strings.Contains(err.Error(), "manifest") {
		t.Errorf("a stopped run: %v", err)
	}
}

// liveApp gives app a live release with a domain, whose routes the proxy
// needs.
func liveApp(t *testing.T, a *apps, app string) {
	t.Helper()
	dir := a.releaseDir(app, 1)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	saveJSON(filepath.Join(dir, "compose.json"), map[string]any{"services": map[string]any{"web": map[string]any{"image": app + ":1"}}})
	writeRelease(t, dir, releaseJSON{Detected: protocol.Detected{Service: "web", Port: 8080, Domains: []string{app + ".example.com"}}})
	if err := writeState(a.appFile(app), App{Current: 1, Project: app}); err != nil {
		t.Fatal(err)
	}
}

// proxyOff makes ensureProxy start a new proxy, with a docker that does
// nothing.
func proxyOff(t *testing.T, a *apps) {
	t.Helper()
	fakeCommand(t, "docker", `case "$*" in
version*) echo 29.1.2 ;;
"network inspect -f"*) echo 172.18.0.0/16 ;;
esac
`)
	a.proxyMode = func() string { return "tunnel" }
}

// A new proxy writes each app's routes under its lock: it waits for a
// command that holds it, like a removal or a new password.
func TestEnsureProxyWaitsForTheAppsLock(t *testing.T) {
	a := newApps(t.TempDir())
	proxyOff(t, a)
	liveApp(t, a, "shop")
	unlock := a.lock("shop")
	done := make(chan error)
	go func() { done <- a.ensureProxy(t.Context(), "", t.Logf) }()
	time.Sleep(100 * time.Millisecond)
	if exists(a.routesFile("shop")) {
		t.Fatal("the routes were written while another held the app's lock")
	}
	unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !exists(a.routesFile("shop")) {
		t.Fatal("no routes after the lock was free")
	}
}

// A deploy holds its app's lock when it starts the proxy. The proxy
// writes that app's routes without taking the lock again, takes each
// other free one in turn, and skips one another holds: it never waits
// while it holds a lock.
func TestEnsureProxyInsideADeploy(t *testing.T) {
	a := newApps(t.TempDir())
	proxyOff(t, a)
	for _, app := range []string{"blog", "shop", "wiki"} {
		liveApp(t, a, app)
	}
	deploy := a.lock("blog")
	defer deploy()
	other := a.lock("wiki")
	defer other()
	done := make(chan error)
	go func() { done <- a.ensureProxy(t.Context(), "blog", t.Logf) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the proxy waits for a lock inside a deploy")
	}
	if !exists(a.routesFile("blog")) || !exists(a.routesFile("shop")) {
		t.Error("the routes of the deploy's app or of a free app are missing")
	}
	if exists(a.routesFile("wiki")) {
		t.Error("the routes of an app another holds were written")
	}
	// The lock of a free app was let go.
	unlock, ok := tryFileLock(a.lockFile("shop"))
	if !ok {
		t.Fatal("the proxy kept the lock of shop")
	}
	unlock()
}

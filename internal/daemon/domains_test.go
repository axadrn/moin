package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/axadrn/moin/protocol"
)

// TestRouteInstant: the settings' provider names the instant address; off, an
// unknown provider or no public IPv4 give none.
func TestRouteInstant(t *testing.T) {
	for _, test := range []struct{ provider, ip, want string }{
		{"sslip.io", "203.0.113.7", "shop.203-0-113-7.sslip.io"},
		{"nip.io", "203.0.113.7", "shop.203-0-113-7.nip.io"},
		{"off", "203.0.113.7", ""},
		{"sslip.io", "", ""},
		{"sslip.io", "2a01:4f8::1", ""},
	} {
		detected, err := route("shop", protocol.Detected{Service: "web"}, &protocol.Domains{Instant: test.provider, InstantIP: test.ip})
		if err != nil || detected.Instant != test.want {
			t.Errorf("%+v: instant %q, err %v", test, detected.Instant, err)
		}
	}
}

// TestWwwRedirectsToTheApex: an app with example.com and www.example.com
// sends www to example.com, path and query kept, on the HTTPS router and
// on the tunnel's. A www domain without its apex is served as it is.
func TestWwwRedirectsToTheApex(t *testing.T) {
	detected := protocol.Detected{Service: "web", Port: 3000, Domains: []string{"example.com", "www.example.com", "www.other.example.net", "shop.example.org"}, Instant: "shop.203-0-113-7.sslip.io"}
	http := routesOf(t, appRoutes("shop", "shop", detected, nil, nil))
	for router, want := range map[string]string{"moin-shop": "[moin-shop-www]", "moin-shop-tunnel": "[moin-shop-https moin-shop-www]"} {
		if got := fmt.Sprint(http["routers"][router]["middlewares"]); got != want {
			t.Errorf("%s middlewares = %v, want %s", router, got, want)
		}
	}
	if got, ok := http["routers"]["moin-shop-instant"]["middlewares"]; ok {
		t.Errorf("the instant address redirects: %v", got)
	}
	redirect, _ := http["middlewares"]["moin-shop-www"]["redirectRegex"].(map[string]any)
	if redirect["permanent"] != true {
		t.Errorf("the redirect is not permanent: %v", redirect)
	}
	pattern := regexp.MustCompile(redirect["regex"].(string))
	for from, want := range map[string]string{
		"https://www.example.com/cart?id=7":     "https://example.com/cart?id=7",
		"http://www.example.com:8080/":          "https://example.com/",
		"https://example.com/cart":              "https://example.com/cart",
		"https://www.other.example.net/":        "https://www.other.example.net/",
		"https://www.example.com.evil.test/":    "https://www.example.com.evil.test/",
		"https://shop.example.org/":             "https://shop.example.org/",
		"https://www.example.com":               "https://example.com",
		"https://wwwxexample.com/":              "https://wwwxexample.com/",
		"https://www.example.com/www.example.c": "https://example.com/www.example.c",
	} {
		got := from
		if pattern.MatchString(from) {
			got = pattern.ReplaceAllString(from, redirect["replacement"].(string))
		}
		if got != want {
			t.Errorf("%s goes to %s, want %s", from, got, want)
		}
	}
	// Without the pair, no redirect.
	one := routesOf(t, appRoutes("blog", "blog", protocol.Detected{Service: "web", Port: 3000, Domains: []string{"www.example.com"}}, nil, nil))
	if _, ok := one["middlewares"]["moin-blog-www"]; ok {
		t.Errorf("www alone redirects: %v", one["middlewares"])
	}
}

// TestServiceDomains: a line "domain service" in the domains file sends
// the domain to another service than the main one, on a router of its own
// and the service's own port.
func TestServiceDomains(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	os.MkdirAll(a.releaseDir("shop", 1), 0o700)
	os.WriteFile(filepath.Join(a.appDir("shop"), "current"), []byte("1"), 0o600)
	os.WriteFile(a.domainsFile("shop"), []byte("shop.example.com\napi.example.com api\n"), 0o600)
	routing := a.routing("shop")
	routing.InstantIP = ""
	if strings.Join(routing.Domains, " ") != "shop.example.com" || strings.Join(routing.Services["api"], " ") != "api.example.com" {
		t.Fatalf("routing = %+v", routing)
	}
	detected, err := route("shop", protocol.Detected{Service: "web"}, routing)
	if err != nil || strings.Join(detected.ServiceDomains["api"], " ") != "api.example.com" {
		t.Fatalf("route: %+v, %v", detected, err)
	}
	if got := strings.Join(a.reachable(detected), " "); got != "shop.example.com api.example.com" {
		t.Errorf("reachable = %q", got)
	}
	// A domain reaches one service.
	if _, err := route("shop", protocol.Detected{Service: "web"}, &protocol.Domains{Domains: []string{"api.example.com"}, Services: routing.Services}); err == nil {
		t.Error("one domain for two services")
	}
	// A line that names the main service is one of its domains.
	main, _ := route("shop", protocol.Detected{Service: "web"}, &protocol.Domains{Services: map[string][]string{"web": {"www.example.com"}}})
	if strings.Join(main.Domains, " ") != "www.example.com" || main.ServiceDomains != nil {
		t.Errorf("main by name: %+v", main)
	}

	config := map[string]any{"services": map[string]any{
		"web": map[string]any{"image": "shop:1"},
		"api": map[string]any{"image": "shop-api:1", "expose": []any{"4000"}},
		"db":  map[string]any{"image": "postgres:17"},
	}}
	file := filepath.Join(a.releaseDir("shop", 1), "compose.json")
	if err := finish(&release{start: protocol.DeployStart{App: "shop", Number: 1}, config: config, detected: detected, composeJSON: file}); err != nil {
		t.Fatal(err)
	}
	// Both services join the proxy's network; db, with no address, does not.
	var written struct {
		Services map[string]struct {
			Networks map[string]any `json:"networks"`
		} `json:"services"`
		Networks map[string]map[string]any `json:"networks"`
	}
	body, _ := os.ReadFile(file)
	json.Unmarshal(body, &written)
	for service, want := range map[string]bool{"web": true, "api": true, "db": false} {
		if _, ok := written.Services[service].Networks[proxyNetwork]; ok != want {
			t.Errorf("%s on the proxy network: %v", service, written.Services[service].Networks)
		}
	}
	if written.Networks["default"]["name"] != "moin-shop_default" || written.Networks[proxyNetwork]["external"] != true {
		t.Errorf("networks: %v", written.Networks)
	}
	api := routesOf(t, appRoutes("shop", "shop", detected, config["services"].(map[string]any), nil))["services"]["moin-shop-svc-api"]
	if fmt.Sprint(api) != "map[loadBalancer:map[servers:[map[url:http://shop-api-1:4000]]]]" {
		t.Errorf("api: %v", api)
	}

	// Adding a domain checks the service is in the compose file.
	if _, err := AddDomainHere(context.Background(), dir, "shop", "admin.example.com", "admin", io.Discard); err == nil || !strings.Contains(err.Error(), "api, db, web") {
		t.Errorf("an unknown service: %v", err)
	}
	// A deploy fails when the service is gone, with the way out.
	gone := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:2"}}}
	if err := finish(&release{start: protocol.DeployStart{App: "shop", Number: 2}, config: gone, detected: detected, composeJSON: file}); err == nil || !strings.Contains(err.Error(), "domains rm api.example.com --app shop --server ") {
		t.Errorf("a gone service: %v", err)
	}
}

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unicode/utf8"
)

func providerForTest(t *testing.T, name, token, baseURL string) Provider {
	t.Helper()
	switch name {
	case "hetzner":
		return &hetzner{token: token, baseURL: baseURL}
	case "digitalocean":
		return &digitalocean{token: token, baseURL: baseURL}
	case "vultr":
		return &vultr{token: token, baseURL: baseURL}
	case "linode":
		return &linode{token: token, baseURL: baseURL}
	case "scaleway":
		return &scaleway{token: token, baseURL: baseURL}
	case "upcloud":
		return &upcloud{token: token, baseURL: baseURL}
	default:
		t.Fatalf("unknown provider %q", name)
		return nil
	}
}

func recordingFixture(t *testing.T, name string) (Provider, *httptest.Server, *[]string, *sync.Mutex, string, string) {
	t.Helper()
	uploadedKey := false
	poweredOn := false
	polls := 0
	var mock *httptest.Server
	var token, place, size string

	switch name {
	case "hetzner":
		mock = mockHetznerServer(t, false, &uploadedKey, &polls)
		token, place, size = "h-tok", "fsn1", "cx22"
	case "digitalocean":
		mock = mockDigitalOceanServer(t, false, &uploadedKey, &polls)
		token, place, size = "do-tok", "fra1", "s-1vcpu-1gb"
	case "vultr":
		mock = mockVultrServer(t, false, &uploadedKey, &polls)
		token, place, size = "v-tok", "fra", "vc2-1c-1gb"
	case "linode":
		mock = mockLinodeServer(t, false, &uploadedKey, &polls)
		token, place, size = "l-tok", "eu-central", "g6-nanode-1"
	case "scaleway":
		mock = mockScalewayServer(t, false, &uploadedKey, &poweredOn, &polls)
		token, place, size = "scw-tok", "fr-par-1", "DEV1-S"
	case "upcloud":
		mock = mockUpCloudServer(t, &polls)
		token, place, size = "up-tok", "de-fra1", "1xCPU-1GB"
	default:
		t.Fatalf("unknown provider %q", name)
	}

	handler := mock.Config.Handler
	mock.Close()

	var mu sync.Mutex
	var methods []string
	rec := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		methods = append(methods, r.Method)
		mu.Unlock()
		handler.ServeHTTP(w, r)
	}))
	return providerForTest(t, name, token, rec.URL), rec, &methods, &mu, place, size
}

func assertTokenAbsent(t *testing.T, label, text, token string) {
	t.Helper()
	if strings.Contains(text, token) {
		t.Fatalf("%s leaked token %q in %q", label, token, text)
	}
}

func FuzzProviderErrorScrubbing(f *testing.F) {
	f.Add("hetzner-secret-token-1234", "auth failed: ", " for request")
	f.Add("do_pat_v1_abcdef0123456789", `{"message":"bad token `, `"}`)
	f.Add("scw-secret-999999", strings.Repeat("x", 240), " trailing")
	f.Add("123456", "", "")
	f.Add("tok:with/special+chars=1", "Bearer ", "\nnext line")
	f.Add(`tok"with\quotes`, `{"error":"`, `"}`)
	f.Add("upcloud-live-secret-key", "prefix ", " repeated")

	f.Fuzz(func(t *testing.T, token, prefix, suffix string) {
		token = strings.TrimSpace(token)
		if len(token) < 6 || strings.ContainsAny(token, "[]") || strings.Contains("REDACTED", token) {
			return
		}
		bearerSecrets := authSecrets(map[string]string{"Authorization": "Bearer " + token})
		headerSecrets := authSecrets(map[string]string{"X-Auth-Token": token})
		raw := prefix + token + suffix

		assertTokenAbsent(t, "scrubSecrets bearer", scrubSecrets(raw, bearerSecrets), token)
		assertTokenAbsent(t, "scrubSecrets header", scrubSecrets(raw, headerSecrets), token)
		assertTokenAbsent(t, "scrubError bearer", scrubError(errors.New(raw), bearerSecrets).Error(), token)
		assertTokenAbsent(t, "scrubError header", scrubError(errors.New(raw), headerSecrets).Error(), token)
		assertTokenAbsent(t, "parseErrorBody raw bearer", parseErrorBody([]byte(raw), bearerSecrets), token)
		assertTokenAbsent(t, "parseErrorBody raw header", parseErrorBody([]byte(raw), headerSecrets), token)

		jsonBody, err := json.Marshal(map[string]string{"message": prefix + "Bearer " + token + suffix})
		if err != nil {
			return
		}
		assertTokenAbsent(t, "parseErrorBody json bearer", parseErrorBody(jsonBody, bearerSecrets), token)
		assertTokenAbsent(t, "parseErrorBody json header", parseErrorBody(jsonBody, headerSecrets), token)
	})
}

func TestAllProvidersNeverSendDeleteRequests(t *testing.T) {
	fastPoll(t)
	if len(Names) != 6 {
		t.Fatalf("expected 6 providers, got %d (%v)", len(Names), Names)
	}
	for _, name := range Names {
		t.Run(name, func(t *testing.T) {
			p, rec, methods, mu, place, size := recordingFixture(t, name)
			defer rec.Close()

			ctx := context.Background()
			if _, err := p.Places(ctx); err != nil {
				t.Fatalf("Places failed: %v", err)
			}
			if _, err := p.Sizes(ctx, place); err != nil {
				t.Fatalf("Sizes failed: %v", err)
			}
			spec := Spec{Name: "web-1", Place: place, Size: size, SSHKey: testPubKey}
			if _, err := p.Create(ctx, spec); err != nil {
				t.Fatalf("Create failed: %v", err)
			}

			mu.Lock()
			recorded := slices.Clone(*methods)
			mu.Unlock()
			if len(recorded) == 0 {
				t.Fatal("expected recorded HTTP requests")
			}
			for _, method := range recorded {
				if method == http.MethodDelete {
					t.Fatalf("%s sent a DELETE request: %v", name, recorded)
				}
				if method != http.MethodGet && method != http.MethodPost {
					t.Fatalf("%s sent unexpected method %q: %v", name, method, recorded)
				}
			}
		})
	}
}

func checkProviderRefusesRedirect(t *testing.T, name, redirectURL string, evilHits *atomic.Int32, leakedAuth *atomic.Bool) {
	t.Helper()
	token := "redirect-secret-" + name + "-987654"
	p := providerForTest(t, name, token, redirectURL)
	ctx := context.Background()
	spec := Spec{Name: "web-1", Place: "place-1", Size: "small", SSHKey: testPubKey}

	calls := []struct {
		label string
		err   error
	}{
		{"Places", func() error { _, err := p.Places(ctx); return err }()},
		{"Sizes", func() error { _, err := p.Sizes(ctx, "place-1"); return err }()},
		{"Create", func() error { _, err := p.Create(ctx, spec); return err }()},
	}
	for _, call := range calls {
		if call.err == nil {
			t.Fatalf("%s.%s succeeded on redirect, want error", name, call.label)
		}
		assertTokenAbsent(t, name+"."+call.label, call.err.Error(), token)
	}
	if evilHits.Load() != 0 {
		t.Fatalf("%s followed redirect to another host (%d hits)", name, evilHits.Load())
	}
	if leakedAuth.Load() {
		t.Fatalf("%s forwarded auth headers to redirect target", name)
	}
}

func TestAllProvidersRefuseCrossHostRedirects(t *testing.T) {
	var evilHits atomic.Int32
	var leakedAuth atomic.Bool
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilHits.Add(1)
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-Auth-Token") != "" {
			leakedAuth.Store(true)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer evil.Close()

	statuses := []int{
		http.StatusMovedPermanently,
		http.StatusFound,
		http.StatusTemporaryRedirect,
		http.StatusPermanentRedirect,
	}
	for _, status := range statuses {
		redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, evil.URL+"/steal", status)
		}))
		t.Cleanup(redirect.Close)

		for _, name := range Names {
			t.Run(name+"_"+strconv.Itoa(status), func(t *testing.T) {
				checkProviderRefusesRedirect(t, name, redirect.URL, &evilHits, &leakedAuth)
			})
		}
	}
}

func writeEchoError(w http.ResponseWriter, r *http.Request, status int, format string) {
	echoed := "rejected auth=" + r.Header.Get("Authorization") + " xauth=" + r.Header.Get("X-Auth-Token")
	w.WriteHeader(status)
	switch format {
	case "json_message":
		writeJSON(w, map[string]string{"message": echoed})
	case "json_error_string":
		writeJSON(w, map[string]string{"error": echoed})
	case "json_error_nested":
		writeJSON(w, map[string]any{"error": map[string]string{"error_message": echoed}})
	case "json_errors_list":
		writeJSON(w, map[string]any{"errors": []map[string]string{{"reason": echoed}}})
	default:
		_, _ = w.Write([]byte(echoed))
	}
}

func checkProviderScrubsError(t *testing.T, name, serverURL string) {
	t.Helper()
	token := "echo-secret-" + name + "-abcdef1234"
	p := providerForTest(t, name, token, serverURL)
	ctx := context.Background()
	spec := Spec{Name: "web-1", Place: "place-1", Size: "small", SSHKey: testPubKey}

	calls := []struct {
		label string
		err   error
	}{
		{"Places", func() error { _, err := p.Places(ctx); return err }()},
		{"Sizes", func() error { _, err := p.Sizes(ctx, "place-1"); return err }()},
		{"Create", func() error { _, err := p.Create(ctx, spec); return err }()},
	}
	for _, call := range calls {
		if call.err == nil {
			t.Fatalf("%s.%s succeeded on error response, want error", name, call.label)
		}
		assertTokenAbsent(t, name+"."+call.label, call.err.Error(), token)
		if !strings.Contains(call.err.Error(), "[REDACTED]") {
			t.Fatalf("%s.%s missing [REDACTED] marker in %q", name, call.label, call.err.Error())
		}
	}
}

func runProviderScrubStatus(t *testing.T, status int, format string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeEchoError(w, r, status, format)
	}))
	t.Cleanup(srv.Close)

	for _, name := range Names {
		t.Run(name+"_"+strconv.Itoa(status)+"_"+format, func(t *testing.T) {
			checkProviderScrubsError(t, name, srv.URL)
		})
	}
}

func TestAllProvidersScrubTokensFromErrorResponses(t *testing.T) {
	statuses := []int{
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusTooManyRequests,
		http.StatusInternalServerError,
	}
	formats := []string{
		"json_message",
		"json_error_string",
		"json_error_nested",
		"json_errors_list",
		"plain_text",
	}
	for _, status := range statuses {
		for _, format := range formats {
			runProviderScrubStatus(t, status, format)
		}
	}
}

func TestAllProvidersHandleEmptyErrorResponses(t *testing.T) {
	statuses := []int{
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusTooManyRequests,
		http.StatusInternalServerError,
	}
	for _, status := range statuses {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
		}))
		t.Cleanup(srv.Close)

		for _, name := range Names {
			t.Run(name+"_"+strconv.Itoa(status), func(t *testing.T) {
				token := "empty-err-secret-" + name + "-555111"
				p := providerForTest(t, name, token, srv.URL)
				ctx := context.Background()
				spec := Spec{Name: "web-1", Place: "place-1", Size: "small", SSHKey: testPubKey}
				calls := []struct {
					label string
					err   error
				}{
					{"Places", func() error { _, err := p.Places(ctx); return err }()},
					{"Sizes", func() error { _, err := p.Sizes(ctx, "place-1"); return err }()},
					{"Create", func() error { _, err := p.Create(ctx, spec); return err }()},
				}
				for _, call := range calls {
					if call.err == nil {
						t.Fatalf("%s.%s succeeded on HTTP %d, want error", name, call.label, status)
					}
					assertTokenAbsent(t, name+"."+call.label, call.err.Error(), token)
					if name == "vultr" && (status == http.StatusUnauthorized || status == http.StatusForbidden) && !strings.Contains(call.err.Error(), "Access Control") {
						t.Fatalf("vultr.%s missing Access Control hint on HTTP %d: %v", call.label, status, call.err)
					}
				}
			})
		}
	}
}

func TestAllProvidersRejectMalformedAndOversizedJSON(t *testing.T) {
	cases := []struct {
		name string
		body func(token string) string
	}{
		{
			name: "truncated_json",
			body: func(token string) string { return `{"data":[{"id":"` + token },
		},
		{
			name: "html_page",
			body: func(token string) string { return `<html><body>502 Bad Gateway ` + token + `</body></html>` },
		},
		{
			name: "wrong_json_type",
			body: func(token string) string { return `["unexpected","array","` + token + `"]` },
		},
		{
			name: "oversized_json",
			body: func(token string) string { return `{"padding":"` + token + strings.Repeat("a", 5<<20) + `"}` },
		},
	}

	for _, tc := range cases {
		for _, name := range Names {
			t.Run(name+"_"+tc.name, func(t *testing.T) {
				token := "malformed-secret-" + name + "-999888"
				payload := []byte(tc.body(token))
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write(payload)
				}))
				defer srv.Close()

				p := providerForTest(t, name, token, srv.URL)
				ctx := context.Background()
				spec := Spec{Name: "web-1", Place: "fr-par-1", Size: "small", SSHKey: testPubKey}
				calls := []struct {
					label string
					err   error
				}{
					{"Places", func() error { _, err := p.Places(ctx); return err }()},
					{"Sizes", func() error { _, err := p.Sizes(ctx, "fr-par-1"); return err }()},
					{"Create", func() error { _, err := p.Create(ctx, spec); return err }()},
				}
				for _, call := range calls {
					if call.err == nil {
						t.Fatalf("%s.%s succeeded on %s, want error", name, call.label, tc.name)
					}
					assertTokenAbsent(t, name+"."+call.label, call.err.Error(), token)
				}
			})
		}
	}
}

func TestAllProvidersRejectEmptyObjectOnCreate(t *testing.T) {
	for _, name := range Names {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, map[string]any{})
			}))
			defer srv.Close()

			p := providerForTest(t, name, "empty-obj-tok", srv.URL)
			spec := Spec{Name: "web-1", Place: "fr-par-1", Size: "small", SSHKey: testPubKey}
			created, err := p.Create(context.Background(), spec)
			if err == nil {
				t.Fatalf("%s.Create succeeded on empty object: %+v", name, created)
			}
			if created.ID != "" || created.IP != "" {
				t.Fatalf("%s.Create returned partial data %+v on empty object", name, created)
			}
		})
	}
}

func unsafeIPHandler(name, badIP string, immediate bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch name {
		case "hetzner":
			serveHetznerUnsafeIP(w, r, badIP, immediate)
		case "digitalocean":
			serveDigitalOceanUnsafeIP(w, r, badIP, immediate)
		case "vultr":
			serveVultrUnsafeIP(w, r, badIP, immediate)
		case "linode":
			serveLinodeUnsafeIP(w, r, badIP, immediate)
		case "scaleway":
			serveScalewayUnsafeIP(w, r, badIP, immediate)
		case "upcloud":
			serveUpCloudUnsafeIP(w, r, badIP, immediate)
		}
	}
}

func serveHetznerUnsafeIP(w http.ResponseWriter, r *http.Request, badIP string, immediate bool) {
	switch r.Method + " " + r.URL.Path {
	case "GET /ssh_keys":
		writeJSON(w, map[string]any{"ssh_keys": []map[string]any{{"id": 7, "public_key": testPubKey}}})
	case "POST /servers":
		ip := ""
		if immediate {
			ip = badIP
		}
		writeJSON(w, map[string]any{"server": map[string]any{"id": 101, "public_net": map[string]any{"ipv4": map[string]string{"ip": ip}}}})
	case "GET /servers/101":
		writeJSON(w, map[string]any{"server": map[string]any{"id": 101, "public_net": map[string]any{"ipv4": map[string]string{"ip": badIP}}}})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func serveDigitalOceanUnsafeIP(w http.ResponseWriter, r *http.Request, badIP string, immediate bool) {
	v4 := []map[string]string{{"ip_address": badIP, "type": "public"}}
	switch r.Method + " " + r.URL.Path {
	case "GET /account/keys":
		writeJSON(w, map[string]any{"ssh_keys": []map[string]any{{"id": 5, "public_key": testPubKey}}})
	case "POST /droplets":
		droplet := map[string]any{"id": 202}
		if immediate {
			droplet["networks"] = map[string]any{"v4": v4}
		}
		writeJSON(w, map[string]any{"droplet": droplet})
	case "GET /droplets/202":
		writeJSON(w, map[string]any{"droplet": map[string]any{"id": 202, "networks": map[string]any{"v4": v4}}})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func serveVultrUnsafeIP(w http.ResponseWriter, r *http.Request, badIP string, immediate bool) {
	switch r.Method + " " + r.URL.Path {
	case "GET /ssh-keys":
		writeJSON(w, map[string]any{"ssh_keys": []map[string]string{{"id": "k-1", "ssh_key": testPubKey}}})
	case "POST /instances":
		ip := "0.0.0.0"
		if immediate {
			ip = badIP
		}
		writeJSON(w, map[string]any{"instance": map[string]string{"id": "inst-1", "main_ip": ip}})
	case "GET /instances/inst-1":
		writeJSON(w, map[string]any{"instance": map[string]string{"id": "inst-1", "main_ip": badIP}})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func serveLinodeUnsafeIP(w http.ResponseWriter, r *http.Request, badIP string, immediate bool) {
	switch r.Method + " " + r.URL.Path {
	case "GET /profile/sshkeys":
		writeJSON(w, map[string]any{"data": []map[string]any{{"id": 1, "ssh_key": testPubKey}}})
	case "POST /linode/instances":
		ips := []string{}
		if immediate {
			ips = []string{badIP}
		}
		writeJSON(w, map[string]any{"id": 303, "ipv4": ips})
	case "GET /linode/instances/303":
		writeJSON(w, map[string]any{"id": 303, "ipv4": []string{badIP}})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func serveScalewayUnsafeIP(w http.ResponseWriter, r *http.Request, badIP string, immediate bool) {
	switch r.Method + " " + r.URL.Path {
	case "GET /account/v3/projects":
		writeJSON(w, map[string]any{"projects": []map[string]string{{"id": "proj-1", "name": "default"}}})
	case "GET /iam/v1alpha1/ssh-keys":
		writeJSON(w, map[string]any{"ssh_keys": []map[string]string{{"id": "k-1", "public_key": testPubKey}}})
	case "POST /instance/v1/zones/fr-par-1/servers":
		ip := ""
		if immediate {
			ip = badIP
		}
		writeJSON(w, map[string]any{"server": map[string]any{"id": "scw-1", "public_ip": map[string]string{"address": ip}}})
	case "POST /instance/v1/zones/fr-par-1/servers/scw-1/action":
		writeJSON(w, map[string]string{"status": "ok"})
	case "GET /instance/v1/zones/fr-par-1/servers/scw-1":
		writeJSON(w, map[string]any{"server": map[string]any{"id": "scw-1", "public_ip": map[string]string{"address": badIP}}})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func serveUpCloudUnsafeIP(w http.ResponseWriter, r *http.Request, badIP string, immediate bool) {
	addrs := []map[string]string{{"access": "public", "address": badIP, "family": "IPv4"}}
	switch r.Method + " " + r.URL.Path {
	case "GET /storage/template":
		writeJSON(w, map[string]any{"storages": map[string]any{"storage": []map[string]string{{"uuid": "u24", "title": "Ubuntu Server 24.04 LTS"}}}})
	case "GET /plan":
		writeJSON(w, map[string]any{"plans": map[string]any{"plan": []map[string]any{}}})
	case "POST /server":
		srv := map[string]any{"uuid": "up-1"}
		if immediate {
			srv["ip_addresses"] = map[string]any{"ip_address": addrs}
		}
		writeJSON(w, map[string]any{"server": srv})
	case "GET /server/up-1":
		writeJSON(w, map[string]any{"server": map[string]any{"uuid": "up-1", "ip_addresses": map[string]any{"ip_address": addrs}}})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestAllProvidersRejectUnsafeIPs(t *testing.T) {
	fastPoll(t)
	badIPs := []struct {
		name string
		ip   string
	}{
		{"loopback_v4", "127.0.0.1"},
		{"loopback_v6", "::1"},
		{"private_10", "10.0.0.5"},
		{"private_172", "172.16.0.10"},
		{"private_192", "192.168.1.20"},
		{"private_ula", "fd00::1"},
		{"link_local_metadata", "169.254.169.254"},
		{"link_local_v6", "fe80::1"},
		{"zoned_v6", "fe80::1%eth0"},
		{"cgnat", "100.64.0.1"},
		{"this_network", "0.1.2.3"},
		{"multicast", "224.0.0.1"},
		{"broadcast", "255.255.255.255"},
		{"ipv4_mapped_loopback", "::ffff:127.0.0.1"},
		{"ipv4_mapped_private", "::ffff:10.0.0.1"},
		{"unspecified_v6", "::"},
		{"malformed_text", "not-an-ip-unsafe-secret-777"},
	}

	spec := Spec{Name: "web-1", Place: "fr-par-1", Size: "small", SSHKey: testPubKey}
	for _, immediate := range []bool{false, true} {
		mode := "polled"
		if immediate {
			mode = "immediate"
		}
		for _, tc := range badIPs {
			for _, name := range Names {
				t.Run(name+"_"+mode+"_"+tc.name, func(t *testing.T) {
					token := "unsafe-secret-777"
					srv := httptest.NewServer(unsafeIPHandler(name, tc.ip, immediate))
					defer srv.Close()

					p := providerForTest(t, name, token, srv.URL)
					created, err := p.Create(context.Background(), spec)
					if err == nil {
						t.Fatalf("%s accepted unsafe IP %q: %+v", name, tc.ip, created)
					}
					if created.ID == "" {
						t.Fatalf("%s lost created ID on unsafe IP %q", name, tc.ip)
					}
					if created.IP != "" {
						t.Fatalf("%s returned unsafe IP %q in Created", name, created.IP)
					}
					assertTokenAbsent(t, name+"_"+tc.name, err.Error(), token)
				})
			}
		}
	}
}

func TestAllProvidersHaveNoDeleteMethodInSource(t *testing.T) {
	files := []string{
		"hetzner.go",
		"digitalocean.go",
		"vultr.go",
		"linode.go",
		"scaleway.go",
		"upcloud.go",
	}
	forbidden := []string{`"DELETE"`, "MethodDelete", "Delete(", "Destroy("}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		text := string(data)
		for _, bad := range forbidden {
			if strings.Contains(text, bad) {
				t.Errorf("%s contains forbidden delete reference %q", file, bad)
			}
		}
	}
}

func TestHetznerSkipsMalformedPrices(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		price := func(gross string) []map[string]any {
			return []map[string]any{{"location": "fsn1", "price_monthly": map[string]string{"gross": gross}}}
		}
		writeJSON(w, map[string]any{"server_types": []map[string]any{
			{"name": "bad-text", "cores": 2, "memory": 4, "disk": 40, "prices": price("not-a-price")},
			{"name": "bad-nan", "cores": 2, "memory": 4, "disk": 40, "prices": price("NaN")},
			{"name": "bad-neg", "cores": 2, "memory": 4, "disk": 40, "prices": price("-5.00")},
			{"name": "good", "cores": 2, "memory": 4, "disk": 40, "prices": price("4.51")},
		}})
	}))
	defer srv.Close()

	sizes, err := (&hetzner{token: "tok", baseURL: srv.URL}).Sizes(context.Background(), "fsn1")
	if err != nil {
		t.Fatalf("Sizes: %v", err)
	}
	if len(sizes) != 1 || sizes[0].ID != "good" {
		t.Fatalf("got sizes %+v, want only [good]", sizes)
	}
}

func TestLinodePicksPublicIPOverPrivateIP(t *testing.T) {
	fastPoll(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /profile/sshkeys":
			writeJSON(w, map[string]any{"data": []map[string]any{{"id": 1, "ssh_key": testPubKey}}})
		case "POST /linode/instances":
			writeJSON(w, map[string]any{"id": 303, "ipv4": []string{"192.168.128.5", "203.0.113.44"}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	got, err := (&linode{token: "tok", baseURL: srv.URL}).Create(context.Background(), Spec{Name: "web-1", Place: "eu-central", Size: "g6-nanode-1", SSHKey: testPubKey})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.IP != "203.0.113.44" {
		t.Fatalf("got IP %q, want 203.0.113.44", got.IP)
	}
}

func TestProvidersEscapeServerIDInFollowUpURLs(t *testing.T) {
	fastPoll(t)
	cases := []struct {
		name     string
		wantPath string
		make     func(url string) Provider
		handle   func(w http.ResponseWriter, r *http.Request, seen *[]string)
	}{
		{
			name:     "vultr",
			wantPath: "/instances/..%2Fadmin",
			make:     func(url string) Provider { return &vultr{token: "tok", baseURL: url} },
			handle: func(w http.ResponseWriter, r *http.Request, seen *[]string) {
				*seen = append(*seen, r.URL.EscapedPath())
				switch r.Method + " " + r.URL.EscapedPath() {
				case "GET /ssh-keys":
					writeJSON(w, map[string]any{"ssh_keys": []map[string]string{{"id": "k-1", "ssh_key": testPubKey}}})
				case "POST /instances":
					writeJSON(w, map[string]any{"instance": map[string]string{"id": "../admin", "main_ip": "0.0.0.0"}})
				case "GET /instances/..%2Fadmin":
					writeJSON(w, map[string]any{"instance": map[string]string{"id": "../admin", "main_ip": "203.0.113.33"}})
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			},
		},
		{
			name:     "scaleway",
			wantPath: "/instance/v1/zones/fr-par-1/servers/..%2Fadmin",
			make:     func(url string) Provider { return &scaleway{token: "tok", baseURL: url} },
			handle: func(w http.ResponseWriter, r *http.Request, seen *[]string) {
				*seen = append(*seen, r.URL.EscapedPath())
				switch r.Method + " " + r.URL.EscapedPath() {
				case "GET /account/v3/projects":
					writeJSON(w, map[string]any{"projects": []map[string]string{{"id": "proj-1", "name": "default"}}})
				case "GET /iam/v1alpha1/ssh-keys":
					writeJSON(w, map[string]any{"ssh_keys": []map[string]string{{"id": "k-1", "public_key": testPubKey}}})
				case "POST /instance/v1/zones/fr-par-1/servers":
					writeJSON(w, map[string]any{"server": map[string]any{"id": "../admin"}})
				case "POST /instance/v1/zones/fr-par-1/servers/..%2Fadmin/action":
					writeJSON(w, map[string]string{"status": "ok"})
				case "GET /instance/v1/zones/fr-par-1/servers/..%2Fadmin":
					writeJSON(w, map[string]any{"server": map[string]any{"id": "../admin", "public_ip": map[string]string{"address": "203.0.113.55"}}})
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			},
		},
		{
			name:     "upcloud",
			wantPath: "/server/..%2Fadmin",
			make:     func(url string) Provider { return &upcloud{token: "tok", baseURL: url} },
			handle: func(w http.ResponseWriter, r *http.Request, seen *[]string) {
				*seen = append(*seen, r.URL.EscapedPath())
				switch r.Method + " " + r.URL.EscapedPath() {
				case "GET /storage/template":
					writeJSON(w, map[string]any{"storages": map[string]any{"storage": []map[string]string{{"uuid": "u24", "title": "Ubuntu Server 24.04 LTS"}}}})
				case "GET /plan":
					writeJSON(w, map[string]any{"plans": map[string]any{"plan": []map[string]any{}}})
				case "POST /server":
					writeJSON(w, map[string]any{"server": map[string]any{"uuid": "../admin"}})
				case "GET /server/..%2Fadmin":
					writeJSON(w, map[string]any{"server": map[string]any{"uuid": "../admin", "ip_addresses": map[string]any{"ip_address": []map[string]string{{"access": "public", "address": "203.0.113.66", "family": "IPv4"}}}}})
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			},
		},
	}

	spec := Spec{Name: "web-1", Place: "fr-par-1", Size: "small", SSHKey: testPubKey}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var seen []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				tc.handle(w, r, &seen)
			}))
			defer srv.Close()

			got, err := tc.make(srv.URL).Create(context.Background(), spec)
			if err != nil {
				t.Fatalf("Create failed (seen %v): %v", seen, err)
			}
			if got.ID != "../admin" {
				t.Fatalf("got ID %q", got.ID)
			}
			if !slices.Contains(seen, tc.wantPath) {
				t.Fatalf("expected escaped path %q in %v", tc.wantPath, seen)
			}
		})
	}
}

func TestProviderErrorCleaningStripsControlCharsAndCapsRunes(t *testing.T) {
	token := "clean-secret-tok-987654"
	dirty := "bad\x1b[31m\r\n\x00\x7f " + token + " " + strings.Repeat("é", 250)

	cases := []struct {
		name string
		body []byte
	}{
		{
			name: "plain_text",
			body: []byte(dirty),
		},
		{
			name: "json_message",
			body: mustJSON(t, map[string]string{"message": dirty}),
		},
		{
			name: "json_error_string",
			body: mustJSON(t, map[string]string{"error": dirty}),
		},
		{
			name: "json_error_nested",
			body: mustJSON(t, map[string]any{"error": map[string]string{"error_message": dirty}}),
		},
		{
			name: "json_errors_list",
			body: mustJSON(t, map[string]any{"errors": []map[string]string{{"reason": dirty}}}),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write(tc.body)
			}))
			defer srv.Close()

			_, err := (&hetzner{token: token, baseURL: srv.URL}).Places(context.Background())
			if err == nil {
				t.Fatal("expected error")
			}
			var ae *apiError
			if !errors.As(err, &ae) {
				t.Fatalf("expected *apiError, got %T: %v", err, err)
			}
			assertTokenAbsent(t, tc.name, ae.body, token)
			if !utf8.ValidString(ae.body) {
				t.Fatalf("%s produced invalid UTF-8: %q", tc.name, ae.body)
			}
			if got := utf8.RuneCountInString(ae.body); got > maxErrorRunes {
				t.Fatalf("%s rune count = %d, want <= %d", tc.name, got, maxErrorRunes)
			}
			for _, r := range ae.body {
				if r < 0x20 || r == 0x7f {
					t.Fatalf("%s retained control char %U in %q", tc.name, r, ae.body)
				}
			}
		})
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestProviderErrorWrappingKinderbuchAndCancelPreserved(t *testing.T) {
	t.Run("malformed JSON uses Kinderbuch wording", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("{not-json"))
		}))
		defer srv.Close()

		_, err := (&hetzner{token: "tok", baseURL: srv.URL}).Places(context.Background())
		if err == nil {
			t.Fatal("expected error")
		}
		if !strings.Contains(err.Error(), "The server provider sent an answer") || !strings.Contains(err.Error(), "could not read") {
			t.Fatalf("expected Kinderbuch decode error, got: %v", err)
		}
	})

	t.Run("transport cancel preserves context.Canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, map[string]any{})
		}))
		defer srv.Close()

		_, err := (&hetzner{token: "tok-cancel-1", baseURL: srv.URL}).Places(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got: %v", err)
		}
		if !strings.Contains(err.Error(), "Could not reach the server provider") {
			t.Fatalf("expected Kinderbuch transport error, got: %v", err)
		}
	})

	t.Run("scrubbed transport cancel still preserves context.Canceled", func(t *testing.T) {
		prev := httpClient
		httpClient = &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return nil, errors.Join(errors.New("aborted with "+req.Header.Get("Authorization")), context.Canceled)
			}),
		}
		t.Cleanup(func() { httpClient = prev })

		err := doBearer(context.Background(), http.MethodGet, "https://api.example.test/v1", "cancel-secret-42", nil, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got: %v", err)
		}
		assertTokenAbsent(t, "scrubbed cancel", err.Error(), "cancel-secret-42")
	})
}

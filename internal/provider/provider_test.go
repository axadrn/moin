package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	testPubKey      = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMockKeyDataForProviderUnitTests1234567890 user@laptop"
	testPubKeyOther = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMockKeyDataForProviderUnitTests1234567890 other@box"
)

func fastPoll(t *testing.T) {
	t.Helper()
	prevInterval, prevTimeout := pollInterval, pollTimeout
	pollInterval = time.Millisecond
	pollTimeout = 2 * time.Second
	t.Cleanup(func() {
		pollInterval = prevInterval
		pollTimeout = prevTimeout
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	_ = json.NewEncoder(w).Encode(v)
}

func runKeyModes(t *testing.T, fn func(t *testing.T, reuseKey bool)) {
	t.Helper()
	for _, reuseKey := range []bool{false, true} {
		name := "upload_key"
		if reuseKey {
			name = "reuse_key"
		}
		t.Run(name, func(t *testing.T) {
			fn(t, reuseKey)
		})
	}
}

func verifyProviderCreate(t *testing.T, p Provider, wantPlaces int, wantPlace, wantSize, wantID, wantIP string) {
	t.Helper()
	places, err := p.Places(context.Background())
	if err != nil || len(places) != wantPlaces || places[0].ID != wantPlace {
		t.Fatalf("Places = %v, %v", places, err)
	}
	sizes, err := p.Sizes(context.Background(), wantPlace)
	if err != nil || len(sizes) != 2 || sizes[0].ID != wantSize {
		t.Fatalf("Sizes = %v, %v", sizes, err)
	}
	got, err := p.Create(context.Background(), Spec{Name: "web-1", Place: wantPlace, Size: wantSize, SSHKey: testPubKey})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.ID != wantID || got.IP != wantIP {
		t.Fatalf("got %+v", got)
	}
}

func TestEnvVarAndNew(t *testing.T) {
	wantEnv := map[string]string{
		"hetzner":      "HCLOUD_TOKEN",
		"digitalocean": "DIGITALOCEAN_ACCESS_TOKEN",
		"vultr":        "VULTR_API_KEY",
		"linode":       "LINODE_TOKEN",
		"scaleway":     "SCW_SECRET_KEY",
		"upcloud":      "UPCLOUD_TOKEN",
	}
	for _, name := range Names {
		if got := EnvVar(name); got != wantEnv[name] {
			t.Fatalf("EnvVar(%q) = %q, want %q", name, got, wantEnv[name])
		}
		p, err := New(name, "tok-123")
		if err != nil || p == nil {
			t.Fatalf("New(%q) failed: %v", name, err)
		}
	}
	if EnvVar("unknown") != "" {
		t.Fatal("expected empty EnvVar for unknown provider")
	}
	if _, err := New("hetzner", "   "); err == nil {
		t.Fatal("expected error for empty token")
	}
	if _, err := New("unknown", "tok"); err == nil {
		t.Fatal("expected error for unknown provider")
	}
}

func TestSameKeyAndKeyLabel(t *testing.T) {
	if !sameKey(testPubKey, testPubKeyOther) {
		t.Fatal("expected keys with same material and different comments to match")
	}
	if sameKey(testPubKey, "ssh-ed25519 AAAADifferentKey") {
		t.Fatal("expected different keys not to match")
	}
	label := keyLabel(testPubKey)
	if !strings.HasPrefix(label, "moin-") {
		t.Fatalf("unexpected keyLabel %q", label)
	}
	if label != keyLabel(testPubKeyOther) {
		t.Fatalf("expected deterministic keyLabel regardless of comment: %q vs %q", label, keyLabel(testPubKeyOther))
	}
}

func mockHetznerServer(t *testing.T, reuseKey bool, uploadedKey *bool, polls *int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer h-tok" {
			t.Errorf("bad auth header: %q", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /locations":
			writeJSON(w, map[string]any{"locations": []map[string]any{{"name": "fsn1", "city": "Falkenstein", "country": "DE"}}})
		case "GET /server_types":
			price := func(gross string) []map[string]any {
				return []map[string]any{{"location": "fsn1", "price_monthly": map[string]string{"gross": gross}}}
			}
			writeJSON(w, map[string]any{"server_types": []map[string]any{
				{"name": "cx32", "cores": 4, "memory": 8, "disk": 80, "architecture": "x86", "deprecated": false, "prices": price("8.09")},
				{"name": "cx22", "cores": 2, "memory": 4, "disk": 40, "architecture": "x86", "deprecated": false, "prices": price("4.51")},
				{"name": "cx11", "cores": 1, "memory": 2, "disk": 20, "architecture": "x86", "deprecated": true, "prices": price("3.00")},
			}})
		case "GET /ssh_keys":
			keys := []map[string]any{}
			if reuseKey {
				keys = append(keys, map[string]any{"id": 77, "public_key": testPubKeyOther})
			}
			writeJSON(w, map[string]any{"ssh_keys": keys})
		case "POST /ssh_keys":
			*uploadedKey = true
			writeJSON(w, map[string]any{"ssh_key": map[string]any{"id": 88}})
		case "POST /servers":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["name"] != "web-1" || body["location"] != "fsn1" || body["server_type"] != "cx22" {
				t.Errorf("unexpected create body: %#v", body)
			}
			writeJSON(w, map[string]any{"server": map[string]any{"id": 101, "public_net": map[string]any{"ipv4": map[string]string{"ip": ""}}}})
		case "GET /servers/101":
			*polls++
			ip := ""
			if *polls >= 2 {
				ip = "203.0.113.11"
			}
			writeJSON(w, map[string]any{"server": map[string]any{"id": 101, "public_net": map[string]any{"ipv4": map[string]string{"ip": ip}}}})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestHetzner(t *testing.T) {
	fastPoll(t)
	runKeyModes(t, func(t *testing.T, reuseKey bool) {
		uploadedKey := false
		polls := 0
		srv := mockHetznerServer(t, reuseKey, &uploadedKey, &polls)
		defer srv.Close()

		verifyProviderCreate(t, &hetzner{token: "h-tok", baseURL: srv.URL}, 1, "fsn1", "cx22", "101", "203.0.113.11")
		if uploadedKey == reuseKey {
			t.Fatalf("uploadedKey=%v want %v", uploadedKey, !reuseKey)
		}
		if polls < 2 {
			t.Fatalf("expected IP polling, got %d polls", polls)
		}
	})
}

func mockDigitalOceanServer(t *testing.T, reuseKey bool, uploadedKey *bool, polls *int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer do-tok" {
			t.Errorf("bad auth header: %q", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /regions":
			writeJSON(w, map[string]any{"regions": []map[string]any{
				{"slug": "fra1", "name": "Frankfurt 1", "available": true},
				{"slug": "old1", "name": "Unavailable", "available": false},
			}})
		case "GET /sizes":
			writeJSON(w, map[string]any{"sizes": []map[string]any{
				{"slug": "s-2vcpu-4gb", "memory": 4096, "vcpus": 2, "disk": 80, "price_monthly": 24, "regions": []string{"fra1"}, "available": true},
				{"slug": "s-1vcpu-1gb", "memory": 1024, "vcpus": 1, "disk": 25, "price_monthly": 6, "regions": []string{"fra1"}, "available": true},
				{"slug": "s-other", "memory": 1024, "vcpus": 1, "disk": 25, "price_monthly": 4, "regions": []string{"nyc3"}, "available": true},
			}})
		case "GET /account/keys":
			keys := []map[string]any{}
			if reuseKey {
				keys = append(keys, map[string]any{"id": 5, "public_key": testPubKeyOther})
			}
			writeJSON(w, map[string]any{"ssh_keys": keys})
		case "POST /account/keys":
			*uploadedKey = true
			writeJSON(w, map[string]any{"ssh_key": map[string]any{"id": 6}})
		case "POST /droplets":
			writeJSON(w, map[string]any{"droplet": map[string]any{"id": 202}})
		case "GET /droplets/202":
			*polls++
			v4 := []map[string]string{{"ip_address": "10.0.0.2", "type": "private"}}
			if *polls >= 2 {
				v4 = append(v4, map[string]string{"ip_address": "203.0.113.22", "type": "public"})
			}
			writeJSON(w, map[string]any{"droplet": map[string]any{"id": 202, "networks": map[string]any{"v4": v4}}})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestDigitalOcean(t *testing.T) {
	fastPoll(t)
	runKeyModes(t, func(t *testing.T, reuseKey bool) {
		uploadedKey := false
		polls := 0
		srv := mockDigitalOceanServer(t, reuseKey, &uploadedKey, &polls)
		defer srv.Close()

		verifyProviderCreate(t, &digitalocean{token: "do-tok", baseURL: srv.URL}, 1, "fra1", "s-1vcpu-1gb", "202", "203.0.113.22")
		if uploadedKey == reuseKey {
			t.Fatalf("uploadedKey=%v want %v", uploadedKey, !reuseKey)
		}
		if polls < 2 {
			t.Fatalf("expected IP polling, got %d polls", polls)
		}
	})
}

func mockVultrServer(t *testing.T, reuseKey bool, uploadedKey *bool, polls *int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer v-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			writeJSON(w, map[string]string{"error": "Invalid API token"})
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /regions":
			writeJSON(w, map[string]any{"regions": []map[string]string{{"id": "fra", "city": "Frankfurt", "country": "DE"}}})
		case "GET /plans":
			writeJSON(w, map[string]any{"plans": []map[string]any{
				{"id": "vc2-2c-4gb", "vcpu_count": 2, "ram": 4096, "disk": 80, "monthly_cost": 20, "locations": []string{"fra"}},
				{"id": "vc2-1c-1gb", "vcpu_count": 1, "ram": 1024, "disk": 25, "monthly_cost": 5, "locations": []string{"fra"}},
			}})
		case "GET /ssh-keys":
			keys := []map[string]string{}
			if reuseKey {
				keys = append(keys, map[string]string{"id": "k-1", "ssh_key": testPubKeyOther})
			}
			writeJSON(w, map[string]any{"ssh_keys": keys})
		case "POST /ssh-keys":
			*uploadedKey = true
			writeJSON(w, map[string]any{"ssh_key": map[string]string{"id": "k-2"}})
		case "POST /instances":
			writeJSON(w, map[string]any{"instance": map[string]string{"id": "inst-1", "main_ip": "0.0.0.0"}})
		case "GET /instances/inst-1":
			*polls++
			ip := "0.0.0.0"
			if *polls >= 2 {
				ip = "203.0.113.33"
			}
			writeJSON(w, map[string]any{"instance": map[string]string{"id": "inst-1", "main_ip": ip}})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestVultr(t *testing.T) {
	fastPoll(t)
	runKeyModes(t, func(t *testing.T, reuseKey bool) {
		uploadedKey := false
		polls := 0
		srv := mockVultrServer(t, reuseKey, &uploadedKey, &polls)
		defer srv.Close()

		verifyProviderCreate(t, &vultr{token: "v-tok", baseURL: srv.URL}, 1, "fra", "vc2-1c-1gb", "inst-1", "203.0.113.33")
		if uploadedKey == reuseKey {
			t.Fatalf("uploadedKey=%v want %v", uploadedKey, !reuseKey)
		}
		if polls < 2 {
			t.Fatalf("expected IP polling, got %d polls", polls)
		}

		bad := &vultr{token: "wrong", baseURL: srv.URL}
		_, err := bad.Places(context.Background())
		if err == nil || !strings.Contains(err.Error(), "Access Control") {
			t.Fatalf("expected Vultr IP allowlist hint, got: %v", err)
		}
	})
}

func mockLinodeServer(t *testing.T, reuseKey bool, uploadedKey *bool, polls *int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer l-tok" {
			t.Errorf("bad auth header: %q", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /regions":
			writeJSON(w, map[string]any{"data": []map[string]string{
				{"id": "eu-central", "label": "Frankfurt, DE", "status": "ok"},
				{"id": "down", "label": "Outage", "status": "outage"},
			}})
		case "GET /linode/types":
			writeJSON(w, map[string]any{"data": []map[string]any{
				{"id": "g6-standard-1", "vcpus": 1, "memory": 2048, "disk": 51200, "price": map[string]float64{"monthly": 12}},
				{"id": "g6-nanode-1", "vcpus": 1, "memory": 1024, "disk": 25600, "price": map[string]float64{"monthly": 5}},
			}})
		case "GET /profile/sshkeys":
			keys := []map[string]any{}
			if reuseKey {
				keys = append(keys, map[string]any{"id": 1, "ssh_key": testPubKeyOther})
			}
			writeJSON(w, map[string]any{"data": keys})
		case "POST /profile/sshkeys":
			*uploadedKey = true
			writeJSON(w, map[string]any{"id": 2})
		case "POST /linode/instances":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if pass, _ := body["root_pass"].(string); len(pass) < 16 {
				t.Errorf("expected generated root_pass, got %q", pass)
			}
			writeJSON(w, map[string]any{"id": 303, "ipv4": []string{}})
		case "GET /linode/instances/303":
			*polls++
			ips := []string{}
			if *polls >= 2 {
				ips = []string{"203.0.113.44"}
			}
			writeJSON(w, map[string]any{"id": 303, "ipv4": ips})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestLinode(t *testing.T) {
	fastPoll(t)
	runKeyModes(t, func(t *testing.T, reuseKey bool) {
		uploadedKey := false
		polls := 0
		srv := mockLinodeServer(t, reuseKey, &uploadedKey, &polls)
		defer srv.Close()

		verifyProviderCreate(t, &linode{token: "l-tok", baseURL: srv.URL}, 1, "eu-central", "g6-nanode-1", "303", "203.0.113.44")
		if uploadedKey == reuseKey {
			t.Fatalf("uploadedKey=%v want %v", uploadedKey, !reuseKey)
		}
		if polls < 2 {
			t.Fatalf("expected IP polling, got %d polls", polls)
		}
	})
}

func mockScalewayServer(t *testing.T, reuseKey bool, uploadedKey, poweredOn *bool, polls *int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Auth-Token") != "scw-tok" {
			t.Errorf("bad X-Auth-Token header: %q", r.Header.Get("X-Auth-Token"))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /account/v3/projects":
			writeJSON(w, map[string]any{"projects": []map[string]string{
				{"id": "proj-other", "name": "staging"},
				{"id": "proj-def", "name": "default"},
			}})
		case "GET /instance/v1/zones/fr-par-1/products/servers":
			writeJSON(w, map[string]any{"servers": map[string]any{
				"DEV1-M": map[string]any{"ncpus": 3, "ram": int64(4294967296), "monthly_price": 17.99, "volumes_constraint": map[string]int64{"min_size": 40000000000}},
				"DEV1-S": map[string]any{"ncpus": 2, "ram": int64(2147483648), "monthly_price": 8.99, "volumes_constraint": map[string]int64{"min_size": 20000000000}},
				"OLD":    map[string]any{"ncpus": 1, "ram": int64(1073741824), "monthly_price": 1.00, "end_of_service": true},
			}})
		case "GET /iam/v1alpha1/ssh-keys":
			if r.URL.Query().Get("project_id") != "proj-def" {
				t.Errorf("unexpected project_id query: %q", r.URL.RawQuery)
			}
			keys := []map[string]string{}
			if reuseKey {
				keys = append(keys, map[string]string{"id": "k-1", "public_key": testPubKeyOther})
			}
			writeJSON(w, map[string]any{"ssh_keys": keys})
		case "POST /iam/v1alpha1/ssh-keys":
			*uploadedKey = true
			writeJSON(w, map[string]string{"id": "k-2"})
		case "POST /instance/v1/zones/fr-par-1/servers":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["project"] != "proj-def" {
				t.Errorf("expected default project proj-def, got %v", body["project"])
			}
			writeJSON(w, map[string]any{"server": map[string]any{"id": "scw-1", "public_ip": map[string]string{"address": ""}}})
		case "POST /instance/v1/zones/fr-par-1/servers/scw-1/action":
			*poweredOn = true
			writeJSON(w, map[string]string{"status": "ok"})
		case "GET /instance/v1/zones/fr-par-1/servers/scw-1":
			*polls++
			ip := ""
			if *polls >= 2 {
				ip = "203.0.113.55"
			}
			writeJSON(w, map[string]any{"server": map[string]any{"id": "scw-1", "public_ip": map[string]string{"address": ip}}})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestScaleway(t *testing.T) {
	fastPoll(t)
	runKeyModes(t, func(t *testing.T, reuseKey bool) {
		uploadedKey := false
		poweredOn := false
		polls := 0
		srv := mockScalewayServer(t, reuseKey, &uploadedKey, &poweredOn, &polls)
		defer srv.Close()

		verifyProviderCreate(t, &scaleway{token: "scw-tok", baseURL: srv.URL}, len(scalewayPlaces), "fr-par-1", "DEV1-S", "scw-1", "203.0.113.55")
		if !poweredOn {
			t.Fatal("expected poweron action to be called")
		}
		if uploadedKey == reuseKey {
			t.Fatalf("uploadedKey=%v want %v", uploadedKey, !reuseKey)
		}
		if polls < 2 {
			t.Fatalf("expected IP polling, got %d polls", polls)
		}
	})
}

func mockUpCloudServer(t *testing.T, polls *int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer up-tok" {
			t.Errorf("bad auth header: %q", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /zone":
			writeJSON(w, map[string]any{"zones": map[string]any{"zone": []map[string]string{
				{"id": "de-fra1", "description": "Frankfurt #1", "public": "yes"},
				{"id": "priv-1", "description": "Private", "public": "no"},
			}}})
		case "GET /plan":
			writeJSON(w, map[string]any{"plans": map[string]any{"plan": []map[string]any{
				{"name": "2xCPU-4GB", "core_number": 2, "memory_amount": 4096, "storage_size": 80},
				{"name": "1xCPU-1GB", "core_number": 1, "memory_amount": 1024, "storage_size": 25},
			}}})
		case "GET /storage/template":
			writeJSON(w, map[string]any{"storages": map[string]any{"storage": []map[string]string{
				{"uuid": "tmpl-debian", "title": "Debian GNU/Linux 12"},
				{"uuid": "tmpl-u24", "title": "Ubuntu Server 24.04 LTS (Noble Numbat)"},
			}}})
		case "POST /server":
			var body struct {
				Server struct {
					Metadata       string `json:"metadata"`
					StorageDevices struct {
						StorageDevice []struct {
							Storage string `json:"storage"`
							Size    int    `json:"size"`
						} `json:"storage_device"`
					} `json:"storage_devices"`
					LoginUser struct {
						SSHKeys struct {
							SSHKey []string `json:"ssh_key"`
						} `json:"ssh_keys"`
					} `json:"login_user"`
				} `json:"server"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Server.Metadata != "yes" {
				t.Errorf("expected metadata=yes, got %q", body.Server.Metadata)
			}
			devs := body.Server.StorageDevices.StorageDevice
			if len(devs) != 1 || devs[0].Storage != "tmpl-u24" || devs[0].Size != 25 {
				t.Errorf("unexpected storage_devices: %+v", devs)
			}
			keys := body.Server.LoginUser.SSHKeys.SSHKey
			if len(keys) != 1 || keys[0] != testPubKey {
				t.Errorf("unexpected ssh_keys: %+v", keys)
			}
			writeJSON(w, map[string]any{"server": map[string]any{"uuid": "up-1"}})
		case "GET /server/up-1":
			*polls++
			addrs := []map[string]string{{"access": "private", "address": "10.0.0.5", "family": "IPv4"}}
			if *polls >= 2 {
				addrs = append(addrs, map[string]string{"access": "public", "address": "203.0.113.66", "family": "IPv4"})
			}
			writeJSON(w, map[string]any{"server": map[string]any{"uuid": "up-1", "ip_addresses": map[string]any{"ip_address": addrs}}})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestUpCloud(t *testing.T) {
	fastPoll(t)
	polls := 0
	srv := mockUpCloudServer(t, &polls)
	defer srv.Close()

	verifyProviderCreate(t, &upcloud{token: "up-tok", baseURL: srv.URL}, 1, "de-fra1", "1xCPU-1GB", "up-1", "203.0.113.66")
	if polls < 2 {
		t.Fatalf("expected IP polling, got %d polls", polls)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestRedirectsRefused(t *testing.T) {
	targetHit := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusFound)
	}))
	defer redirect.Close()

	scw := &scaleway{token: "scw-secret-tok", baseURL: redirect.URL}
	if _, err := scw.Places(context.Background()); err == nil {
		t.Fatal("expected redirect error for scaleway")
	}
	if targetHit {
		t.Fatal("redirect target was contacted by scaleway")
	}

	hz := &hetzner{token: "hz-secret-tok", baseURL: redirect.URL}
	if _, err := hz.Places(context.Background()); err == nil {
		t.Fatal("expected redirect error for hetzner")
	}
	if targetHit {
		t.Fatal("redirect target was contacted by hetzner")
	}
}

func TestErrorsScrubAuthTokens(t *testing.T) {
	t.Run("echoed bearer and X-Auth-Token in API error body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			writeJSON(w, map[string]string{
				"message": "bad auth: " + r.Header.Get("Authorization") + " " + r.Header.Get("X-Auth-Token"),
			})
		}))
		defer srv.Close()

		hz := &hetzner{token: "hetzner-secret-xyz", baseURL: srv.URL}
		_, err := hz.Places(context.Background())
		if err == nil {
			t.Fatal("expected error")
		}
		if strings.Contains(err.Error(), "hetzner-secret-xyz") {
			t.Fatalf("bearer token leaked in error: %v", err)
		}

		scw := &scaleway{token: "scaleway-secret-abc", baseURL: srv.URL}
		_, err = scw.Places(context.Background())
		if err == nil {
			t.Fatal("expected error")
		}
		if strings.Contains(err.Error(), "scaleway-secret-abc") {
			t.Fatalf("X-Auth-Token leaked in error: %v", err)
		}
	})

	t.Run("transport error containing token", func(t *testing.T) {
		prev := httpClient
		httpClient = &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return nil, errors.New("dial failed with header " + req.Header.Get("Authorization") + " " + req.Header.Get("X-Auth-Token"))
			}),
		}
		t.Cleanup(func() { httpClient = prev })

		err := doJSON(context.Background(), http.MethodGet, "https://api.example.test/v1", map[string]string{
			"Authorization": "Bearer transport-bearer-999",
			"X-Auth-Token":  "transport-scw-888",
		}, nil, nil)
		if err == nil {
			t.Fatal("expected transport error")
		}
		if strings.Contains(err.Error(), "transport-bearer-999") || strings.Contains(err.Error(), "transport-scw-888") {
			t.Fatalf("secret leaked in transport error: %v", err)
		}
		if !strings.Contains(err.Error(), "[REDACTED]") {
			t.Fatalf("expected redacted marker in error: %v", err)
		}
	})
}

func TestWaitIPRetriesTransientErrors(t *testing.T) {
	fastPoll(t)

	t.Run("recovers after transient errors", func(t *testing.T) {
		calls := 0
		ip, err := waitIP(context.Background(), "", func(context.Context) (string, error) {
			calls++
			if calls < maxPollErrors {
				return "", errors.New("temporary 502")
			}
			return "203.0.113.10", nil
		})
		if err != nil || ip != "203.0.113.10" || calls != maxPollErrors {
			t.Fatalf("waitIP = (%q, %v) after %d calls", ip, err, calls)
		}
	})

	t.Run("resets consecutive error count on clean poll", func(t *testing.T) {
		calls := 0
		ip, err := waitIP(context.Background(), "", func(context.Context) (string, error) {
			calls++
			switch calls {
			case 1, 2, 3, 5, 6, 7:
				return "", errors.New("temporary glitch")
			case 4:
				return "", nil
			default:
				return "203.0.113.12", nil
			}
		})
		if err != nil || ip != "203.0.113.12" || calls != 8 {
			t.Fatalf("waitIP = (%q, %v) after %d calls", ip, err, calls)
		}
	})

	t.Run("fails after max consecutive errors", func(t *testing.T) {
		calls := 0
		_, err := waitIP(context.Background(), "", func(context.Context) (string, error) {
			calls++
			return "", errors.New("permanent 500")
		})
		if err == nil || !strings.Contains(err.Error(), "permanent 500") || calls != maxPollErrors {
			t.Fatalf("waitIP err = %v after %d calls, want %d", err, calls, maxPollErrors)
		}
	})

	t.Run("stops immediately when context is canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		calls := 0
		_, err := waitIP(ctx, "", func(context.Context) (string, error) {
			calls++
			cancel()
			return "", context.Canceled
		})
		if !errors.Is(err, context.Canceled) || calls != 1 {
			t.Fatalf("waitIP err = %v after %d calls, want 1", err, calls)
		}
	})
}

func TestCreateReturnsCreatedIDOnPostCreateError(t *testing.T) {
	fastPoll(t)
	spec := Spec{Name: "web-1", Place: "zone-1", Size: "small", SSHKey: testPubKey}

	cases := []struct {
		name   string
		wantID string
		make   func(url string) Provider
		handle func(w http.ResponseWriter, r *http.Request)
	}{
		{
			name:   "hetzner poll error",
			wantID: "101",
			make:   func(url string) Provider { return &hetzner{token: "tok", baseURL: url} },
			handle: func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /ssh_keys":
					writeJSON(w, map[string]any{"ssh_keys": []map[string]any{{"id": 7, "public_key": testPubKey}}})
				case "POST /servers":
					writeJSON(w, map[string]any{"server": map[string]any{"id": 101}})
				default:
					w.WriteHeader(http.StatusInternalServerError)
				}
			},
		},
		{
			name:   "digitalocean poll error",
			wantID: "202",
			make:   func(url string) Provider { return &digitalocean{token: "tok", baseURL: url} },
			handle: func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /account/keys":
					writeJSON(w, map[string]any{"ssh_keys": []map[string]any{{"id": 5, "public_key": testPubKey}}})
				case "POST /droplets":
					writeJSON(w, map[string]any{"droplet": map[string]any{"id": 202}})
				default:
					w.WriteHeader(http.StatusInternalServerError)
				}
			},
		},
		{
			name:   "vultr poll error",
			wantID: "inst-1",
			make:   func(url string) Provider { return &vultr{token: "tok", baseURL: url} },
			handle: func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /ssh-keys":
					writeJSON(w, map[string]any{"ssh_keys": []map[string]string{{"id": "k-1", "ssh_key": testPubKey}}})
				case "POST /instances":
					writeJSON(w, map[string]any{"instance": map[string]string{"id": "inst-1", "main_ip": "0.0.0.0"}})
				default:
					w.WriteHeader(http.StatusInternalServerError)
				}
			},
		},
		{
			name:   "linode poll error",
			wantID: "303",
			make:   func(url string) Provider { return &linode{token: "tok", baseURL: url} },
			handle: func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /profile/sshkeys":
					writeJSON(w, map[string]any{"data": []map[string]any{{"id": 1, "ssh_key": testPubKey}}})
				case "POST /linode/instances":
					writeJSON(w, map[string]any{"id": 303, "ipv4": []string{}})
				default:
					w.WriteHeader(http.StatusInternalServerError)
				}
			},
		},
		{
			name:   "scaleway poweron error",
			wantID: "scw-1",
			make:   func(url string) Provider { return &scaleway{token: "tok", baseURL: url} },
			handle: func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /account/v3/projects":
					writeJSON(w, map[string]any{"projects": []map[string]string{{"id": "proj-1", "name": "default"}}})
				case "GET /iam/v1alpha1/ssh-keys":
					writeJSON(w, map[string]any{"ssh_keys": []map[string]string{{"id": "k-1", "public_key": testPubKey}}})
				case "POST /instance/v1/zones/zone-1/servers":
					writeJSON(w, map[string]any{"server": map[string]any{"id": "scw-1"}})
				default:
					w.WriteHeader(http.StatusInternalServerError)
				}
			},
		},
		{
			name:   "scaleway poll error",
			wantID: "scw-2",
			make:   func(url string) Provider { return &scaleway{token: "tok", baseURL: url} },
			handle: func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /account/v3/projects":
					writeJSON(w, map[string]any{"projects": []map[string]string{{"id": "proj-1", "name": "default"}}})
				case "GET /iam/v1alpha1/ssh-keys":
					writeJSON(w, map[string]any{"ssh_keys": []map[string]string{{"id": "k-1", "public_key": testPubKey}}})
				case "POST /instance/v1/zones/zone-1/servers":
					writeJSON(w, map[string]any{"server": map[string]any{"id": "scw-2"}})
				case "POST /instance/v1/zones/zone-1/servers/scw-2/action":
					writeJSON(w, map[string]string{"status": "ok"})
				default:
					w.WriteHeader(http.StatusInternalServerError)
				}
			},
		},
		{
			name:   "upcloud poll error",
			wantID: "up-1",
			make:   func(url string) Provider { return &upcloud{token: "tok", baseURL: url} },
			handle: func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /storage/template":
					writeJSON(w, map[string]any{"storages": map[string]any{"storage": []map[string]string{{"uuid": "u24", "title": "Ubuntu Server 24.04 LTS"}}}})
				case "GET /plan":
					writeJSON(w, map[string]any{"plans": map[string]any{"plan": []map[string]any{}}})
				case "POST /server":
					writeJSON(w, map[string]any{"server": map[string]any{"uuid": "up-1"}})
				default:
					w.WriteHeader(http.StatusInternalServerError)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(tc.handle))
			defer srv.Close()
			got, err := tc.make(srv.URL).Create(context.Background(), spec)
			if err == nil {
				t.Fatal("expected error")
			}
			if got.ID != tc.wantID || got.IP != "" {
				t.Fatalf("got %+v, want ID=%q IP=\"\"", got, tc.wantID)
			}
		})
	}
}

func TestUpCloudCreateFetchesPlanStorageSizeDirectly(t *testing.T) {
	fastPoll(t)
	polls := 0
	srv := mockUpCloudServer(t, &polls)
	defer srv.Close()

	got, err := (&upcloud{token: "up-tok", baseURL: srv.URL}).Create(context.Background(), Spec{
		Name:   "web-1",
		Place:  "de-fra1",
		Size:   "1xCPU-1GB",
		SSHKey: testPubKey,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.ID != "up-1" || got.IP != "203.0.113.66" {
		t.Fatalf("got %+v", got)
	}
}

func TestLinodeRegionalPricing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"data": []map[string]any{
			{
				"id": "g6-nanode-1", "vcpus": 1, "memory": 1024, "disk": 25600,
				"price": map[string]float64{"monthly": 5},
				"region_prices": []map[string]any{
					{"id": "br-gru", "hourly": 0.0105, "monthly": 7},
					{"id": "id-cgk", "hourly": 0.009, "monthly": nil},
				},
			},
			{
				"id": "g6-standard-1", "vcpus": 1, "memory": 2048, "disk": 51200,
				"price": map[string]float64{"monthly": 12},
				"region_prices": []map[string]any{
					{"id": "br-gru", "hourly": 0.009, "monthly": 6},
				},
			},
		}})
	}))
	defer srv.Close()

	l := &linode{token: "l-tok", baseURL: srv.URL}

	regional, err := l.Sizes(context.Background(), "br-gru")
	if err != nil {
		t.Fatalf("Sizes(br-gru): %v", err)
	}
	if len(regional) != 2 || regional[0].ID != "g6-standard-1" || regional[0].Price != "$6/mo" || regional[1].ID != "g6-nanode-1" || regional[1].Price != "$7/mo" {
		t.Fatalf("unexpected regional sizes: %+v", regional)
	}

	base, err := l.Sizes(context.Background(), "eu-central")
	if err != nil {
		t.Fatalf("Sizes(eu-central): %v", err)
	}
	if len(base) != 2 || base[0].ID != "g6-nanode-1" || base[0].Price != "$5/mo" || base[1].ID != "g6-standard-1" || base[1].Price != "$12/mo" {
		t.Fatalf("unexpected base sizes: %+v", base)
	}

	nullRegional, err := l.Sizes(context.Background(), "id-cgk")
	if err != nil {
		t.Fatalf("Sizes(id-cgk): %v", err)
	}
	if len(nullRegional) != 2 || nullRegional[0].ID != "g6-nanode-1" || nullRegional[0].Price != "$5/mo" {
		t.Fatalf("expected fallback to base price on null regional monthly, got: %+v", nullRegional)
	}
}

func TestHetznerSSHKeyPagination(t *testing.T) {
	t.Run("finds existing key on page 2", func(t *testing.T) {
		uploaded := false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method + " " + r.URL.Path {
			case "GET /ssh_keys":
				if r.URL.Query().Get("page") == "1" {
					writeJSON(w, map[string]any{
						"ssh_keys": []map[string]any{{"id": 10, "public_key": "ssh-ed25519 AAAAOtherKey"}},
						"meta":     map[string]any{"pagination": map[string]any{"next_page": 2}},
					})
					return
				}
				writeJSON(w, map[string]any{
					"ssh_keys": []map[string]any{{"id": 77, "public_key": testPubKeyOther}},
					"meta":     map[string]any{"pagination": map[string]any{"next_page": nil}},
				})
			case "POST /ssh_keys":
				uploaded = true
				writeJSON(w, map[string]any{"ssh_key": map[string]any{"id": 88}})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		id, err := (&hetzner{token: "h-tok", baseURL: srv.URL}).ensureKey(context.Background(), testPubKey)
		if err != nil {
			t.Fatalf("ensureKey: %v", err)
		}
		if id != 77 || uploaded {
			t.Fatalf("got id=%d uploaded=%v, want 77 false", id, uploaded)
		}
	})

	t.Run("caps pagination at maxPages", func(t *testing.T) {
		pages := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method + " " + r.URL.Path {
			case "GET /ssh_keys":
				pages++
				writeJSON(w, map[string]any{
					"ssh_keys": []map[string]any{{"id": pages, "public_key": "ssh-ed25519 AAAAOtherKey"}},
					"meta":     map[string]any{"pagination": map[string]any{"next_page": pages + 1}},
				})
			case "POST /ssh_keys":
				writeJSON(w, map[string]any{"ssh_key": map[string]any{"id": 999}})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		id, err := (&hetzner{token: "h-tok", baseURL: srv.URL}).ensureKey(context.Background(), testPubKey)
		if err != nil {
			t.Fatalf("ensureKey: %v", err)
		}
		if pages != maxPages || id != 999 {
			t.Fatalf("pages=%d id=%d, want %d 999", pages, id, maxPages)
		}
	})
}

func TestScalewayPagination(t *testing.T) {
	t.Run("finds default project and SSH key on page 2", func(t *testing.T) {
		uploaded := false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method + " " + r.URL.Path {
			case "GET /account/v3/projects":
				if r.URL.Query().Get("page") == "1" {
					writeJSON(w, map[string]any{
						"projects":    []map[string]string{{"id": "proj-1", "name": "staging"}},
						"total_count": 2,
					})
					return
				}
				writeJSON(w, map[string]any{
					"projects":    []map[string]string{{"id": "proj-def", "name": "default"}},
					"total_count": 2,
				})
			case "GET /iam/v1alpha1/ssh-keys":
				if r.URL.Query().Get("page") == "1" {
					writeJSON(w, map[string]any{
						"ssh_keys":    []map[string]string{{"id": "k-1", "public_key": "ssh-ed25519 AAAAOtherKey"}},
						"total_count": 2,
					})
					return
				}
				writeJSON(w, map[string]any{
					"ssh_keys":    []map[string]string{{"id": "k-2", "public_key": testPubKeyOther}},
					"total_count": 2,
				})
			case "POST /iam/v1alpha1/ssh-keys":
				uploaded = true
				writeJSON(w, map[string]string{"id": "k-3"})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		scw := &scaleway{token: "scw-tok", baseURL: srv.URL}
		projID, err := scw.project(context.Background())
		if err != nil {
			t.Fatalf("project: %v", err)
		}
		if projID != "proj-def" {
			t.Fatalf("got project %q, want proj-def", projID)
		}
		if err := scw.ensureKey(context.Background(), projID, testPubKey); err != nil {
			t.Fatalf("ensureKey: %v", err)
		}
		if uploaded {
			t.Fatal("expected existing key on page 2 to be reused without upload")
		}
	})

	t.Run("caps project and key pagination at maxPages", func(t *testing.T) {
		projPages := 0
		keyPages := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method + " " + r.URL.Path {
			case "GET /account/v3/projects":
				projPages++
				writeJSON(w, map[string]any{
					"projects":    []map[string]string{{"id": "proj-1", "name": "other"}},
					"total_count": 999999,
				})
			case "GET /iam/v1alpha1/ssh-keys":
				keyPages++
				writeJSON(w, map[string]any{
					"ssh_keys":    []map[string]string{{"id": "k-1", "public_key": "ssh-ed25519 AAAAOtherKey"}},
					"total_count": 999999,
				})
			case "POST /iam/v1alpha1/ssh-keys":
				writeJSON(w, map[string]string{"id": "k-new"})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		scw := &scaleway{token: "scw-tok", baseURL: srv.URL}
		projID, err := scw.project(context.Background())
		if err != nil {
			t.Fatalf("project: %v", err)
		}
		if projPages != maxPages || projID != "proj-1" {
			t.Fatalf("projPages=%d projID=%q, want %d proj-1", projPages, projID, maxPages)
		}
		if err := scw.ensureKey(context.Background(), projID, testPubKey); err != nil {
			t.Fatalf("ensureKey: %v", err)
		}
		if keyPages != maxPages {
			t.Fatalf("keyPages=%d, want %d", keyPages, maxPages)
		}
	})
}

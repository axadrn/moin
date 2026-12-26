package netutil

import (
	"errors"
	"net/netip"
	"testing"
)

func TestIsPublicIP(t *testing.T) {
	if IsPublicIP(netip.Addr{}) {
		t.Error("IsPublicIP(zero) = true, want false")
	}
	cases := map[string]bool{
		"203.0.113.7":        true,
		"::ffff:203.0.113.7": true,
		"2a01:4f8::1":        true,
		"0.0.0.0":            false,
		"0.1.2.3":            false,
		"0.255.255.255":      false,
		"::ffff:0.1.2.3":     false,
		"10.0.0.4":           false,
		"172.16.0.1":         false,
		"192.168.1.2":        false,
		"100.64.0.1":         false,
		"100.101.102.3":      false,
		"127.0.0.1":          false,
		"::ffff:127.0.0.1":   false,
		"169.254.169.254":    false,
		"224.0.0.1":          false,
		"255.255.255.255":    false,
		"::":                 false,
		"::1":                false,
		"fd00::1":            false,
		"fe80::1":            false,
		"fe80::1%eth0":       false,
		"2a01:4f8::1%eth0":   false,
		"ff02::1":            false,
	}
	for text, want := range cases {
		if got := IsPublicIP(netip.MustParseAddr(text)); got != want {
			t.Errorf("IsPublicIP(%s) = %v, want %v", text, got, want)
		}
	}
}

func TestParsePublicIP(t *testing.T) {
	addr, ok := ParsePublicIP("  ::ffff:203.0.113.7  ")
	if !ok || addr.String() != "203.0.113.7" {
		t.Fatalf("ParsePublicIP mapped = (%v, %v), want (203.0.113.7, true)", addr, ok)
	}
	for _, bad := range []string{"", "not-an-ip", "0.1.2.3", "10.0.0.1", "100.64.0.1", "127.0.0.1", "fe80::1%eth0"} {
		if got, ok := ParsePublicIP(bad); ok {
			t.Errorf("ParsePublicIP(%q) = (%v, true), want false", bad, got)
		}
	}
}

func TestIsLocalhost(t *testing.T) {
	cases := map[string]bool{
		"localhost":             true,
		"LOCALHOST":             true,
		"127.0.0.1":             true,
		"127.0.0.2":             true,
		"::1":                   true,
		"::ffff:127.0.0.1":      true,
		"localhost.example.com": false,
		"127.0.0.1.nip.io":      false,
		"0.0.0.0":               false,
		"10.0.0.5":              false,
		"100.64.0.1":            false,
		"203.0.113.7":           false,
		"fd7a:115c:a1e0::1":     false,
		"::1%lo":                false,
		"":                      false,
	}
	for host, want := range cases {
		if got := IsLocalhost(host); got != want {
			t.Errorf("IsLocalhost(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestCheckHTTPSOrLocalhost(t *testing.T) {
	for _, good := range []string{
		"https://cloud.example.com",
		"https://hooks.example.com/services/x",
		"http://localhost",
		"http://localhost:8080/report",
		"http://127.0.0.1:9000/hook",
		"http://[::1]:8080/report",
	} {
		if err := CheckHTTPSOrLocalhost(good); err != nil {
			t.Errorf("CheckHTTPSOrLocalhost(%q) = %v, want nil", good, err)
		}
	}
	for _, invalid := range []string{
		"",
		"not a url",
		"https:///path",
		"https://:443/path",
		"http://",
		"://bad",
	} {
		if err := CheckHTTPSOrLocalhost(invalid); !errors.Is(err, ErrInvalidURL) {
			t.Errorf("CheckHTTPSOrLocalhost(%q) = %v, want ErrInvalidURL", invalid, err)
		}
	}
	for _, notHTTPS := range []string{
		"http://cloud.example.com",
		"http://10.0.0.5/hook",
		"http://100.64.0.1/hook",
		"http://203.0.113.7/hook",
		"http://127.0.0.1.nip.io/hook",
		"ftp://example.com/hook",
	} {
		if err := CheckHTTPSOrLocalhost(notHTTPS); !errors.Is(err, ErrNotHTTPS) {
			t.Errorf("CheckHTTPSOrLocalhost(%q) = %v, want ErrNotHTTPS", notHTTPS, err)
		}
	}
}

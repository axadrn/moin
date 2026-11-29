package cli

import "testing"

// A new domain points to the server's own addresses, named.
func TestDNSLine(t *testing.T) {
	got := dnsLine("shop.example.com", "prod", []string{"203.0.113.7", "2001:db8::7"})
	if got != "Point the DNS of shop.example.com to prod: an A record to 203.0.113.7 and an AAAA record to 2001:db8::7. The certificate follows by itself." {
		t.Errorf("got %q", got)
	}
}

// A count in words: 1 app, 2 apps.
func TestCounted(t *testing.T) {
	if counted(1, "app") != "1 app" || counted(2, "app") != "2 apps" || counted(int64(0), "row") != "0 rows" {
		t.Error("counted")
	}
}

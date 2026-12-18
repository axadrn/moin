package cli

import (
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/daemon"
)

func TestCheckTailnet(t *testing.T) {
	cases := []struct {
		tailnet daemon.Tailnet
		name    string
		refused bool
	}{
		{daemon.Tailnet{IP: "100.64.0.7", Name: "web-1.tail0000.ts.net"}, "web-1.tail0000.ts.net", false},
		{daemon.Tailnet{IP: "fd7a:115c:a1e0::7", Name: "web-1"}, "web-1", false},
		{daemon.Tailnet{IP: "100.64.0.7", Name: "x$(id)"}, "", false},
		{daemon.Tailnet{IP: "100.64.0.7", Name: "web-1\x1b[2J"}, "", false},
		{daemon.Tailnet{IP: "100.64.0.7", Name: "-oProxyCommand=id"}, "", false},
		{daemon.Tailnet{IP: "203.0.113.7", Name: "web-1"}, "", true},
		{daemon.Tailnet{IP: "100.64.0.7$(id)", Name: "web-1"}, "", true},
	}
	for _, c := range cases {
		got, err := checkTailnet("web-1", c.tailnet)
		if (err != nil) != c.refused {
			t.Errorf("%+v: err = %v, refused should be %v", c.tailnet, err, c.refused)
			continue
		}
		if err == nil && got.Name != c.name {
			t.Errorf("%+v: name = %q, want %q", c.tailnet, got.Name, c.name)
		}
	}
}

func TestTryTailnetTakesTheAddress(t *testing.T) {
	runs := fakeSSH(t, "")
	tailnet := daemon.Tailnet{Name: "web-1.tail0000.ts.net", IP: "100.64.0.7"}
	reach, err := tryTailnet(t.Context(), "web-1", "203.0.113.7", tailnet)
	if err != nil || reach != "100.64.0.7" {
		t.Fatalf("reach %q, %v", reach, err)
	}
	ran := readFile(t, runs)
	if strings.Contains(ran, "HostName=web-1.tail0000.ts.net") || !strings.Contains(ran, "HostName=100.64.0.7") || !strings.Contains(ran, "HostKeyAlias=203.0.113.7") {
		t.Errorf("ssh ran:\n%s", ran)
	}
	if err := setAddress("web-1", "100.64.0.7"); err != nil {
		t.Fatal(err)
	}
	if reach := tailnetAddress(t.Context(), "web-1"); reach != "" {
		t.Errorf("tailnetAddress = %q", reach)
	}
}

package cli

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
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

func TestSecureTunnelOffPrintsOpenPortsText(t *testing.T) {
	testComputer(t)
	if err := setAddress("web-1", "100.64.0.7"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	fake := "#!/bin/sh\ncase \"$*\" in\n" +
		"*'apps'*) printf '%s\\n' '{\"name\":\"web-1\",\"tunnel\":true}' ;;\n" +
		"*'tailnet'*) printf '%s\\n' '{\"ip\":\"100.64.0.7\",\"name\":\"web-1.tail0000.ts.net\"}' ;;\n" +
		"*'confirm'*) printf '%s\\n' '{\"ssh_on_tailscale\":true,\"firewall\":true,\"open_ports\":[\"80/tcp\",\"443/tcp\"],\"tunnel\":false}' ;;\n" +
		"*'secure'*) printf '%s\\n' '{}' ;;\n" +
		"*) printf '%s\\n' '{}' ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	var out strings.Builder
	if err := run(t.Context(), []string{"server", "secure", "--tunnel", "off", "--server", "web-1"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("server secure --tunnel off: %v", err)
	}
	got := out.String()
	for _, want := range []string{"turning off the tunnel and updating the firewall", "Ports 80 and 443 are open on web-1"} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	for _, forbidden := range []string{"closing the ports", "with the ports closed"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("output must not contain %q:\n%s", forbidden, got)
		}
	}
}

func TestSecureTunnelOffNoAppsAndFailedApply(t *testing.T) {
	testComputer(t)
	if err := setAddress("web-1", "100.64.0.7"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	noApps := "#!/bin/sh\ncase \"$*\" in\n" +
		"*'apps'*) printf '%s\\n' '{\"name\":\"web-1\",\"tunnel\":true}' ;;\n" +
		"*'tailnet'*) printf '%s\\n' '{\"ip\":\"100.64.0.7\",\"name\":\"web-1.tail0000.ts.net\"}' ;;\n" +
		"*'confirm'*) printf '%s\\n' '{\"ssh_on_tailscale\":true,\"firewall\":true,\"open_ports\":[],\"tunnel\":false}' ;;\n" +
		"*'secure'*) printf '%s\\n' '{}' ;;\n" +
		"*) printf '%s\\n' '{}' ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(noApps), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	var out strings.Builder
	if err := run(t.Context(), []string{"server", "secure", "--tunnel", "off", "--server", "web-1"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("server secure --tunnel off (no apps): %v", err)
	}
	if !strings.Contains(out.String(), "open on your next deploy") {
		t.Errorf("expected next-deploy message, got:\n%s", out.String())
	}

	failedApply := "#!/bin/sh\ncase \"$*\" in\n" +
		"*'apps'*) printf '%s\\n' '{\"name\":\"web-1\",\"tunnel\":true}' ;;\n" +
		"*'tailnet'*) printf '%s\\n' '{\"ip\":\"100.64.0.7\",\"name\":\"web-1.tail0000.ts.net\"}' ;;\n" +
		"*'confirm'*) printf '%s\\n' '{\"ssh_on_tailscale\":true,\"firewall\":true,\"open_ports\":[\"80/tcp\",\"443/tcp\"],\"tunnel\":false}' ;;\n" +
		"*'secure'*) printf '%s\\n' 'port 80 is in use' >&2; exit 1 ;;\n" +
		"*) printf '%s\\n' '{}' ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(failedApply), 0o755); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run(t.Context(), []string{"server", "secure", "--tunnel", "off", "--server", "web-1"}, strings.NewReader(""), &out); err == nil {
		t.Fatal("expected error when secure fails")
	}
	if strings.Contains(out.String(), "The Cloudflare Tunnel is off") {
		t.Errorf("must not print tunnel-off success when apply failed:\n%s", out.String())
	}
}

func TestAnswersSSHCustomPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	defer ln.Close()

	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := closed.Addr().(*net.TCPAddr).Port
	closed.Close()

	if addr, gotPort := answersSSH([]string{"127.0.0.1"}, []int{closedPort, port}); addr != "127.0.0.1" || gotPort != port {
		t.Fatalf("answersSSH = (%q, %d), want (127.0.0.1, %d)", addr, gotPort, port)
	}
	if addr, gotPort := answersSSH([]string{"127.0.0.1"}, []int{closedPort}); addr != "" || gotPort != 0 {
		t.Fatalf("answersSSH(closed) = (%q, %d), want (\"\", 0)", addr, gotPort)
	}
}

func TestPrintSSHSecurityCustomPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	livePort := ln.Addr().(*net.TCPAddr).Port
	defer ln.Close()

	var out strings.Builder
	printSSHSecurity(&out, "web-1", daemon.Secure{CloseSSH: true}, daemon.Security{
		SSHOnTailscale: true,
		SSHPorts:       []int{2222},
	}, 22)
	if !strings.Contains(out.String(), "Public port 2222 is closed") || strings.Contains(out.String(), "port 22 ") {
		t.Fatalf("closed custom port output = %q", out.String())
	}

	out.Reset()
	printSSHSecurity(&out, "web-1", daemon.Secure{CloseSSH: true}, daemon.Security{
		PublicSSH: true,
		SSHPorts:  []int{2222},
	}, 22)
	if !strings.Contains(out.String(), "Port 2222 of web-1 is still open") {
		t.Fatalf("still open custom port output = %q", out.String())
	}

	out.Reset()
	printSSHSecurity(&out, "web-1", daemon.Secure{CloseSSH: true}, daemon.Security{
		SSHOnTailscale:  true,
		SSHPorts:        []int{livePort},
		PublicAddresses: []string{"127.0.0.1"},
	}, 22)
	wantWarn := fmt.Sprintf("127.0.0.1 still answers on port %d from here", livePort)
	if !strings.Contains(out.String(), wantWarn) {
		t.Fatalf("still answering custom port output = %q, want %q", out.String(), wantWarn)
	}

	out.Reset()
	printSSHSecurity(&out, "web-1", daemon.Secure{CloseSSH: true}, daemon.Security{
		SSHOnTailscale: true,
	}, 2222)
	if !strings.Contains(out.String(), "Public port 2222 is closed") {
		t.Fatalf("client fallback port output = %q", out.String())
	}

	out.Reset()
	printSSHSecurity(&out, "web-1", daemon.Secure{CloseSSH: true}, daemon.Security{
		SSHOnTailscale: true,
	}, 0)
	if !strings.Contains(out.String(), "Public port 22 is closed") {
		t.Fatalf("default port 22 output = %q", out.String())
	}
}

func TestTailnetRulesFixAndSSHPortConfig(t *testing.T) {
	custom := tailnetRulesFix("web-1", daemon.Tailnet{Name: "web-1.tail0000.ts.net"}, thisComputer{}, 2222)
	if !strings.Contains(custom, "reach web-1 on port 2222") || !strings.Contains(custom, `"ip": ["tcp:2222"]`) {
		t.Fatalf("tailnetRulesFix(2222) = %s", custom)
	}
	fallback := tailnetRulesFix("web-1", daemon.Tailnet{Name: "web-1.tail0000.ts.net"}, thisComputer{}, 0)
	if !strings.Contains(fallback, "reach web-1 on port 22.") || !strings.Contains(fallback, `"ip": ["tcp:22"]`) {
		t.Fatalf("tailnetRulesFix(0) = %s", fallback)
	}
	if got := parseSSHConfigPort("hostname 203.0.113.7\nport 2222\n"); got != 2222 {
		t.Fatalf("parseSSHConfigPort(2222) = %d, want 2222", got)
	}
	if got := parseSSHConfigPort("hostname 203.0.113.7\nport nope\n"); got != 22 {
		t.Fatalf("parseSSHConfigPort(invalid) = %d, want 22", got)
	}

	testComputer(t)
	dir := t.TempDir()
	fake := "#!/bin/sh\nprintf 'hostname 203.0.113.7\\nport 2222\\n'\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if got := sshPort(t.Context(), "web-1"); got != 2222 {
		t.Fatalf("sshPort = %d, want 2222", got)
	}
}

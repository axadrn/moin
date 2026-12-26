package daemon

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestStatusAllNeedsSSHPorts(t *testing.T) {
	cases := []struct {
		name      string
		publicSSH bool
		ports     []int
		want      string
	}{
		{
			name:      "default port 22 when omitted",
			publicSSH: true,
			want:      "prod: port 22 is open to the internet.",
		},
		{
			name:      "single custom port",
			publicSSH: true,
			ports:     []int{2222},
			want:      "prod: port 2222 is open to the internet.",
		},
		{
			name:      "multiple ports",
			publicSSH: true,
			ports:     []int{2222, 22},
			want:      "prod: ports 22, 2222 are open to the internet.",
		},
		{
			name:      "closed ssh produces no need",
			publicSSH: false,
			ports:     []int{2222},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			needs := (Status{PublicSSH: tc.publicSSH, SSHPorts: tc.ports}).AllNeeds("prod")
			if tc.want == "" {
				if len(needs) != 0 {
					t.Fatalf("needs = %+v, want empty", needs)
				}
				return
			}
			if len(needs) != 1 || needs[0].Text != tc.want {
				t.Fatalf("needs = %+v, want [%q]", needs, tc.want)
			}
			if !strings.Contains(needs[0].Command, "server secure --server prod") {
				t.Fatalf("command = %q, want server secure", needs[0].Command)
			}
		})
	}
}

func TestStatusOnServerDetectsCustomSSHPort(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	fakeKernel(t)
	useSSHConfig(t, "Port 2222\n", nil)
	useProcNetTCP(t, "  sl  local_address rem_address   st\n   0: 00000000:08AE 00000000:0000 0A 00000000:00000000\n")

	status := StatusOnServer(t.Context(), t.TempDir())
	if !status.PublicSSH {
		t.Fatal("status.PublicSSH = false, want true")
	}
	if !slices.Equal(status.SSHPorts, []int{2222}) {
		t.Fatalf("status.SSHPorts = %v, want [2222]", status.SSHPorts)
	}
	needs := status.AllNeeds("prod")
	found := false
	for _, need := range needs {
		if need.Text == "prod: port 2222 is open to the internet." {
			found = true
		}
		if strings.Contains(need.Text, "port 22 ") {
			t.Fatalf("status needs leaked port 22: %+v", needs)
		}
	}
	if !found {
		t.Fatalf("status needs missing custom SSH port warning: %+v", needs)
	}
}

package web

import "testing"

func TestPendingChangeKind(t *testing.T) {
	cases := []struct {
		args  []string
		kind  string
		clear bool
		ok    bool
	}{
		{[]string{"env", "set", "A", "--app", "web", "--server", "prod"}, "env", false, true},
		{[]string{"domain", "add", "a.example.com", "--app", "web", "--server", "prod"}, "domains", false, true},
		{[]string{"password", "rm", "--app", "web", "--server", "prod"}, "password", false, true},
		{[]string{"app", "restart", "--app", "web", "--server", "prod"}, "", true, true},
		{[]string{"app", "update", "--app", "web", "--server", "prod"}, "", true, true},
		{[]string{"app", "rm", "--app", "web", "--server", "prod"}, "", true, true},
		{[]string{"app", "logs", "--app", "web", "--server", "prod"}, "", false, false},
	}
	for _, tc := range cases {
		server, app, kind, clear, ok := pendingChangeKind(tc.args)
		if ok != tc.ok || kind != tc.kind || clear != tc.clear {
			t.Errorf("pendingChangeKind(%v) = (%q, %q, %q, %v, %v), want kind=%q clear=%v ok=%v",
				tc.args, server, app, kind, clear, ok, tc.kind, tc.clear, tc.ok)
		}
	}
}

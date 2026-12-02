package cli

import (
	"os"
	"strings"
	"testing"
)

// moin backups set changes the schedule of one app, on the server's side
// of `here schedule`. It needs the app, and --every or --keep.
func TestBackupsSet(t *testing.T) {
	runs := fakeSSH(t, `{"app": "shop", "every": "1h", "keep": "30d"}`)
	var out strings.Builder
	if err := backups(t.Context(), []string{"set", "--app", "shop", "--keep", "30d", "--server", "prod"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "shop: a copy every 1h, each kept 30d") {
		t.Errorf("said %q", out.String())
	}
	if ran, _ := os.ReadFile(runs); !strings.Contains(string(ran), "'here' 'schedule' '--every' '' '--keep' '30d' 'shop'") {
		t.Errorf("ssh ran %q", ran)
	}
	err := backups(t.Context(), []string{"set", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), "needs --every or --keep, or both. Type: `moin backups set --app shop --server prod --every <1h> --keep <7d>`") {
		t.Errorf("no --every or --keep: %v", err)
	}
	err = backups(t.Context(), []string{"set", "--server", "prod", "--every", "1h"}, strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), "--app") {
		t.Errorf("no app: %v", err)
	}
}

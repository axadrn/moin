package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/daemon"
)

func TestWatcherConnectReadsTheToken(t *testing.T) {
	dir := t.TempDir()
	sent, runs := filepath.Join(dir, "sent"), filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\nread -r line\nprintf '%s' \"$line\" > " + sent + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	testLaptop(t)
	args := []string{"https://watcher.example.com", "--server", "my-server"}
	if err := watcherConnect(context.Background(), args, strings.NewReader("secret-token\n"), io.Discard); err != nil {
		t.Fatal(err)
	}
	var got daemon.Watcher
	data, _ := os.ReadFile(sent)
	if err := json.Unmarshal(data, &got); err != nil || got.URL != args[0] || got.Token != "secret-token" {
		t.Errorf("the server got %q: %v", data, err)
	}
	if ran, _ := os.ReadFile(runs); strings.Contains(string(ran), "secret-token") {
		t.Errorf("ssh ran with %q", ran)
	}
	if servers, _ := loadServers(); !slices.Contains(servers, "my-server") {
		t.Errorf("the laptop knows %q, not my-server", servers)
	}
}

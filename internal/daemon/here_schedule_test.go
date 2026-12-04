package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The CLI sets the schedule of one app. The comments in the config stay,
// and what is too short is refused.
func TestScheduleHere(t *testing.T) {
	file := useConfig(t, `backups:
  # The shop changes all day.
  apps:
    shop:
      every: 15m # often
`)
	if got, err := ScheduleHere("blog", Schedule{}); err != nil || got != (BackupSchedule{App: "blog", Every: "1h", Keep: "7d"}) {
		t.Errorf("an app without its own: %+v %v", got, err)
	}
	if got, err := ScheduleHere("shop", Schedule{Keep: "30d"}); err != nil || got != (BackupSchedule{App: "shop", Every: "15m", Keep: "30d"}) {
		t.Errorf("keep for the shop: %+v %v", got, err)
	}
	if _, err := ScheduleHere("", Schedule{Every: "6h"}); err == nil {
		t.Error("a server's own schedule was set")
	}
	if _, err := ScheduleHere("blog", Schedule{Every: "1m"}); err == nil || !strings.Contains(err.Error(), "the least is 5m") {
		t.Errorf("every minute: %v", err)
	}
	if _, err := ScheduleHere("blog", Schedule{Keep: "a week"}); err == nil {
		t.Error("a word that is no span passed")
	}
	if _, err := ScheduleHere("../x", Schedule{Every: "1h"}); err == nil {
		t.Error("a name that is no app passed")
	}
	body, _ := os.ReadFile(file)
	for _, kept := range []string{"# The shop changes all day.", "every: 15m # often", "keep: 30d"} {
		if !strings.Contains(string(body), kept) {
			t.Errorf("%q is not in the config:\n%s", kept, body)
		}
	}
	if strings.Contains(string(body), "blog") {
		t.Errorf("a refused schedule was written:\n%s", body)
	}
}

// The server's own schedule from before, right under backups, loads, so
// the daemon starts after an update. The move gives it to each app
// without its own every or keep, then drops it from config.yml. Comments
// and the schedules the apps had stay.
func TestMoveServerSchedule(t *testing.T) {
	file := useConfig(t, "# Our server.\nname: web-1\nbackups:\n  every: 6h\n  keep: 14d # two weeks\n  # The blog changes little.\n  apps:\n    blog:\n      every: 1d\n    shop:\n      every: 15m\n      keep: 30d\n")
	if _, err := LoadConfig(); err != nil {
		t.Fatalf("the config of an older moin: %v", err)
	}
	dir := t.TempDir()
	for _, app := range []string{"blog", "shop", "wiki"} {
		if err := os.MkdirAll(filepath.Join(dir, "apps", app), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := moveServerSchedule(dir); err != nil {
			t.Fatal(err)
		}
	}
	config, err := readConfig()
	if err != nil {
		t.Fatal(err)
	}
	for app, want := range map[string]Schedule{"blog": {"1d", "14d"}, "shop": {"15m", "30d"}, "wiki": {"6h", "14d"}} {
		if got := config.Backups.Apps[app]; got != want {
			t.Errorf("%s: %+v, want %+v", app, got, want)
		}
	}
	body, _ := os.ReadFile(file)
	if strings.Contains(string(body), "two weeks") || strings.Count(string(body), "every:") != 3 {
		t.Errorf("the server's own schedule is still in the config:\n%s", body)
	}
	for _, kept := range []string{"# Our server.", "# The blog changes little."} {
		if !strings.Contains(string(body), kept) {
			t.Errorf("%q is not in the config:\n%s", kept, body)
		}
	}
	useConfig(t, "name: web-1\n")
	if err := moveServerSchedule(dir); err != nil {
		t.Errorf("a config without it: %v", err)
	}
}

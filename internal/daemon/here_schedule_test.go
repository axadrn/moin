package daemon

import (
	"os"
	"strings"
	"testing"
	"time"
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

// The server's own schedule from before, right under backups, goes from
// config.yml once: the config does not know it any more. Comments and
// the schedules of the apps stay.
func TestDropServerSchedule(t *testing.T) {
	file := useConfig(t, "# Our server.\nname: web-1\nbackups:\n  every: 1d\n  keep: 30d # a month\n  # The blog changes little.\n  apps:\n    blog:\n      keep: 14d\n")
	for range 2 {
		if err := dropServerSchedule(); err != nil {
			t.Fatal(err)
		}
	}
	body, _ := os.ReadFile(file)
	for _, gone := range []string{"every", "30d", "a month"} {
		if strings.Contains(string(body), gone) {
			t.Errorf("%q is still in the config:\n%s", gone, body)
		}
	}
	for _, kept := range []string{"# Our server.", "# The blog changes little.", "keep: 14d"} {
		if !strings.Contains(string(body), kept) {
			t.Errorf("%q is not in the config:\n%s", kept, body)
		}
	}
	config, err := readConfig()
	if err != nil {
		t.Fatal(err)
	}
	if every, keep := config.schedule("shop"); every != time.Hour || keep != 7*day {
		t.Errorf("shop: every %s, keep %s", every, keep)
	}
	useConfig(t, "name: web-1\n")
	if err := dropServerSchedule(); err != nil {
		t.Errorf("a config without it: %v", err)
	}
}

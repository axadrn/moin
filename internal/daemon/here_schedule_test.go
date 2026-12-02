package daemon

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/protocol"
)

// The CLI sets the schedule of one app. The comments in the config stay,
// and what is too short is refused. The server's own schedule from before
// still reads, and counts no more.
func TestScheduleHere(t *testing.T) {
	file := useConfig(t, `backups:
  every: 6h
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

// While config.yml still has the server's own schedule from before,
// each app with a database that does not set those values itself gets a
// ! line with the command that sets them. The old values never count.
func TestGoneScheduleNeeds(t *testing.T) {
	useConfig(t, "name: web-1\nbackups:\n  every: 1d\n  keep: 30d\n  apps:\n    blog:\n      keep: 14d\n    docs:\n      every: 1d\n      keep: 30d\n")
	config, err := readConfig()
	if err != nil {
		t.Fatal(err)
	}
	database := []protocol.DatabaseBackup{{Database: "/data/app.db"}}
	statuses := map[string][]protocol.DatabaseBackup{"shop": database, "blog": database, "docs": database, "web": nil}
	needs := goneScheduleNeeds(config, statuses)
	want := []Need{
		{Text: "blog: the server-wide backup schedule is no longer used. Set it per app.", Command: "moin backups set --app blog --server web-1 --every 1d"},
		{Text: "shop: the server-wide backup schedule is no longer used. Set it per app.", Command: "moin backups set --app shop --server web-1 --every 1d --keep 30d"},
	}
	if !slices.Equal(needs, want) {
		t.Errorf("needs = %+v", needs)
	}
	if every, keep := config.schedule("shop"); every != time.Hour || keep != 7*day {
		t.Errorf("the old values count: every %s, keep %s", every, keep)
	}
	useConfig(t, "name: web-1\n")
	config, _ = readConfig()
	if needs := goneScheduleNeeds(config, statuses); needs != nil {
		t.Errorf("without the old schedule: %+v", needs)
	}
}

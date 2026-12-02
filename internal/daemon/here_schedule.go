package daemon

import (
	"cmp"
	"fmt"
	"time"

	"github.com/axadrn/moin/protocol"
)

// BackupSchedule is how often the databases of an app are copied and how
// long each copy is kept, as the server runs it.
type BackupSchedule struct {
	App   string `json:"app"`
	Every string `json:"every"`
	Keep  string `json:"keep"`
}

// ScheduleHere is the backup schedule of app. What set names changes
// first, in the config; the comments in it stay (changeConfig). The
// daemon reads it again within a minute.
func ScheduleHere(app string, set Schedule) (BackupSchedule, error) {
	if !protocol.ValidAppName(app) {
		return BackupSchedule{}, fmt.Errorf("%q is not an app name", app)
	}
	if set != (Schedule{}) {
		err := changeConfig(func(config *Config) error {
			schedule := config.Backups.Apps[app]
			schedule.Every = cmp.Or(set.Every, schedule.Every)
			schedule.Keep = cmp.Or(set.Keep, schedule.Keep)
			if config.Backups.Apps == nil {
				config.Backups.Apps = map[string]Schedule{}
			}
			config.Backups.Apps[app] = schedule
			return nil
		})
		if err != nil {
			return BackupSchedule{}, err
		}
	}
	config, err := readConfig()
	if err != nil {
		return BackupSchedule{}, err
	}
	every, keep := config.schedule(app)
	return BackupSchedule{App: app, Every: spanText(every), Keep: spanText(keep)}, nil
}

// spanText writes a span the way the config does: 15m, 1h or 7d.
func spanText(d time.Duration) string {
	switch {
	case d%day == 0:
		return fmt.Sprintf("%dd", d/day)
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	return fmt.Sprintf("%dm", d/time.Minute)
}

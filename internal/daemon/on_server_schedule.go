package daemon

import (
	"cmp"
	"time"

	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/protocol"
)

type BackupSchedule struct {
	App   string `json:"app"`
	Every string `json:"every"`
	Keep  string `json:"keep"`
	Files bool   `json:"files,omitempty"`
}

func ScheduleOnServer(app string, set Schedule) (BackupSchedule, error) {
	if err := protocol.CheckName(app); err != nil {
		return BackupSchedule{}, err
	}
	if set.Every != "" || set.Keep != "" {
		if err := saveAppSchedule(app, set); err != nil {
			return BackupSchedule{}, err
		}
	}
	config, err := readConfig()
	if err != nil {
		return BackupSchedule{}, err
	}
	every, keep := config.schedule(app)
	return BackupSchedule{
		App:   app,
		Every: human.Every(int(every / time.Second)),
		Keep:  human.Every(int(keep / time.Second)),
		Files: config.Backups.Apps[app].Files,
	}, nil
}

func saveAppSchedule(app string, set Schedule) error {
	return changeConfig(func(config *Config) error {
		schedule := config.Backups.Apps[app]
		schedule.Every = cmp.Or(set.Every, schedule.Every)
		schedule.Keep = cmp.Or(set.Keep, schedule.Keep)
		if config.Backups.Apps == nil {
			config.Backups.Apps = map[string]Schedule{}
		}
		config.Backups.Apps[app] = schedule
		return nil
	})
}

func SetBackupFilesOnServer(app string, on bool) (BackupSchedule, error) {
	if err := protocol.CheckName(app); err != nil {
		return BackupSchedule{}, err
	}
	err := changeConfig(func(config *Config) error {
		schedule := config.Backups.Apps[app]
		schedule.Files = on
		if schedule == (Schedule{}) {
			delete(config.Backups.Apps, app)
			return nil
		}
		if config.Backups.Apps == nil {
			config.Backups.Apps = map[string]Schedule{}
		}
		config.Backups.Apps[app] = schedule
		return nil
	})
	if err != nil {
		return BackupSchedule{}, err
	}
	return ScheduleOnServer(app, Schedule{})
}

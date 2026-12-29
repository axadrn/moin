package daemon

import (
	"time"

	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/protocol"
)

type BackupSchedule struct {
	App   string `json:"app"`
	Every string `json:"every"`
	Keep  string `json:"keep"`
	Files bool   `json:"files,omitempty"`
	Off   bool   `json:"off,omitempty"`
}

func ScheduleOnServer(app string) (BackupSchedule, error) {
	if err := protocol.CheckName(app); err != nil {
		return BackupSchedule{}, err
	}
	config, err := readConfig()
	if err != nil {
		return BackupSchedule{}, err
	}
	if config.backupsOff(app) {
		return BackupSchedule{App: app, Off: true}, nil
	}
	every, keep := config.schedule(app)
	return BackupSchedule{
		App:   app,
		Every: human.Every(int(every / time.Second)),
		Keep:  human.Every(int(keep / time.Second)),
		Files: config.Backups.Apps[app].Files,
	}, nil
}

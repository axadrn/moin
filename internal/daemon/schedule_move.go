package daemon

import "cmp"

type serverSchedule struct {
	Every string `yaml:"every,omitempty"`
	Keep  string `yaml:"keep,omitempty"`
}

func moveServerSchedule(dir string) error {
	if config, err := readConfig(); err != nil || config.Backups.serverSchedule == (serverSchedule{}) {
		return nil
	}
	return changeConfig(func(config *Config) error {
		server := config.Backups.serverSchedule
		for _, app := range newApps(dir).names() {
			own := config.Backups.Apps[app]
			own.Every = cmp.Or(own.Every, server.Every)
			own.Keep = cmp.Or(own.Keep, server.Keep)
			if config.Backups.Apps == nil {
				config.Backups.Apps = map[string]Schedule{}
			}
			config.Backups.Apps[app] = own
		}
		config.Backups.serverSchedule = serverSchedule{}
		return nil
	})
}

package daemon

import "cmp"

// The move from the server's own backup schedule, `every` and `keep`
// right under `backups` in config.yml, from before each app had its own.
// It is one-time move code: the cleanup in #225 deletes it, and the
// serverSchedule in Backups with it.

// serverSchedule is the server's own schedule of an older moin. The
// config reads it only so moveServerSchedule finds it: left unknown, it
// would stop the daemon before the move ran.
type serverSchedule struct {
	Every string `yaml:"every,omitempty"`
	Keep  string `yaml:"keep,omitempty"`
}

// moveServerSchedule gives each app in dir the server's every and keep
// where it has none of its own, as an older moin read them, then drops
// them from config.yml. The rest of the file stays, comments too. A
// config that does not read is left alone: readConfig says what is wrong
// with it. Running it twice changes nothing.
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

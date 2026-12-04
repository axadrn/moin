package daemon

import (
	"errors"
	"os"

	"gopkg.in/yaml.v3"
)

// The move from the server's own backup schedule, `every` and `keep`
// right under `backups` in config.yml, from before each app had its own.
// It can go after the next release, with the move to app.json.

// dropServerSchedule removes `every` and `keep` right under `backups`
// from config.yml. Their values count no more, and the config does not
// know them: left there, they would stop the daemon. The rest of the
// file stays, comments too. Running it twice changes nothing.
func dropServerSchedule() error {
	body, err := os.ReadFile(ConfigFile())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, found := withoutServerSchedule(body); !found {
		return nil
	}
	unlock, err := fileLock(configLockFile())
	if err != nil {
		return err
	}
	defer unlock()
	// Read again under the lock: another command may have written it.
	if body, err = os.ReadFile(ConfigFile()); err != nil {
		return err
	}
	fresh, found := withoutServerSchedule(body)
	if !found {
		return nil
	}
	return writeWhole(ConfigFile(), fresh)
}

// withoutServerSchedule is the config body without `every` and `keep`
// right under `backups`, and whether it had them. A body that is no YAML
// map is left alone: readConfig says what is wrong with it.
func withoutServerSchedule(body []byte) ([]byte, bool) {
	var file yaml.Node
	if yaml.Unmarshal(body, &file) != nil || len(file.Content) != 1 || file.Content[0].Kind != yaml.MappingNode {
		return nil, false
	}
	// A map is its keys and values in turn: key, value, key, value.
	top := file.Content[0].Content
	for index := 0; index+1 < len(top); index += 2 {
		backups := top[index+1]
		if top[index].Value != "backups" || backups.Kind != yaml.MappingNode {
			continue
		}
		var kept []*yaml.Node
		for each := 0; each+1 < len(backups.Content); each += 2 {
			if key := backups.Content[each].Value; key != "every" && key != "keep" {
				kept = append(kept, backups.Content[each], backups.Content[each+1])
			}
		}
		if len(kept) == len(backups.Content) {
			return nil, false
		}
		backups.Content = kept
		fresh, err := yaml.Marshal(&file)
		return fresh, err == nil
	}
	return nil, false
}

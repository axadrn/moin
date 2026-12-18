package protocol

import "time"

type EnvSet struct {
	App    string            `json:"app"`
	Set    map[string]string `json:"set,omitempty"`
	Remove []string          `json:"remove,omitempty"`
}

type AppEnv struct {
	Keys      []string  `json:"keys"`
	ChangedAt time.Time `json:"changed_at"`
}

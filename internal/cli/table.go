package cli

import "context"

type Thing struct {
	Name    string   `json:"name"`
	Does    string   `json:"does"`
	Actions []Action `json:"actions"`
}

type Action struct {
	Name      string                                   `json:"name"`
	Args      string                                   `json:"args,omitempty"`
	Asks      []Ask                                    `json:"asks,omitempty"`
	Needs     []string                                 `json:"needs,omitempty"`
	Reads     bool                                     `json:"reads,omitempty"`
	Confirm   string                                   `json:"confirm,omitempty"`
	AnyServer bool                                     `json:"-"`
	Does      string                                   `json:"does"`
	Flags     []Flag                                   `json:"flags,omitempty"`
	Check     func(c *Call) error                      `json:"-"`
	Run       func(ctx context.Context, c *Call) error `json:"-"`
}

type Flag struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
	Does  string `json:"does"`
}

type Ask struct {
	Question string `json:"question"`
	Value    string `json:"value,omitempty"`
}

var (
	flagKeyFile = Flag{"key-file", "<file|->", "file with your backup key (- for stdin); asked if omitted"}
	flagJSON    = Flag{"json", "", "print JSON"}
	flagApp     = Flag{"app", "<app>", "app name, like shop"}
	flagServer  = Flag{"server", "<server>", "server name, like web-1"}
	flagYes     = Flag{"yes", "", "skip confirmation prompts"}
)

var things = []Thing{
	overviewThing,
	initThing,
	serverThing,
	appThing,
	envThing,
	domainThing,
	networkThing,
	passwordThing,
	followThing,
	catalogThing,
	backupThing,
	keyThing,
	registryThing,
	gitThing,
	alertThing,
	cloudThing,
	topThing,
	historyThing,
	daemonThing,
	webThing,
	updateThing,
	versionThing,
	helpThing,
}

var helpThing = Thing{Name: "help", Does: "Show this help", Actions: []Action{
	{Reads: true, Does: "Show this help", Flags: []Flag{flagJSON}},
}}

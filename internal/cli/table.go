package cli

import "context"

type Thing struct {
	Name    string   `json:"name"`
	Does    string   `json:"does"`
	Actions []Action `json:"actions"`
}

type Action struct {
	Name  string                                   `json:"name"`
	Args  string                                   `json:"args,omitempty"`
	Needs []string                                 `json:"needs,omitempty"`
	Does  string                                   `json:"does"`
	Flags []Flag                                   `json:"flags,omitempty"`
	Run   func(ctx context.Context, c *Call) error `json:"-"`
}

type Flag struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
	Does  string `json:"does"`
}

var (
	flagKeyFile = Flag{"key-file", "<file|->", "a file with your backup key, - for stdin; else it is asked"}
	flagJSON    = Flag{"json", "", "print JSON"}
	flagApp     = Flag{"app", "<app>", "the app, like shop"}
	flagServer  = Flag{"server", "<server>", "the server, like web-1"}
	flagYes     = Flag{"yes", "", "do it without asking"}
)

var things = []Thing{
	overviewThing,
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
	alertThing,
	cloudThing,
	daemonThing,
	updateThing,
	versionThing,
	helpThing,
}

var helpThing = Thing{Name: "help", Does: "Show this help", Actions: []Action{
	{Does: "Show this help", Flags: []Flag{flagJSON}},
}}

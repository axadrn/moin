package cli

import "github.com/axadrn/moin/internal/build"

// commandGroup is one section of `moin help`, like "Apps".
type commandGroup struct {
	Name     string       `json:"name"`
	Commands []commandRow `json:"commands"`
}

// commandRow is one line of `moin help`: the words you type, what they
// act on, what the line does, and the flags of the command.
type commandRow struct {
	Words string        `json:"words"`
	Args  string        `json:"args,omitempty"`
	Does  string        `json:"does"`
	Flags []commandFlag `json:"flags,omitempty"`
}

// commandFlag is one flag: its name, the value it takes, and what it
// does. A flag without a value is on or off. The code reads Does from
// here, and `--help` shows it.
type commandFlag struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
	Does  string `json:"does"`
}

// The flags many commands share.
var (
	flagKeyFile = commandFlag{"key-file", "<file|->", "a file with your backup key, - for stdin; else it is asked"}
	flagJSON    = commandFlag{"json", "", "print JSON"}
	flagApp     = commandFlag{"app", "<app>", "the app, like shop"}
	flagServer  = commandFlag{"server", "<server>", "the server, like web-1"}
	flagYes     = commandFlag{"yes", "", "do it without asking"}
)

// The flags of commands that show on more than one line.
var (
	deployFlags = []commandFlag{
		{"image", "<image>", "run this image instead of building: the server pulls it, like ghcr.io/you/my-app:1.4, or one only this computer has, like my-app:dev, is sent"},
		{"catalog", "<name>", "deploy an app of the catalog, like umami, without a repo"},
		{"domain", "<domain>", "the catalog app's domain, set before it starts, like analytics.example.com"},
		{"no-copy", "", "deploy without the copy of the databases just before it, when that copy fails"},
		{"force", "", "deploy even when this folder does not move the app forward: it lacks the live commit, it is another folder of the repo, or the app runs a catalog app or an image"},
		flagApp, flagServer, flagJSON,
	}
	envSetFlags = []commandFlag{
		{"file", "<file|->", "set each name of this .env file, - for stdin. Shows the names first"},
		flagApp, flagServer, flagYes,
	}
	backupsSetFlags = []commandFlag{
		{"every", "<1h>", "take a copy of the app this often, like 15m, 1h or 1d"},
		{"keep", "<7d>", "keep each copy of the app this long, like 7d or 30d"},
		{"bucket", "<name>", "the bucket's name"},
		{"endpoint", "<url>", "the S3 endpoint, like https://s3.example.com; none for AWS"},
		{"region", "<region>", "the region; default us-east-1"},
		{"path", "<folder>", "a folder in the bucket for " + build.Name},
		{"access-key", "<key>", "the access key ID"},
		{"new-key", "", "a new backup key of yours, shown once on a terminal"},
		{"public-key", "<age1pq1…>", "the public half of a backup key you have, instead of a new one"},
		flagApp, flagServer, flagYes,
	}
	updateFlags = []commandFlag{
		{"version", "<version>", "the catalog app's new version, like 2.15.1; left out, the newest images of the one it has"},
		{"public-key", "<age1pq1…>", "the public half of a post-quantum backup key you have, for a server with none or one of the old kind"},
		flagApp, flagServer,
	}
)

// commandTable is every command of moin, in the groups and the order of
// `moin help`. `moin help --json` prints it as it is. A test checks it
// against the flags in the code and against the docs.
var commandTable = []commandGroup{
	{"Start", []commandRow{
		{"", "", "Every server. Every app. What needs you", []commandFlag{flagJSON}},
		{"servers add", "<user@host>", "Add a server. A new one gets " + build.Name + " and a name", []commandFlag{
			{"name", "<name>", "the name of a new server, like web-1; asked on a terminal"},
			flagYes,
		}},
		{"deploy", "", "Deploy this folder's last commit as --app on --server", deployFlags},
	}},
	{"Apps", []commandRow{
		{"apps", "", "Every app on every server", []commandFlag{flagApp, flagServer, flagJSON}},
		{"apps rm", "", "Remove an app. Its volumes stay", []commandFlag{flagApp, flagServer, flagYes}},
		{"logs", "", "The app's logs. --follow keeps them coming", []commandFlag{
			{"follow", "", "keep printing new lines until Ctrl-C"},
			{"tail", "<n>", "how many lines from the end"},
			flagApp, flagServer, flagJSON,
		}},
		{"deploys", "", "The deploys: from where, what, how they ended", []commandFlag{flagApp, flagServer, flagJSON}},
		{"deploys", "v12", "What deploy v12 printed", []commandFlag{flagApp, flagServer, flagJSON}},
		{"rollback", "", "Go back to an older deploy", []commandFlag{
			{"to", "<v3>", "the deploy to go back to, like v3; default the one before the live one"},
			flagApp, flagServer, flagYes, flagJSON,
		}},
		{"restart", "", "Start the app again with its env and domains as now", []commandFlag{flagApp, flagServer}},
		{"stop", "", "Stop the app until you start it", []commandFlag{flagApp, flagServer}},
		{"start", "", "Start a stopped app", []commandFlag{flagApp, flagServer}},
		{"exec", "-- <command>", "Run a command in the app's container", []commandFlag{
			{"service", "<service>", "the compose service to run it in; default the app's main service"},
			flagApp, flagServer,
		}},
		{"env", "", "The names of the env vars, never a value", []commandFlag{flagApp, flagServer, flagJSON}},
		{"env set", "<NAME>", "Set one. The value is asked or read from stdin", envSetFlags},
		{"env set", "--file <file|->", "Set each name of a .env file. The others stay", envSetFlags},
		{"env rm", "<NAME>", "Remove one", []commandFlag{flagApp, flagServer, flagYes}},
		{"domains", "", "The domains of the apps", []commandFlag{flagApp, flagServer, flagJSON}},
		{"domains add", "<domain>", "Add one. The certificate follows by itself. --service api for another service", []commandFlag{
			{"service", "<service>", "the service it reaches, the main one when left out"},
			flagApp, flagServer,
		}},
		{"domains rm", "<domain>", "Remove one", []commandFlag{flagApp, flagServer, flagYes}},
		{"networks", "", "The networks that connect apps on a server", []commandFlag{flagServer, flagJSON}},
		{"networks add", "<name>", "Put the app on one. The apps there reach it by its name", []commandFlag{
			{"service", "<service>", "the service on it, the main one when left out"},
			flagApp, flagServer,
		}},
		{"networks rm", "<name>", "Take the app off one. For the last app it asks first: the network goes", []commandFlag{
			{"service", "<service>", "the service on it, the main one when left out"},
			flagApp, flagServer, flagYes,
		}},
		{"password", "", "Which apps ask visitors for a password, and the user", []commandFlag{flagApp, flagServer, flagJSON}},
		{"password set", "", "Ask every visitor for a password. It is asked or read from stdin", []commandFlag{
			{"user", "<name>", "the user visitors type with the password"},
			flagApp, flagServer,
		}},
		{"password rm", "", "Let everyone in again", []commandFlag{flagApp, flagServer, flagYes}},
		{"sql", `"<query>"`, "Ask its database. --tables lists its tables", []commandFlag{
			{"db", "<name>", "the database, when the app has several"},
			{"limit", "<n>", "the most rows to show"},
			{"tables", "", "list the tables of the database"},
			{"write", "", "let the statement change the data: " + build.Name + " asks first and takes a copy"},
			{"no-copy", "", "with --write: no copy of the database before it"},
			flagApp, flagServer, flagYes, flagJSON,
		}},
		{"follow", "", "What the apps follow: a branch or an image", []commandFlag{flagApp, flagServer, flagJSON}},
		{"follow set", "", "Deploy each new commit of a branch, or each new image of a tag", []commandFlag{
			{"repo", "<url>", "the repo, like git@github.com:you/shop.git"},
			{"branch", "<name>", "the branch to deploy, like main"},
			{"image", "<ref>", "deploy each new image under this tag instead, like ghcr.io/you/shop:main"},
			flagApp, flagServer,
		}},
		{"follow rm", "", "Stop following. The deploy key goes from the server", []commandFlag{flagApp, flagServer, flagYes}},
		{"compose", "", "The compose file " + build.Name + " runs, to run it elsewhere", []commandFlag{flagApp, flagServer, flagJSON}},
		{"catalog", "", "Open source apps to deploy with --catalog", []commandFlag{flagJSON}},
	}},
	{"Backups", []commandRow{
		{"backups", "", "Where the copies go, the copies, the schedule and the last check", []commandFlag{
			{"from", "<server>", "see the copies another server made, like one that is gone"},
			flagApp, flagServer, flagJSON,
		}},
		{"backups add", "", "A copy into the bucket now", []commandFlag{flagApp, flagServer, flagJSON}},
		{"backups restore", "", "Go back to a copy. It can be undone", []commandFlag{
			{"to", "<copy>", "a copy, a time in UTC, or an undo: see `" + build.Name + " backups`"},
			{"db", "<name>", "the database, when the app has several"},
			{"from", "<server>", "restore a copy another server made, like one that is gone"},
			flagKeyFile, flagApp, flagServer, flagYes, flagJSON,
		}},
		{"backups download", "", "One copy, opened with your backup key, as a file", []commandFlag{
			{"copy", "<copy>", "the copy, see `" + build.Name + " backups`"},
			{"db", "<name>", "the database, when the app has several"},
			{"out", "<file|->", "the file to write, - for stdout; default like my-app-<copy>.db"},
			flagKeyFile, flagApp, flagServer,
		}},
		{"backups set", "--every <1h>", "How often an app is copied. --keep 30d how long each copy stays", backupsSetFlags},
		{"backups set", "--bucket <name>", "Where the server's copies go. The secret is asked or read from stdin", backupsSetFlags},
		{"backups set", "--new-key", "A new backup key, shown once. Or --public-key age1pq1… for one you have", backupsSetFlags},
		{"backups confirm", "", "Paste your backup key to show you have it", []commandFlag{flagKeyFile, flagServer}},
	}},
	{"Servers", []commandRow{
		{"servers", "", "Your servers and their watchers", []commandFlag{flagJSON}},
		{"servers rm", "", "Forget one. Nothing changes on it", []commandFlag{flagServer, flagYes}},
		{"servers rename", "<new-name>", "A new name for the whole team. Old copies stay where they are", []commandFlag{flagServer}},
		{"keys", "", "The SSH keys that may log in as root", []commandFlag{flagServer, flagJSON}},
		{"keys add", "<file.pub>", "Let one more key in, named after its person", []commandFlag{
			{"name", "<person>", "who the key is for, like anna; one key per name. Asked on a terminal"},
			flagServer,
		}},
		{"keys rename", "<name|fingerprint> <new-name>", "Give a key another name", []commandFlag{flagServer}},
		{"keys rm", "<name|fingerprint>", "Take a key out. Then it says what to change", []commandFlag{flagServer, flagYes}},
		{"registry", "", "The registries it is logged in to for private images", []commandFlag{flagServer, flagJSON}},
		{"registry set", "<registry> <user>", "Log it in. The token is asked", []commandFlag{flagServer}},
		{"registry rm", "<registry>", "Log it out", []commandFlag{flagServer, flagYes}},
		{"alerts", "", "Where alerts go", []commandFlag{flagServer, flagJSON}},
		{"alerts add", "<kind>", "telegram, slack, discord, webhook or email", []commandFlag{
			{"token", "<bot-token>", "the token of your Telegram bot"},
			{"chat-id", "<id>", "the Telegram chat the alerts go to"},
			{"url", "<url>", "the webhook URL of Slack, Discord or your own"},
			{"to", "<address>", "the address the emails go to"},
			{"smtp", "<host:port>", "the SMTP server that sends the emails, like smtp.example.com:587"},
			{"user", "<user>", "the user at the SMTP server"},
			{"from", "<address>", "who the emails are from, when the user is not an address"},
			flagServer,
		}},
		{"alerts rm", "<n>", "Remove one", []commandFlag{flagServer, flagYes}},
		{"alerts test", "", "Send a test alert", []commandFlag{flagServer}},
		{"secure", "", "SSH only over Tailscale. A firewall for the rest", []commandFlag{
			{"tunnel", "off", "off: the web on ports 80 and 443 again, not through the tunnel"},
			flagServer,
		}},
		{"knocks", "", "What the firewall dropped, by port", []commandFlag{flagServer, flagJSON}},
		{"update", "", "Update this CLI to the newest release", updateFlags},
		{"update", "--server <server>", "A server to this CLI's version", updateFlags},
		{"update", "--app <app>", "A catalog app to its newest images. --version 2.15.1 picks one", updateFlags},
	}},
	{"Watcher", []commandRow{
		{"watcher", "", "Each server's watchers. Your plan of " + cloudName, []commandFlag{flagJSON}},
		{"watcher connect", "", "The server reports to " + cloudName + ". Signs you in", []commandFlag{flagServer}},
		{"watcher connect", "<url> <token>", "Or to a watcher you run", []commandFlag{flagServer}},
		{"watcher disconnect", "[url]", "It no longer does", []commandFlag{flagServer, flagYes}},
		{"watcher logout", "", "Sign this laptop out of " + cloudName, nil},
		{"watcher run", "", "Run a watcher on another machine than your servers", []commandFlag{
			{"listen", "<address>", "the address it listens on"},
			{"config", "<file>", "the config file"},
			{"dir", "<folder>", "where it keeps what it knows"},
		}},
		{"watcher token", "", "On the watcher: the line that connects a server", []commandFlag{
			{"url", "<url>", "the address daemons reach this watcher at; asked on a terminal"},
			{"config", "<file>", "the config file"},
			flagServer,
		}},
	}},
	{"On the server", []commandRow{
		{"unlock", "", "Open port 22 again from your provider's console", nil},
		{"daemon uninstall", "", "Remove " + build.Name + ". The apps keep running", []commandFlag{
			{"apps", "", "remove the apps with their data, the proxy, the tunnel and the firewall too"},
			flagYes,
		}},
	}},
	{"", []commandRow{
		{"config set", "--picker off", "Never ask for a missing --app or --server", []commandFlag{
			{"picker", "<on|off>", "on a terminal, ask for a missing --app or --server; on by default"},
		}},
		{"version", "", "Show the version", []commandFlag{flagJSON}},
		{"help", "", "Show this help", []commandFlag{flagJSON}},
	}},
}

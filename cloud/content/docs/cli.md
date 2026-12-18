---
title: "CLI"
description: "Every moin command in one pattern. The terminal UI. Every app command names --app and --server. --json on every reading command for scripts and AI agents."
group: "Reference"
order: 1
---

`moin` is one program. On your laptop it is the CLI and the terminal UI. On a server it does the work. `moin help` lists every command, and every command shows its flags with `--help`.

## One pattern

1. **Words without dashes are the command.** A list is a plural noun: `moin domains`. A change is a noun and a verb: `moin domains add`. An action is a verb: `moin deploy`.
2. **Then what it acts on**: a value, like the domain: `moin domains add my-app.example.com`.
3. **The app and its server are flags**: `--app my-app --server my-server`. Every command for one app needs both.
4. **The other flags are optional.** Leave one out and the sensible thing happens. Every flag is a long word, like `--server` or `--yes`. The one short flag is `-h`, the same as `--help`. A flag that does not exist says so, with the flags the command has.

The verb comes right after the noun: `moin env set API_KEY --app my-app --server my-server`. Then flags may come before or after the value: `moin domains add my-app.example.com --app my-app --server my-server` is `moin domains add --app my-app --server my-server my-app.example.com`.

## Name the app and its server

Every command for one app names it with `--app` and its server with `--server`: `moin logs --app my-app --server my-server`. A command for one server names it with `--server`: `moin secure --server my-server`. moin never guesses either from the folder you are in.

- Leave one out on a terminal and moin asks. [When you leave out --server or --app](#when-you-leave-out---server-or---app)
- Leave one out in a script, CI or an AI agent, with no terminal, and moin stops. It prints the command to type, with what you gave, and what you can pick from:

  ```text
  ✗ which app? Type: `moin logs --app <app> --server my-server`. Apps on my-server: my-app, blog
  ```

- A word the command does not take, like `moin logs my-app`, stops with the command's usage. It never acts.
- An empty `--app` or `--server`, like `--server "$SERVER"` with nothing in `$SERVER`, stops too. It is never read as left out.
- A command moin prints for you is built from the command's own words, `--app`, `--server` and placeholders like `<domain>`. It never repeats what you typed, which may hold a secret. Only a server this laptop has is named.
- A list shows everything without flags: `moin apps`, `moin domains`, `moin networks`, `moin env`, `moin deploys`, `moin backups`, `moin keys`, `moin registry`, `moin alerts`, `moin knocks`. `--app` and `--server` narrow it.
- A server is known by its own name, like `my-server`. The name lives on the server. `moin servers add <user@host>` adds it to this laptop, and only names this laptop has work. Any other word stops, with the names this laptop has.
- moin keeps your servers in `~/.config/moin/servers`, one per line: the name, how this laptop reaches it with `ssh`, like `root@203.0.113.7`, and its tailnet address once `moin secure` closed public SSH. Which app runs where, your servers know. moin asks them.
- A server that got a new name on another laptop answers with it. The next `moin apps` or `moin servers` follows it, and says so in one line.

## When you leave out --server or --app

You typed `moin logs` and forgot which app. On a terminal, moin asks. One question at a time, like this:

```text
? Which server?
▌ web-1  3 apps
  web-2  1 app
↑↓ move · enter pick · esc stop
```

- `↑` `↓` move. Type a few letters to make a long list short. `enter` picks. `esc` stops, and nothing runs.
- Then it asks which app, with its state: running, stopped or crashed. `moin deploy` adds `+ New app` on top. It asks for the name, with your folder's name typed in. [Deploy your code](/docs/deploy#deploy-your-code)
- moin always asks, even with one choice. Then the list has one row, and `enter` picks it. moin never picks on its own.
- A question you answered shrinks to one line. At the end moin shows the whole command. Next time you can type it right away. Other values you typed show as placeholders there, like `<domain>`, so a secret never shows:

  ```text
  ✓ Which server? web-1
  ✓ Which app? shop
  → moin logs --app shop --server web-1
  ```

- A command that removes something still asks `y/N` after the picks: `y` says yes, `n` or `enter` say no. `--yes` skips only that `y/N`. It never picks a server or an app for you.
- moin asks only when you type into a terminal and it prints to one. A script, a pipe, a file like `moin logs > out.txt`, or a run with `CI` set gets no question. It gets the stop with the command to type, as above. An AI agent that runs in a real terminal should turn the picker off once.

Don't want to be asked? Turn it off:

```bash
moin config set --picker off
```

Then a missing `--server` or `--app` stops, also on a terminal. `moin config set --picker on` turns it on again. It is the one line `picker off` in `~/.config/moin/config`, a file you may edit by hand too. A `picker` line that says something else than `on` or `off` stops every command that would ask, and names the file.

## Leave a value out

The app and the server are asked with the picker, above. Other values are asked on a terminal, the same way: a list to pick from, like an alert kind, a database or the deploy to go back to, or a question, like the key file, the domain or the watcher token. A secret, like a token or a password, never shows as you type or paste it. In scripts, pass the flags. Without a terminal moin stops and names the one to pass.

## The terminal UI

`moin` alone, on a terminal, opens the terminal UI. Every server is asked again every 5 seconds.

```bash
moin
```

It has three tabs. The top line says which one is open and what needs you.

- **Apps**: every app, by server, with its state and release. On the right: its address, its deploys and its backups.
- **Servers**: every server, with its apps, its watchers, its SSH and its knocks. An outdated server says so, with `moin update --server <server>`.
- **Backups**: every app with a database, its copies and the last restore check.

Pick an app and press Enter: its logs, following. `esc` goes back.

| Key | What it does |
| --- | --- |
| `↑` `↓`, or `k` `j` | select |
| `tab`, `←` `→`, or `1` `2` `3` | switch the tab: Apps, Servers, Backups |
| `enter` | an app: its logs. A server: its apps. A copy: restore it |
| `esc`, `backspace`, or `←` | back from the logs |
| `r` | restart the app, after you say `y` |
| `b` | go back to an older deploy: pick one, then say `y` |
| `c` | a copy of the app's databases now |
| `R` | put a database back to a copy: pick one, then say `y` |
| `o` | open the app's address in your browser |
| `C` | the compose file moin runs, in your `$PAGER` |
| `?` | the keys. Any key closes them |
| `q` | quit |

Each step that changes a server asks first, in a window, with the same questions as the CLI: a list picks with `↑` `↓`, typing and `enter`; yes or no takes `y` or `n`. `esc` stops. Then it shows a spinner. The same actions are the commands below. Deploy from the app's folder with `moin deploy --app my-app --server my-server`.

Before your first server, `moin` shows three steps: `moin servers add <user@host>`, `cd my-app`, `moin deploy --app my-app --server <name>`. Without a terminal, `moin` prints the table instead. So does `moin apps`.

## Status

| Command | What it does |
| --- | --- |
| `moin` | the terminal UI, or a table of every server and app, and what needs you |
| `moin apps` | the table: every app on every server, its release, its state and its address. `--app` and `--server` narrow it |
| `moin apps rm --app <app> --server <server>` | remove the app: its containers, images, env and domains. Its volumes and copies stay. It asks first. [Remove an app](/docs/deploy#remove-an-app) |
| `moin servers` | your servers, the moin version on each, and the watchers each one reports to. A server that runs an older moin than the newest release says `outdated`, with `moin update --server <server>` |
| `moin servers add <user@host>` | add a server: `user@host`, an IP, a tailnet name or a name from your `~/.ssh/config`. Added by its tailnet name, moin keeps its tailnet address, `100.x.y.z`: it stays when the server gets a new name. A server with moin says its name. A new one gets moin, after a yes, and the name you type, or `--name my-server` in a script: lowercase letters, digits and dashes, at most 63. It starts with no app: [a server without apps](/docs/security#a-server-without-apps) |
| `moin servers rm --server <server>` | take a server off your list. Nothing changes on it. It asks first |
| `moin servers rename <new-name> --server <server>` | give a server a new name, for your whole team. It changes on the server, in Tailscale, at its watchers, in moin cloud and on this laptop. Other laptops follow the next time they run `moin`, `moin servers` or `moin apps`. Copies from before stay in the old name's folder in the bucket until they expire. [A new name](/docs/backups#a-new-name) |

Under the table, `moin` says what needs you. Each thing is one line with a `!`, and under it the command that settles it:

```text
SERVER      APP      DEPLOY   STATE       DOMAIN
my-server   my-app   v4       ● running   https://my-app.203-0-113-7.sslip.io

! my-app: no backup yet.
  moin backups set --bucket <name> --server my-server
! my-server: port 22 is open to the internet.
  moin secure --server my-server
! my-server reports to no watcher. Nobody notices when it is gone.
  moin watcher connect --server my-server
  Or run your own: https://moin.run/docs/watcher
```

- STATE is `running`, `stopped` when you stopped it with `moin stop`, or `crashed` when it does not run and you did not stop it.
- An app that crashed, an app with no backup yet, a daily check that did not prove today's copy, a backup key you have not made or confirmed.
- A port an app publishes to the internet, past the proxy. Port 22 open to the internet, Tailscale that does not run, a Tailscale key that expires within two weeks.
- A server that no watcher watches, or one that does not answer.
- Muted: an app you stopped, with `moin start --app <app> --server <server>`, an outdated server, with `moin update --server <server>`, and the knocks of the day. [Knocks](/docs/security#knocks)

With `--json`, each server has `latest`, the newest release moin knows, and `outdated`.

In the terminal UI the same lines show on the Servers tab.

## Deploy

In the tables below, `…` stands for `--app <app> --server <server>`, which every command for one app needs.

| Command | What it does |
| --- | --- |
| `moin deploy --app my-app --server my-server` | deploy the last commit of this folder as `my-app` to `my-server`, a server you added with `moin servers add`. The first deploy starts the app, later ones replace it |
| `moin deploy --app my-app --server my-server --image ghcr.io/you/my-app:1.4` | the server pulls this image from its registry instead of building. [Deploy an image](/docs/deploy#deploy-an-image-from-your-registry) |
| `moin deploy --app my-app --server my-server --image my-app:dev` | an image only your laptop has is sent over SSH |
| `moin deploy --app umami --server my-server --catalog umami` | an app from the [catalog](/docs/catalog). `--domain stats.example.com` gives it its domain before it starts |
| `moin deploy … --no-copy` | deploy even when the copy of the databases just before it fails |
| `moin deploy … --force` | deploy even when this folder does not move the app forward: it lacks the live commit, it is another folder of the repo, or the app runs a catalog app or an image. [A deploy only moves forward](/docs/deploy#a-deploy-only-moves-forward) |
| `moin deploys` | every deploy of every app: from where, what it runs, how it ended, how long it took. `--app` and `--server` narrow it. [Every deploy](/docs/deploy#every-deploy) |
| `moin deploys v7 …` | what deploy v7 printed |
| `moin rollback …` | pick an older release to run again. `--to v3` names it. Without a terminal, or with `--yes`, the one before |
| `moin restart …` | start the live release again, with its env and domains as they are now |
| `moin stop …` | stop the app. It stays stopped after a reboot, until `moin start`. Its data stays |
| `moin start …` | start a stopped app |
| `moin logs …` | the last 200 lines. `--follow` keeps printing new ones, `--tail 1000` shows more. `--json` prints them as a list of time, container and line |
| `moin exec … -- <command>` | run one command in the app's container. `--service db` picks another service |
| `moin follow` | what every app follows: a branch, an image, or nothing, and the last problem. `--app` and `--server` narrow it |
| `moin follow set --repo <url> --branch <name> …` | the server deploys each new commit of the branch, read with a deploy key. Both written out: no default branch, nothing read from your folder. [Deploy from CI](/docs/deploy#deploy-from-ci) |
| `moin follow set --image <ref> …` | the server deploys each new image your CI pushes under the tag, like `ghcr.io/you/my-app:main`. [Deploy after your tests pass](/docs/deploy#deploy-after-your-tests-pass) |
| `moin follow rm …` | stop following, and remove the deploy key from the server. It asks first |
| `moin catalog` | the apps of the catalog |
| `moin compose …` | the compose file moin runs, without a value of the env: `moin compose --app my-app --server my-server > compose.yml`. [Run it elsewhere](/docs/deploy#run-it-elsewhere) |

`moin deploy` goes only to a server with moin. `moin servers add` sets one up. `--catalog` and `--image` name the app with `--app` too. [Deploy](/docs/deploy)

A deploy only moves forward. Before it sends your folder, moin asks the server which commit runs live, and checks that your folder has it. When it does not, the folder holds another app's code, an older copy, or history that was rewritten, and moin stops: `git pull`, or deploy the right folder. In a monorepo, the folder in the repo must be the one the live release came from, like `apps/web`. [Deploy from a folder of a monorepo](/docs/deploy#deploy-from-a-folder-of-a-monorepo) A live catalog app, or an image without a commit, stops a folder deploy too. `--force` replaces the app anyway. `--yes` never does. A new app and `--catalog` have nothing to check. An app that follows a branch takes no deploy from a folder: push, or stop following first. [A deploy only moves forward](/docs/deploy#a-deploy-only-moves-forward)

## Env vars and domains

| Command | What it does |
| --- | --- |
| `moin env` | the names of the env vars of every app, never the values. `--app` and `--server` narrow it |
| `moin env set <NAME> …` | set one. The value is asked without showing it, or read from stdin. Never an argument. The app restarts with it |
| `moin env set --file <file\|-> …` | set each name of a `.env` file, or of stdin with `-`. The names not in it stay. Shows the names, never a value, and asks first. In a script, add `--yes` |
| `moin env rm <NAME> …` | remove one. It asks first |
| `moin domains` | the domains of every app. `--app` and `--server` narrow it |
| `moin domains add <domain> …` | add a domain, with HTTPS. `--service api` sends it to another service than the main one |
| `moin domains rm <domain> …` | remove one. It asks first |
| `moin password` | which apps ask visitors for a password, and the user. Never the password. `--app` and `--server` narrow it |
| `moin password set …` | every visitor needs a user and a password. The password is asked without showing it, or read from stdin. `--user <name>` names the user, `moin` when left out. [Password](/docs/deploy#password) |
| `moin password rm …` | everyone gets in again. It asks first |

## Networks

| Command | What it does |
| --- | --- |
| `moin networks` | the networks of every server, each with its apps and the names they answer to there. `--server` narrows it |
| `moin networks add <name> …` | put the app's main service on a network, right away. Nothing restarts. moin makes the network with its first app, and says so. The apps there reach it by its name, like `shop-db`. `--service worker` puts another service on it, as `shop-db-worker`. [Several apps on one server](/docs/deploy#several-apps-on-one-server) |
| `moin networks rm <name> …` | take the app off, right away. The network goes with its last app: then it asks first, and says so |

## Backups

| Command | What it does |
| --- | --- |
| `moin backups` | on top, where the copies of each server it shows go: its bucket (never the secret), whether that is locked, moin cloud, and whether your backup key is confirmed. Then the copies of every app, in your bucket and in moin cloud, one table with WHERE. Each app's schedule, the last 10 restore checks, and which copy each proved. `--app` and `--server` narrow it. It changes no setting. It only checks the bucket's lock again |
| `moin backups … --from <server>` | the copies another server made, like one that is gone |
| `moin backups add …` | a copy now |
| `moin backups restore … --to <copy>` | go back to a copy from `moin backups`, a time like `2026-11-27T14:07` in UTC, `undo-…`, or `before-sql`. From the bucket or moin cloud. It asks first, and keeps the data from before as an undo. Without `--to` it lists the newest copies and stops |
| `moin backups restore … --from <server> --to <copy>` | restore a copy another server made. It needs your backup key: `--key-file key.txt`, `--key-file -` for stdin, or else it is asked |
| `moin backups download … --copy <copy>` | one copy as a file on your laptop, opened with your backup key. `--out file` where, `--out -` stdout, `--key-file` the key from a file. Without `--copy` it lists the newest copies and stops. [Download a copy](/docs/backups#download-a-copy) |
| `moin backups set … --every 1h --keep 30d` | how often the app is copied, and how long each copy stays. Give one or both. Each app has its own: every hour, kept 7 days, until you set it. [How often](/docs/backups#how-often) |
| `moin sql "<query>" …` | the rows of a query on the app's database. It only reads. `--limit 200` rows at most, `--db <name>` when the app has several. [Look at your data](/docs/backups#look-at-your-data) |
| `moin sql --tables …` | the tables of the database |
| `moin sql "<statement>" --write …` | change the data. moin shows the statement, asks, takes a copy, then runs it in one transaction. Undo it with `moin backups restore --app <app> --server <server> --to before-sql` |
| `moin backups set --server <server> --bucket <name>` | set the server's bucket. moin asks for what you left out, and the secret key. Then it shows your backup key once, on a terminal |
| `moin backups set --server <server> --new-key` | a new backup key of yours, shown once, only on a terminal. It asks first when the server has one |
| `moin backups set --server <server> --public-key age1pq1…` | a backup key you have, like the one of your other server |
| `moin backups confirm --server <server>` | paste your backup key, or give it with `--key-file`. moin opens a fresh copy with it, on your laptop |

An app with several databases: `--db <name>` names one.

`moin backups set` changes one thing at a time: an app's schedule, the bucket or the backup key. Only `--public-key` may come with `--bucket`.

In a script, `moin backups set --bucket` takes `--endpoint` and `--access-key` too, and reads the secret key from stdin. `--region` and `--path` are optional. A script never sees a new backup key: give the server one you have with `--public-key`, in the same call, then confirm it with `moin backups confirm --key-file`. [Backups](/docs/backups#the-bucket)

## The team and alerts

| Command | What it does |
| --- | --- |
| `moin keys` | the SSH keys that may log in as root on each server, by name: your team. `--server` narrows it to one |
| `moin keys add <file.pub> --name <person> --server <server>` | let one more key in. `--name` is who it is for, one key per name. A key that is there already stops |
| `moin keys rename <name\|fingerprint> <new-name> --server <server>` | give a key another name. Only its name changes |
| `moin keys rm <name\|fingerprint> --server <server>` | take a key out, by its name or its fingerprint. Then it lists what to change |
| `moin registry` | the registries each server is logged in to, for private images. Never a token. `--server` narrows it to one |
| `moin registry set <registry> <user> --server <server>` | log the server in. The token is asked, or read from stdin |
| `moin registry rm <registry> --server <server>` | log the server out |
| `moin alerts` | where each server sends its alerts, numbered. `--server` narrows it to one |
| `moin alerts add telegram --server <server> --token … --chat-id …` | alerts to Telegram |
| `moin alerts add slack --server <server> --url …` | alerts to Slack. `discord` takes `--url` too |
| `moin alerts add webhook --server <server> --url …` | alerts as JSON to your own URL, signed. Prints the signing secret once. [Webhooks](/docs/watcher#webhooks) |
| `moin alerts add email --server <server> --to … --smtp host:port --user …` | alerts by email, through your SMTP server (STARTTLS, or TLS on port 465). The password is asked, or read from stdin. `--from` when the user is not an address |
| `moin alerts rm <n> --server <server>` | remove one, by its number in `moin alerts` |
| `moin alerts test --server <server>` | send a test alert to each |

`moin alerts add` sends a test alert first, and keeps it only when that went out. [Security](/docs/security#the-team)

## Watcher

| Command | What it does |
| --- | --- |
| `moin watcher` | each server's watchers. For moin cloud also your plan, the trial days left and the billing link |
| `moin watcher connect --server <server>` | the server reports to moin cloud. The first time, the browser signs this laptop in |
| `moin watcher connect <url> <token> --server <server>` | the server reports to a watcher you run |
| `moin watcher disconnect [url] --server <server>` | the server stops reporting there. Without an address: moin cloud. It asks first |
| `moin watcher logout` | sign this laptop out of moin cloud. The servers keep reporting. [Sessions](/docs/cloud#sessions) |
| `moin watcher run` | run a watcher, on another machine than your servers. `--listen :8080` the address it listens on, `--config` its config file, `--dir` where it keeps what it knows |
| `moin watcher token --server <server>` | on the watcher: a token for a server, and the exact line to paste on your laptop. `--url` the address daemons reach it at, `--config` its config file |

[Watcher](/docs/watcher), [moin cloud](/docs/cloud)

## Updates and the server

| Command | What it does |
| --- | --- |
| `moin update` | update the CLI on your laptop to the newest release |
| `moin update --server <server>` | put the version of your CLI on the server. A server with a backup key from before gets a new one, shown once on a terminal, or `--public-key age1pq1…` for one you have. [Keys from before](/docs/backups#keys-from-before) A server older than v1.0.0-beta.48 is too old for it: download moin v1.0.0-beta.48 from [GitHub](https://github.com/axadrn/moin/releases/tag/v1.0.0-beta.48), run its `update --server <server>`, then `moin update --server <server>` again. Do not uninstall moin or add the server again |
| `moin update --app <app> --server <server>` | a [catalog](/docs/catalog#update-one) app to the newest images of its version, after a copy of its databases. `--version 2.15.1` picks one |
| `moin daemon uninstall` | on the server: remove moin. The apps keep running |
| `moin daemon uninstall --apps` | on the server: remove moin and every app, with its data |
| `moin config set --picker <on\|off>` | on this laptop: ask for a missing `--app` or `--server` on a terminal, or stop with the command. On by default |
| `moin version` | the version. `--json` prints it as JSON |
| `moin help` | every command. `--json` prints them as a list, with their flags, for scripts and AI agents |

## Security

| Command | What it does |
| --- | --- |
| `moin secure --server <server>` | SSH only over Tailscale, the web through a Cloudflare Tunnel, a firewall for the rest |
| `moin secure --server <server> --tunnel off` | the web on ports 80 and 443 again, not through the tunnel |
| `moin unlock` | on the server, in your provider's web console: open port 22 again |
| `moin knocks` | the connection attempts the firewall of each server dropped, by port. `--server` narrows it to one |

[Security](/docs/security)

## Remove moin from a server

Log in to the server, and run it there as root:

```bash
ssh -t root@203.0.113.7
moin daemon uninstall
```

```text
✓ Remove moin from this server? The apps keep running. yes
→ stopping the moin-daemon service
→ removing /usr/local/bin/moin
✓ moin is removed from this server
  Still here: the apps my-app with their data in /var/lib/moin/apps; the proxy container moin-traefik, and the tunnel when it was on; the config in /etc/moin/config.yml, which holds the keys of the bucket, and the server's backup key next to it; Docker.
  Remove the apps and their data too, as root, with moin daemon uninstall --apps
```

- Without `--apps`: the daemon goes, and with it the backups, the restore checks and the reports. The apps keep running, with their data and HTTPS.
- Without `--apps`, what the apps follow goes too, with their deploy keys. A push deploys nothing, also after moin is installed again.
- Without `--apps`, public port 22 opens again and the firewall goes: `moin unlock` goes with moin, so nothing may stay closed behind it. The config forgets what was closed. It keeps the tunnel, which still carries the web. So a moin installed again keeps the web in the tunnel too.
- With `--apps`: every app goes too, with its data, its images, its networks (it names each), the proxy, the tunnel and the firewall. So do `/etc/moin/config.yml` and the server's backup key. Your own backup key still opens the copies in the bucket. This can't be undone. The firewall goes first. When it can't, nothing else goes, and `moin unlock` stays.
- Docker stays either way.
- In a script, add `--yes`.

Then, on your laptop: `moin watcher disconnect <url> --server my-server` for each watcher, or it says the server went silent. And `moin servers rm --server my-server`.

## Asking first

A command that deletes or replaces something asks first, like a restore, `moin sql --write`, `moin keys rm`, `moin registry rm` or `moin domains rm`. On a terminal you answer `y`. In a script it needs `--yes`, or it stops.

## For scripts: --json

Every command that reads takes `--json`, and prints JSON instead of a table:

```bash
moin --json
moin backups --app my-app --server my-server --json
```

A list is always a list, also with one entry. `moin backups --json` has `servers`, one entry per server it shows with where its copies go and your backup key, and `apps`, one entry per app with its server, schedule and databases. `moin domains --json`, `moin env --json` and `moin deploys --json` have one per app too, each with its server and app. `moin networks --json`, `moin keys --json`, `moin registry --json`, `moin alerts --json` and `moin knocks --json` have one per server.

`moin deploy`, `moin rollback`, `moin backups add` and `moin backups restore` take it too. Then the log goes to stderr, and stdout holds only the JSON.

`moin logs --json` prints the lines there are. It takes no `--follow`.

A command that fails exits with a code other than 0, and says why. `moin exec` exits with the code of the command it ran.

## New versions

Once an hour at most, the CLI asks GitHub for the newest release. When one is out, it says so after the command: `moin v1.2.4 is out, you run v1.2.3.` It never updates by itself. [Updates](/docs/security#updates)

A server that runs an older moin than the newest release is outdated. `moin`, `moin servers`, the terminal UI and the watcher's pages say so, with `moin update --server <server>`. That puts your CLI's version on the server, so when your CLI is older too, `moin update` comes first.

What it asks, exactly:

- One request to `github.com/axadrn/moin/releases/latest`. GitHub answers with the newest version.
- The CLI asks only for commands you run in a terminal. The daemon never asks.
- It runs next to the command. When the command is done, moin waits a second at most, then drops a slow answer.
- A watcher you run asks the same, once an hour, to mark outdated servers. moin cloud never asks: it knows the newest from its changelog.
- moin sends nothing about you. GitHub sees what every web request shows, like your IP address. moin never sees it.

Turn it off:

```bash
export MOIN_NO_UPDATE_CHECK=1
```

For a watcher you run, set it where it runs, like `Environment=MOIN_NO_UPDATE_CHECK=1` under `[Service]` in its systemd unit. Then no server is marked outdated. Hear about releases another way: the [changelog](/changelog) has an RSS feed, or on GitHub, Watch, then Custom, then Releases.

## AI agents

There is no MCP server, and none is needed. AI coding agents like Claude Code, Codex and Cursor use the CLI like you do.

- They read with `--json`.
- `moin help --json` lists every command with its flags.
- Anything that deletes needs `--yes`, so it shows in the agent's transcript.
- They run with your SSH key, so they can do what you can. Give an agent what you would give a colleague. [moin for agents](/docs/agents)

Put this in your project's `AGENTS.md` or `CLAUDE.md`:

```markdown
Deploy with `moin deploy --app my-app --server my-server`. Check with `moin --json`.
```

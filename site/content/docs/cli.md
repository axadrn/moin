---
title: "CLI"
nav: "CLI Reference"
description: "Every moin command in one pattern: moin <thing> <action>. The terminal UI. Every app command names --app and --server. --json on every reading command for scripts and AI agents."
group: "Docs"
order: 9
---

`moin` is one program. On your computer it is the CLI and the terminal UI. On a server it does the work. `moin help` lists every command. Add `--help` to any command: after `moin backup` it lists what backup does. After `moin backup restore` it shows the flags.

What each command runs on the server, as plain ssh, docker and files: [What moin runs](/docs/what-moin-runs).

## One pattern

1. **Every command is `moin <thing> <action>`.** The thing is one word, singular: server, app, env, domain, network, password, follow, catalog, backup, key, registry, alert, cloud, daemon.
2. **The thing alone lists.** `moin domain` lists the domains. An action does something: `moin domain add`, `moin app deploy`.
3. **Then what it acts on**: a value, like the domain: `moin domain add my-app.example.com`.
4. **The app and its server are flags**: `--app my-app --server my-server`. Every command for one app needs both.
5. **The other flags are optional.** Leave one out and the sensible thing happens. Every flag is a long word, like `--server` or `--yes`. The one short flag is `-h`, the same as `--help`. A flag that does not exist says so, with the flags the command has.
6. **moin itself** has five: `moin` (the overview), `moin web`, `moin update`, `moin version`, `moin help`.

The action comes right after the thing: `moin env set API_KEY --app my-app --server my-server`. Flags may come before or after the value: `moin domain add my-app.example.com --app my-app --server my-server` is `moin domain add --app my-app --server my-server my-app.example.com`.

## Name the app and its server

Every command for one app names it with `--app` and its server with `--server`: `moin app logs --app my-app --server my-server`. A command for one server names it with `--server`: `moin server secure --server my-server`. moin never guesses either from the folder you are in.

- Leave one out on a terminal and moin asks. [When you leave out --server or --app](#when-you-leave-out---server-or---app)
- Leave one out in a script, CI or an AI agent, with no terminal, and moin stops. It prints the command to type, with what you gave and what you can pick from:

  ```text
  ✗ which app? Type: `moin app logs --app <app> --server my-server`. Apps on my-server: my-app, blog
  ```

- A word the command does not take, like `moin app logs my-app`, stops with the command's usage. It never acts.
- An empty `--app` or `--server`, like `--server "$SERVER"` with nothing in `$SERVER`, stops too. It is never read as left out.
- A command moin prints for you is built from the command's own words, `--app`, `--server` and placeholders like `<domain>`. It never repeats what you typed, which may hold a secret. Only a server this computer has is named.
- A list shows everything without flags: `moin app`, `moin domain`, `moin network`, `moin env`, `moin app history`, `moin backup`, `moin key`, `moin registry`, `moin alert`. `--app` and `--server` narrow it.
- A server is known by its own name, like `my-server`. The name lives on the server. `moin server add <user@host>` adds it to this computer. Only names this computer has work. Any other word stops with the names this computer has.
- moin keeps your servers in `~/.config/moin/servers`, one per line: the name, how this computer reaches it with `ssh` (like `root@203.0.113.7`), and its tailnet address once `moin server secure` closed public SSH. Your servers know which app runs where. moin asks them.

### Names

Servers, apps, SSH keys and networks follow one rule: lowercase letters, digits and dashes, 1 to 63 characters, starting and ending with a letter or digit.

## When you leave out --server or --app

You typed `moin app logs` and forgot which app. On a terminal, moin asks. One question at a time, like this:

```text
? Which server?
▌ web-1  3 apps
  web-2  1 app
↑↓ move · enter pick · esc stop
```

- `↑` `↓` move. Type a few letters to make a long list short. `enter` picks. `esc` stops and nothing runs.
- Then it asks which app, with its state: running, stopped or crashed. `moin app deploy` adds `+ New app` on top. It asks for the name, with your folder's name typed in. [Deploy your code](/docs/deploy#deploy-your-code)
- moin always asks, even with one choice. Then the list has one row and `enter` picks it. moin never picks on its own.
- A question you answered shrinks to one line. At the end moin shows the whole command. Next time you can type it right away. Other values you typed show as placeholders there, like `<domain>`, so a secret never shows:

  ```text
  ✓ Which server? web-1
  ✓ Which app? shop
  → moin app logs --app shop --server web-1
  ```

- A command that removes something still asks `y/N` after the picks: `y` says yes, `n` or `enter` say no. `--yes` skips only that `y/N`. It never picks a server or an app for you.
- moin asks only when you type into a terminal and it prints to one. A script, a pipe, a file like `moin app logs > out.txt`, or a run with `CI` set gets no question. It gets the stop with the command to type, as above. An AI agent that runs in a real terminal sets `CI=1`.

## Leave a value out

The app and the server are asked with the picker above. Every other value a command needs is asked on a terminal the same way, like the domain of `moin domain add`: a list to pick from when there is one, like the alert kind, else a question. Optional flags are never asked. A secret, like a token or a password, never shows as you type or paste it. In scripts, pass the flags. Without a terminal moin stops and names the one to pass.

## The terminal UI

`moin` alone, on a terminal, opens the terminal UI. Every server is asked again every 5 seconds.

```bash
moin
```

It has five tabs. The top line says which one is open and what needs you.

- **Apps**: every app, by server, with its state and deploy. On the right: its address, its deploys and its backups.
- **Servers**: every server, with its apps, whether moin cloud watches it and its SSH (`Tailscale` / `Cloudflare Tunnel` / `moin cloud`). An outdated server says so, with `moin update`.
- **Backups**: every app with a database, where backups live (`bucket`, `moin cloud`, or `both`), its backups and the last restore check.
- **Catalog**: ready-to-run open source apps you can deploy with one command.
- **Cloud**: connected servers, domain uptime checks (`status_code` + `checked_at`), outages, plan, and billing (`moin cloud billing`).

The terminal UI runs the CLI. Every action is a command of the table below, run by the same `moin` in the background:

1. A key or `ctrl+k` picks the command. The selected app and its server are filled in.
2. A command that only reads runs at once, like the logs. A command that changes something and does not ask first, like a restart, shows its exact command line in a window: `enter` on Run runs it. From `ctrl+k`, the window also lists the optional flags: pick one to set it.
3. The output shows as it comes, with a spinner. Every question the command asks shows in a window, the same as on the CLI: a list, a question, a hidden secret or a `y/N`. A secret goes to the command, never into its command line.
4. A clear result line. The data loads again at once. Only a run with nothing but step lines and no error closes on its own. Anything else, like a key it shows once, stays until `esc`. After an action started from the logs, the logs come back.

`esc` always goes back and never stops anything. A change keeps running when you go back: the status line shows it, and its row says what it does. You can look around and read meanwhile, like the logs. Until it ends, no other change starts. A question of a change shows only while you watch it. Out of sight, its row and the status line say it waits for you, and `w` shows the change with its question. So does a change that ends with output worth reading. `q` while a change runs asks first.

`ctrl+k` lists every command, with what it does. Type to filter, `enter` picks one. The logs follow until `esc`. `app sql` and `app exec` ask for the query or the command in a field first, split into words like a shell does. Nothing takes over the screen: no shell, no pager. So `-` for stdout or stdin, like `--out -`, is for the CLI only.

Each view shows its own keys at the bottom, then the keys that work everywhere. Mouse clicks and the scroll wheel work across tabs, section sub-tabs, list items, detail actions, command picker rows, and overlays (click outside an overlay to close it). `/` filters the current list inline (`enter` keeps the filter, `esc` clears it), or finds text in any output, including logs: type it, `enter` jumps to the newest line with it, `n` to the one before, `esc` clears the find. When no line has it, the find stays open and says so.

| Key | Where | What it does |
| --- | --- | --- |
| `ctrl+k` | everywhere | every command (search & run, including `moin server rm --force`) |
| `D` | everywhere | open the docs section for the current view in your browser |
| `?` | everywhere | the keys of this view. Any key closes them |
| `q` or `ctrl+c` | everywhere | quit. While a change runs, it asks first |
| `w` | while a change runs out of sight | show it, with its question |
| `1` `2` `3` `4` `5` | a tab | switch tab: Apps, Servers, Backups, Catalog, Cloud |
| `tab` / `shift+tab` | a tab | next / previous tab |
| `←` `→`, `h` `l`, or `[` `]` | Apps, Servers | previous / next section sub-tab |
| `↑` `↓`, or `k` `j` | a tab or detail | move through list items or detail actions |
| `/` | a tab | inline filter for the current list (`enter` keeps it, `esc` clears) |
| `enter` | master list | open detail actions (`enter` runs the selected action, `esc` returns) |
| `r` | an app | restart it: `moin app restart` |
| `b` | an app | go back to an older deploy: `moin app rollback` |
| `d` | an app | its domains: `moin domain` |
| `n` | an app | the networks of its server: `moin network` |
| `o` | an app | open its address in your browser |
| `c` | an app | a backup of its databases now: `moin backup add` |
| `R` | an app | put a database back to a backup: `moin backup restore` |
| `C` | an app | the compose file moin runs: `moin app compose` |
| `↑` `↓`, `k` `j`, `pgup` `pgdown` | output | scroll |
| `/` | output | find text |
| `n` | output, after a find | the next line with it |
| `esc` or `backspace` | output, after a find | clear the find |
| `←` or `h` | output, after a find | clear the find and go back |
| `esc`, `backspace`, `←` or `h` | output that reads, or ended | back. A read stops (`q` also closes a read) |
| `esc`, `backspace`, `←` or `h` | output of a running change | back. The change keeps running |
| `ctrl+c` | output of a running change | stop watching, like `ctrl+c` on the CLI. The change goes on on the server |

The keys of an app work on the Apps and Backups tabs and in the output, for the selected app. While a change runs, the ones that change something wait for it.

Before your first server, `moin` shows three steps: `moin server add <user@host>`, `cd my-app`, `moin app deploy --app my-app --server <name>`. Without a terminal, `moin` prints the table instead. So does `moin app`.

## The local web UI

`moin web` opens a local web UI on your computer. Stop the command and it is gone.

```bash
moin web
moin web --no-open
```

- It listens only on `127.0.0.1` with a random free port, prints a one-time URL with a random token, and opens your browser unless you pass `--no-open`.
- It mirrors the terminal UI 1:1 with five Master-Detail tabs (`Apps`, `Servers`, `Backups`, `Catalog`, `Cloud`) and a command palette (`cmd+k` or `ctrl+k`) covering every command in the table below.
- It shows a live CLI command preview, copy-only Type-to-Confirm dialogs for destructive commands, `Tailscale` / `Cloudflare Tunnel` / `moin cloud` indicators, backup `Where` (`bucket`, `moin cloud`, or `both`), and domain uptime `status_code` + `checked_at`.
- Every action runs the real `moin` binary in the background over the same question pipe as the terminal UI, so pickers, text inputs, hidden secrets and `y/N` confirmations appear as dialogs in the page.
- Live output streams into the console with cancel. Click **Stop** or press `ctrl+c` to shut it down.

## moin

| Command | What it does | Example |
| --- | --- | --- |
| `moin` | The terminal UI, or a table of every server and app and what needs you. `--json` prints JSON. | `moin --json` |

Under the table, `moin` says what needs you. Each thing is one line with a `!`, and under it the command that settles it:

```text
SERVER      APP      DEPLOY   STATE       DOMAIN
my-server   my-app   v4       ● running   https://my-app.203-0-113-7.sslip.io

! my-app: no backup yet.
  moin backup set --bucket <name> --server my-server
! my-server: port 22 is open to the internet.
  moin server secure --server my-server
! my-server does not report to moin cloud. Nobody notices when it is gone.
  moin cloud connect --server my-server
```

- STATE is `running`, `stopped` when you stopped it with `moin app stop`, or `crashed` when it does not run and you did not stop it.
- An app that crashed, an app with no backup yet, a daily check that did not prove today's backup, a backup key you have not made or confirmed.
- A port an app publishes to the internet, past the proxy. Port 22 open to the internet, Tailscale that does not run, a Tailscale key that expires within two weeks. A certificate that runs out within two weeks: the proxy did not renew it.
- A server moin cloud does not watch, or one that does not answer.
- Muted: an app you stopped, with `moin app start --app <app> --server <server>`, and an outdated server, with `moin update`.

With `--json`, each server has `latest`, the newest release moin knows, and `outdated`.

In the terminal UI the same lines show on the Servers tab.

## server

| Command | What it does | Example |
| --- | --- | --- |
| `moin server` | Your servers, the moin version on each and whether it reports to moin cloud. An outdated server says `outdated`, with `moin update`. `--json` prints JSON. | `moin server --json` |
| `moin server add <user@host>` | Add a server: `user@host`, an IP, a tailnet name or a name from `~/.ssh/config`. Added by its tailnet name, moin keeps its `100.x.y.z` address. A server with moin says its name. A server with an older moin gets this CLI's version after a yes (`--yes` in a script). One with a newer moin needs `moin update` first. A new one gets moin after a yes (`--yes` in a script) and a [name](#names) (`--name my-server`). The name stays. It starts with no app: [a server without apps](/docs/security#a-server-without-apps). | `moin server add root@203.0.113.7 --name web-1` |
| `moin server rm` | Take a server off your list. Nothing changes on it. Stops while apps still run or the server is unreachable. It asks first (`--yes` in a script). | `moin server rm --server web-1` |
| `moin server rm --force` | Forget a server even if apps still run or it is unreachable. | `moin server rm --server web-1 --force` |
| `moin server secure` | SSH only over Tailscale. The web through a Cloudflare Tunnel. A firewall for the rest. [Security](/docs/security) | `moin server secure --server web-1` |
| `moin server secure --tunnel off` | The web on ports 80 and 443 again. Not through the tunnel. | `moin server secure --tunnel off --server web-1` |
| `moin server update` | Put this CLI's version on only this server. `moin update` does every server. | `moin server update --server web-1` |

## app

| Command | What it does | Example |
| --- | --- | --- |
| `moin app` | Every app on every server: its deploy, its state and its address. `--app` and `--server` narrow it. `--json` prints JSON. | `moin app --server web-1` |
| `moin app deploy` | Deploy the last commit of this folder to a server you added with `moin server add`. The first deploy starts the app. Later ones replace it. Takes `--json`. | `moin app deploy --app shop --server web-1` |
| `moin app deploy --image <image>` | Run this image instead of building. The server pulls one from its registry, like `ghcr.io/you/shop:1.4`. An image only your computer has, like `shop:dev`, is sent over SSH. [Deploy an image](/docs/deploy#deploy-an-image-from-your-registry) | `moin app deploy --image ghcr.io/you/shop:1.4 --app shop --server web-1` |
| `moin app deploy --catalog <name>` | Deploy an app from the [catalog](/docs/catalog). `--domain stats.example.com` gives it its domain before it starts. | `moin app deploy --catalog umami --domain stats.example.com --app umami --server web-1` |
| `moin app deploy --no-backup` | Deploy even when the backup of the databases just before it fails. | `moin app deploy --no-backup --app shop --server web-1` |
| `moin app deploy --force` | Deploy even when this folder does not move the app forward: it lacks the live commit, it is another folder of the repo, or the app runs a catalog app or an image. [A deploy only moves forward](/docs/deploy#a-deploy-only-moves-forward) | `moin app deploy --force --app shop --server web-1` |
| `moin app history` | Every deploy of every app: from where, what it runs with its commit message, how it ended and how long it took. `--app` and `--server` narrow it. `--json` prints JSON. [Every deploy](/docs/deploy#every-deploy) | `moin app history --app shop --server web-1` |
| `moin app history v7` | What deploy v7 printed. | `moin app history v7 --app shop --server web-1` |
| `moin app logs` | The last 200 lines. `--follow` keeps printing new ones. `--tail 1000` shows more. `--json` prints them as a list of time, container and line. | `moin app logs --follow --app shop --server web-1` |
| `moin app rollback` | Pick an older deploy to run again. `--to v3` names it. Without a terminal, or with `--yes`, the one before. Takes `--json`. | `moin app rollback --to v3 --app shop --server web-1` |
| `moin app restart` | Start the live deploy again, with its env and domains as they are now. | `moin app restart --app shop --server web-1` |
| `moin app stop` | Stop the app. It stays stopped after a reboot, until `moin app start`. Its data stays. | `moin app stop --app shop --server web-1` |
| `moin app start` | Start a stopped app. | `moin app start --app shop --server web-1` |
| `moin app exec -- <command>` | Run one command in the app's container. `--service db` picks another service. | `moin app exec --app shop --server web-1 -- ls` |
| `moin app sql "<query>"` | The rows of a query on the app's database. It only reads. `--limit 200` rows at most. `--db <name>` when the app has several. Takes `--json`. [Look at your data](/docs/backups#look-at-your-data) | `moin app sql "select count(*) from users" --app shop --server web-1` |
| `moin app sql --tables` | The tables of the database. | `moin app sql --tables --app shop --server web-1` |
| `moin app sql "<statement>" --write` | Change the data. moin shows the statement, asks (`--yes` in a script), takes a backup (`--no-backup` skips it), then runs it in one transaction. Undo it with `moin backup restore --app <app> --server <server> --to before-sql`. | `moin app sql "delete from sessions" --write --app shop --server web-1` |
| `moin app compose` | The compose file moin runs, without env values. Save it with `moin app compose --app shop --server web-1 > compose.yml`. Takes `--json`. [Run it elsewhere](/docs/deploy#run-it-elsewhere) | `moin app compose --app shop --server web-1` |
| `moin app update` | Update a [catalog](/docs/catalog#update-one) app to the newest images of its version, after a backup of its databases. `--version 2.15.1` picks one. | `moin app update --version 2.15.1 --app umami --server web-1` |
| `moin app rm` | Remove the app: its containers, images, env and domains. Its volumes and backups stay. It asks first (`--yes` in a script). [Remove an app](/docs/deploy#remove-an-app) | `moin app rm --app shop --server web-1` |

`moin app deploy` goes only to a server with moin. `moin server add` sets one up. `--catalog` and `--image` name the app with `--app` too. [Deploy](/docs/deploy)

A deploy only moves forward. Before it sends your folder, moin asks the server which commit runs live and checks that your folder has it. When it does not, the folder holds another app's code, an older copy or history that was rewritten. Then moin stops: run `git pull`, or deploy the right folder. In a monorepo, the folder in the repo must be the one the live deploy came from, like `apps/web`. [Deploy from a folder of a monorepo](/docs/deploy#deploy-from-a-folder-of-a-monorepo) A live catalog app or an image without a commit stops a folder deploy too. `--force` replaces the app anyway. `--yes` never does. A new app and `--catalog` have nothing to check. An app that follows a branch takes no deploy from a folder: push, or stop following first. [A deploy only moves forward](/docs/deploy#a-deploy-only-moves-forward)

## env

| Command | What it does | Example |
| --- | --- | --- |
| `moin env` | The names of the env vars of every app, never the values. `--app` and `--server` narrow it. `--json` prints JSON. | `moin env --app shop --server web-1` |
| `moin env set <NAME>` | Set one. The value is asked without showing it, or read from stdin. Never an argument. Saves without restarting; run `moin app restart` when ready. | `moin env set API_KEY --app shop --server web-1` |
| `moin env set --file <file\|->` | Set each name of a `.env` file, or of stdin with `-`. The names not in it stay. Shows the names, never a value, and asks first. In a script, add `--yes`. Saves without restarting; run `moin app restart` when ready. | `moin env set --file .env --app shop --server web-1` |
| `moin env rm <NAME>` | Remove one. It asks first (`--yes` in a script). Saves without restarting; run `moin app restart` when ready. | `moin env rm API_KEY --app shop --server web-1` |

## domain

| Command | What it does | Example |
| --- | --- | --- |
| `moin domain` | The domains of every app. `--app` and `--server` narrow it. `--json` prints JSON. | `moin domain --app shop --server web-1` |
| `moin domain add <domain>` | Add a domain, with HTTPS. `--service api` sends it to another service than the main one. Saves without restarting; run `moin app restart` when ready. | `moin domain add shop.example.com --app shop --server web-1` |
| `moin domain rm <domain>` | Remove one. It asks first (`--yes` in a script). Saves without restarting; run `moin app restart` when ready. | `moin domain rm shop.example.com --app shop --server web-1` |

## network

| Command | What it does | Example |
| --- | --- | --- |
| `moin network` | The networks of every server, each with its apps and the names they answer to there. `--server` narrows it. `--json` prints JSON. | `moin network --server web-1` |
| `moin network add <name>` | Put the app's main service on a network right away. Nothing restarts. moin makes the network with its first app and says so. Apps there reach it by its name, like `shop-db`. `--service worker` puts another service on it, as `shop-db-worker`. [Several apps on one server](/docs/deploy#several-apps-on-one-server) | `moin network add internal --app shop --server web-1` |
| `moin network rm <name>` | Take the app off right away. `--service` picks another service. The network goes with its last app: then it asks first (`--yes` in a script) and says so. | `moin network rm internal --app shop --server web-1` |

## password

| Command | What it does | Example |
| --- | --- | --- |
| `moin password` | Which apps ask visitors for a password, and the user. Never the password. `--app` and `--server` narrow it. `--json` prints JSON. | `moin password --app shop --server web-1` |
| `moin password set` | Every visitor needs a user and a password. The password is asked without showing it, or read from stdin. `--user <name>` names the user (`moin` when left out). Saves without restarting; run `moin app restart` when ready. [Password](/docs/deploy#password) | `moin password set --user admin --app shop --server web-1` |
| `moin password rm` | Everyone gets in again. It asks first (`--yes` in a script). Saves without restarting; run `moin app restart` when ready. | `moin password rm --app shop --server web-1` |

## follow

| Command | What it does | Example |
| --- | --- | --- |
| `moin follow` | What every app follows: a branch, an image or nothing, and the last problem. `--app` and `--server` narrow it. `--json` prints JSON. | `moin follow --app shop --server web-1` |
| `moin follow add --repo <url> --branch <name>` | The server deploys each new commit of the branch, read with a deploy key. Both written out: no default branch, nothing read from your folder. [Deploy from CI](/docs/deploy#deploy-from-ci) | `moin follow add --repo git@github.com:you/shop.git --branch main --app shop --server web-1` |
| `moin follow add --image <ref>` | The server deploys each new image your CI pushes under the tag, like `ghcr.io/you/shop:main`. [Deploy after your tests pass](/docs/deploy#deploy-after-your-tests-pass) | `moin follow add --image ghcr.io/you/shop:main --app shop --server web-1` |
| `moin follow rm` | Stop following and remove the deploy key from the server. It asks first (`--yes` in a script). | `moin follow rm --app shop --server web-1` |

## catalog

| Command | What it does | Example |
| --- | --- | --- |
| `moin catalog` | The open source apps of the [catalog](/docs/catalog). Deploy one with `moin app deploy --catalog <name>`. `--json` prints JSON. | `moin catalog --json` |

## backup

| Command | What it does | Example |
| --- | --- | --- |
| `moin backup` | On top, where each server's backups go: its bucket (never the secret), whether that is locked, moin cloud and whether your backup key is confirmed. Then the backups of every app, in your bucket and in moin cloud, each app's schedule, the last 10 restore checks and which backup each proved. `--app` and `--server` narrow it. `--json` prints JSON. It changes no setting. It only checks the bucket's lock again. | `moin backup --app shop --server web-1` |
| `moin backup --from <server>` | The backups another server made, like one that is gone. | `moin backup --from old-web --app shop --server web-1` |
| `moin backup add` | A backup now. Takes `--json`. | `moin backup add --app shop --server web-1` |
| `moin backup restore` | Go back to a backup with `--to <backup>`: a backup from `moin backup`, a UTC time like `2026-11-27T14:07`, `undo-…` or `before-sql`. From the bucket or moin cloud. It asks first (`--yes` in a script) and keeps the data from before as an undo. Without `--to` it lists the newest backups and stops. `--db <name>` picks one database. Takes `--json`. | `moin backup restore --to 2026-11-27T14:07 --app shop --server web-1` |
| `moin backup restore --from <server>` | Restore a backup another server made. It needs your backup key: `--key-file key.txt`, `--key-file -` for stdin, or else it is asked. | `moin backup restore --from old-web --to 2026-11-27T14:07 --key-file key.txt --app shop --server web-1` |
| `moin backup download` | One backup as a file on your computer, opened with your backup key. `--backup <backup>` names it. `--out file` picks where (`--out -` for stdout). `--key-file` reads the key from a file. `--db <name>` picks one database. Without `--backup` it lists the newest backups and stops. [Download a backup](/docs/backups#download-a-backup) | `moin backup download --backup 2026-11-27T14:07 --out shop.db --app shop --server web-1` |
| `moin backup set --every <1h> --keep <7d>` | How often the app is backed up and how long each backup stays. Give one or both. Each app has its own: every hour, kept 7 days, until you set it. [How often](/docs/backups#how-often) | `moin backup set --every 1h --keep 30d --app shop --server web-1` |
| `moin backup set --bucket <name>` | Set the server's bucket. moin asks for what you left out and the secret key. Then it shows your backup key once, on a terminal. | `moin backup set --bucket my-backups --server web-1` |
| `moin backup set --new-key` | A new backup key of yours, shown once, only on a terminal. It asks first when the server has one (`--yes` in a script). | `moin backup set --new-key --server web-1` |
| `moin backup set --public-key <age1pq1…>` | A backup key you have, like the one of your other server. | `moin backup set --public-key age1pq1… --server web-1` |
| `moin backup confirm` | Paste your backup key, or give it with `--key-file`. moin opens a fresh backup with it, on your computer. | `moin backup confirm --server web-1` |

An app with several databases: `--db <name>` names one.

`moin backup set` changes one thing at a time: an app's schedule, the bucket or the backup key. Only `--public-key` may come with `--bucket`.

In a script, `moin backup set --bucket` takes `--endpoint` and `--access-key` too, and reads the secret key from stdin. `--region` and `--path` are optional. A script never sees a new backup key: give the server one you have with `--public-key`, in the same call, then confirm it with `moin backup confirm --key-file`. [Backups](/docs/backups#the-bucket)

## key

| Command | What it does | Example |
| --- | --- | --- |
| `moin key` | The SSH keys that may log in as root on each server, by name: your team. `--server` narrows it to one. `--json` prints JSON. | `moin key --server web-1` |
| `moin key add <file.pub>` | Let one more key in. `--name` is who it is for, one key per name. A key that is there already stops. | `moin key add anna.pub --name anna --server web-1` |
| `moin key rm <key>` | Take a key out by its name or its fingerprint. It asks first (`--yes` in a script). Then it lists what to change. [The team](/docs/security#the-team) | `moin key rm anna --server web-1` |

## registry

| Command | What it does | Example |
| --- | --- | --- |
| `moin registry` | The registries each server is logged in to, for private images. Never a token. `--server` narrows it to one. `--json` prints JSON. | `moin registry --server web-1` |
| `moin registry add <registry> <user>` | Log the server in. The token is asked or read from stdin. | `moin registry add ghcr.io you --server web-1` |
| `moin registry rm <registry>` | Log the server out. It asks first (`--yes` in a script). | `moin registry rm ghcr.io --server web-1` |

## alert

| Command | What it does | Example |
| --- | --- | --- |
| `moin alert` | Where each server sends its alerts, numbered. `--server` narrows it to one. `--json` prints JSON. | `moin alert --server web-1` |
| `moin alert add telegram` | Alerts to Telegram. Takes `--token` and `--chat-id`. On a terminal it asks for the token, then finds the chat from the next message to your bot. | `moin alert add telegram --token <bot-token> --chat-id <id> --server web-1` |
| `moin alert add slack` | Alerts to Slack. `discord` takes `--url` too. | `moin alert add slack --url https://hooks.slack.com/… --server web-1` |
| `moin alert add webhook` | Alerts as JSON to your own `--url`, signed. Prints the signing secret once. [Webhooks](/docs/cloud#webhooks) | `moin alert add webhook --url https://example.com/hook --server web-1` |
| `moin alert add email` | Alerts by email through your `--smtp` server (`host:port`, STARTTLS, or TLS on port 465). Takes `--to` and `--user`. The password is asked or read from stdin. `--from` when the user is not an address. | `moin alert add email --to you@example.com --smtp smtp.example.com:587 --user you@example.com --server web-1` |
| `moin alert rm <number>` | Remove one by its number in `moin alert`. It asks first (`--yes` in a script). | `moin alert rm 1 --server web-1` |

`moin alert add` sends a test alert first, and keeps it only when that went out. [Security](/docs/security#the-team)

## cloud

| Command | What it does | Example |
| --- | --- | --- |
| `moin cloud` | Which servers report to moin cloud. Also your plan, the trial days left and the billing link. `--json` prints JSON. | `moin cloud --json` |
| `moin cloud billing` | Open Stripe checkout or billing portal in the browser. `--no-open` prints the URL without opening a browser. `--json` prints JSON. | `moin cloud billing --no-open` |
| `moin cloud connect` | The server reports to moin cloud. The first time, the browser signs this computer in. | `moin cloud connect --server web-1` |
| `moin cloud disconnect` | The server stops reporting to moin cloud, also when it is already removed from this computer. It asks first (`--yes` in a script). | `moin cloud disconnect --server web-1` |
| `moin cloud logout` | Sign this computer out of moin cloud. The servers keep reporting. [Sessions](/docs/cloud#sessions) | `moin cloud logout` |

[moin cloud](/docs/cloud)

## daemon

| Command | What it does | Example |
| --- | --- | --- |
| `moin daemon unlock` | Typed on the server, in your provider's web console: open port 22 again. | `moin daemon unlock` |
| `moin daemon uninstall` | On the server: remove moin. The apps keep running. It asks first (`--yes` in a script). | `moin daemon uninstall` |
| `moin daemon uninstall --apps` | On the server: remove moin and every app, with its data. | `moin daemon uninstall --apps` |

### Remove moin from a server

Log in to the server and run it there as root:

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
- Without `--apps`, public port 22 opens again and the firewall goes: `moin daemon unlock` goes with moin, so nothing may stay closed behind it. The config forgets what was closed. It keeps the tunnel, which still carries the web. So a moin installed again keeps the web in the tunnel too.
- With `--apps`: every app goes too, with its data, its images, its networks (it names each), the proxy, the tunnel and the firewall. So do `/etc/moin/config.yml` and the server's backup key. Your own backup key still opens the backups in the bucket. This can't be undone. The firewall goes first. When it can't, nothing else goes and `moin daemon unlock` stays.
- Docker stays either way.
- In a script, add `--yes`.

Then, on your computer: `moin cloud disconnect --server my-server`, or moin cloud says the server went silent. And `moin server rm --server my-server`.

## moin itself

| Command | What it does | Example |
| --- | --- | --- |
| `moin web` | Open the local web UI on `127.0.0.1`. `--no-open` prints the URL without opening a browser. | `moin web --no-open` |
| `moin update` | Update the CLI on your computer to the newest release, then put it on every server, one after the other. A server it cannot reach or update, it skips. At the end it names each one with why, and `moin server update --server <server>` for it. When it cannot write the CLI, run `sudo moin update`, then `moin update` for your servers. | `moin update` |
| `moin version` | The version. `--json` prints it as JSON. | `moin version --json` |
| `moin help` | Every command. `--json` prints them as a list, with their flags, for scripts and AI agents. | `moin help --json` |

## Asking first

A command that deletes or replaces something asks first, like a restore, `moin app sql --write`, `moin key rm`, `moin registry rm` or `moin domain rm`. On a terminal you answer `y`. In a script it needs `--yes`, or it stops.

## For scripts: --json

Every command that reads takes `--json`, and prints JSON instead of a table:

```bash
moin --json
moin backup --app my-app --server my-server --json
```

A list is always a list, also with one entry. `moin backup --json` has `servers`, one entry per server it shows with where its backups go and your backup key, and `apps`, one entry per app with its server, schedule and databases. `moin domain --json`, `moin env --json` and `moin app history --json` have one per app too, each with its server and app. `moin network --json`, `moin key --json`, `moin registry --json` and `moin alert --json` have one per server.

`moin app deploy`, `moin app rollback`, `moin backup add` and `moin backup restore` take it too. Then the log goes to stderr and stdout holds only the JSON.

`moin app logs --json` prints the lines there are. It takes no `--follow`.

A command that fails exits with a code other than 0 and says why. `moin app exec` exits with the code of the command it ran. When the server runs another moin version, it says so instead.

## New versions

Once an hour at most, the CLI asks GitHub for the newest release. When one is out, it says so after the command: `moin v1.2.4 is out, you run v1.2.3.` It never updates by itself. [Updates](/docs/security#updates)

A server that runs an older moin than the newest release is outdated. `moin`, `moin server`, the terminal UI and `moin cloud` say so, with `moin update`. That updates your CLI, then puts its version on every server.

Your CLI and your servers run one version. A server with another one refuses every command but the update, and the CLI says: run `moin update`.

What it asks, exactly:

- One request to `github.com/axadrn/moin/releases/latest`. GitHub answers with the newest version.
- The CLI asks only for commands you run in a terminal. The daemon never asks.
- It runs next to the command. When the command is done, moin waits a second at most, then drops a slow answer.
- moin cloud never asks GitHub: it knows the newest from its changelog.
- moin sends nothing about you. GitHub sees what every web request shows, like your IP address. moin never sees it.

Turn it off:

```bash
export MOIN_NO_UPDATE_CHECK=1
```

Hear about releases another way: the [changelog](/changelog) has an RSS feed, or on GitHub, Watch, then Custom, then Releases.

## AI agents

There is no MCP server, and none is needed. AI coding agents like Claude Code, Codex and Cursor use the CLI like you do.

- They read with `--json`.
- `moin help --json` lists every command with its flags.
- Anything that deletes needs `--yes`, so it shows in the agent's transcript.
- They run with your SSH key, so they can do what you can. Give an agent what you would give a colleague. [Teams & Agents](/docs/teams#agents)

Put this in your project's `AGENTS.md` or `CLAUDE.md`:

```markdown
Deploy with `moin app deploy --app my-app --server my-server`. Check with `moin --json`.
```

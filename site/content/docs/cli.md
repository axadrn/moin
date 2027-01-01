---
title: "CLI"
nav: "CLI Reference"
description: "Every moin command in one pattern: moin <thing> <action>. Declarative app config with moin init and moin.yml. Terminal UI, local web UI, and --json for scripts and AI agents."
group: "Docs"
order: 10
---

`moin` is one Go binary: CLI, 5-tab TUI, and local `moin web` UI on your computer, plus the deploy and backup daemon on your Linux server. Run `moin help` or add `--help` (`-h`) to any command.

See the exact Linux, SSH, Docker, Traefik, and nftables commands behind every action in [What moin runs](/docs/what-moin-runs).

## One pattern

1. **Every resource command is `moin <thing> <action>`.** Things are singular: `server`, `app`, `env`, `domain`, `network`, `password`, `follow`, `catalog`, `backup`, `key`, `registry`, `git`, `alert`, `cloud`, `daemon`. Top-level commands are `moin`, `moin init`, `moin stats`, `moin history`, `moin web`, `moin update`, `moin version`, and `moin help`.
2. **The thing alone lists.** `moin env` lists env var names; `moin env set` changes them. Domains, networks, backups, and `follow` live in `moin.yml`, so `moin domain`, `moin network`, and `moin follow` are read-only views of live server state.
3. **Then the target value** (like `API_KEY` or `ghcr.io`) and flags (`--app`, `--server`, optional long flags). Flags may come before or after the value.
4. **`moin init` and `moin app deploy` work with your folder and need no flags.** All other app commands name `--app` and `--server`, and server commands name `--server`. List commands show everything when flags are omitted and narrow with `--server` (and `--app`).
5. **Servers live in `~/.config/moin/servers`**, mapping each server name to its SSH target and optional Tailscale address. Unknown names or empty `--app`/`--server` values stop immediately.

### Names

Servers, apps, SSH keys, and networks use lowercase letters, digits, and dashes, 1 to 63 characters, starting and ending with a letter or digit.

### When you leave out `--server` or `--app`

In a terminal, moin opens a picker one question at a time (type to filter, `↑↓` move, `enter` pick, `esc` stop) and prints the full command at the end with placeholders so secrets never appear. Even with one choice, moin still asks.

If `moin.yml` is missing when you run `moin app deploy` in a terminal, moin offers to run `moin init` first. Missing required values are prompted the same way (secrets are hidden); optional flags are never asked. Destructive actions still ask `y/N` unless `--yes` is passed.

Without a terminal (scripts, pipes, or `CI=1`), moin never prompts: it stops and prints the exact command to run with the choices available.

## moin

| Command | What it does | Example |
| --- | --- | --- |
| `moin` | Open the 5-tab terminal UI, or print a table of every server, app, and `!` warning (`--json`). | `moin --json` |
| `moin init` | Ask for everything and write `moin.yml`, or edit it. [Every field](/docs/deploy#every-field) | `moin init` |
| `moin init --file <name>` | Add an environment, like staging. [Environments](/docs/deploy#environments) | `moin init --file moin.staging.yml` |
| `moin init --catalog <name>` | Write `moin.yml` and `compose.yml` for a [catalog app](/docs/catalog) in a folder named after it (`--dir <folder>` picks another, `--force` overwrites). | `moin init --catalog umami` |
| `moin stats` | Live CPU, load, memory, and disk, updating every second without clearing the screen (`--app`, `--server`; `--json` = one snapshot). | `moin stats --server web-1` |
| `moin history` | See who changed what on your servers (`--limit <n>`, default 50, max 500; `--app`, `--server`, `--json`). | `moin history --limit 20 --server web-1` |
| `moin web` | Open the local `127.0.0.1` web UI (`--no-open` prints the one-time URL without opening a browser). | `moin web --no-open` |
| `moin update` | Update the CLI, then update every server one by one (run `sudo moin update` if the binary isn't writable). | `moin update` |
| `moin version` | Show version (`--json`). | `moin version --json` |
| `moin help` | List every command and its flags (`--json`). | `moin help --json` |

- `moin init --yes` asks nothing and takes what it finds in the folder, plus these flags:

```bash
moin init --app shop --server web-1 --build compose --build-file compose.yml \
  --domain shop.example.com,www.shop.example.com --backups hourly --keep 30d --files yes \
  --repo git@github.com:you/shop.git --branch main --yes
moin init --server web-1 --build railpack --volume /app/data --yes
moin init --server web-1 --build image --image 'ghcr.io/you/shop:${MOIN_TAG}' --tag 'v*' --yes
```

- `--repo` is `origin` when you leave it out. Without `--branch` or `--tag`, moin writes `follow: off`.
- Under the `moin` table, `!` lines flag what needs you (crashed apps, missing backups, unproven daily checks, unconfirmed keys, open port 22, published ports, expiring certs or Tailscale keys, unconnected servers) with the exact command to fix each.
- In a terminal, the CLI checks GitHub Releases at most once an hour and prints a notice when a newer version is out (`MOIN_NO_UPDATE_CHECK=1` turns it off). CLI and servers always run one version. See [Updates](/docs/security#updates).

### The terminal UI

Run `moin` in a terminal to open the 5-tab TUI (`Apps`, `Servers`, `Backups`, `Catalog`, `Cloud`), refreshed every 5 seconds. Every action runs the real `moin` CLI in the background, previews mutating commands before running, turns prompts and secrets into inline dialogs, and supports mouse clicks and scroll. **Settings** of an app shows what its `moin.yml` says. **Deploy** and **Set up an app here** use the folder where you started moin.

| Key | Where | What it does |
| --- | --- | --- |
| `ctrl+k` | everywhere | Search & run any command (including optional flags) |
| `D` | everywhere | Open the docs section for the current view |
| `?` | everywhere | Show keys for this view |
| `q` / `ctrl+c` | everywhere | Quit (in command output, `q` goes back; in a running change, `ctrl+c` stops watching) |
| `w` | background change | Return to a running change or its waiting prompt |
| `1`–`5` / `tab` / `shift+tab` | tabs | Switch tab: Apps, Servers, Backups, Catalog, Cloud |
| `←` `→` / `h` `l` / `[` `]` | Apps, Servers | Switch detail sub-tab |
| `↑` `↓` / `k` `j` | list or output | Move or scroll (`pgup`/`pgdown` scroll the detail pane and run output) |
| `/` | list or output | Filter list or search output (`n` next match, `esc` clear) |
| `enter` | list | Open detail actions (`enter` runs, `esc` returns) |
| `r` / `b` / `d` / `n` / `o` | an app | Restart, rollback, domains, networks, open in browser |
| `c` / `R` / `C` | an app | Backup now, restore backup, view Compose export |
| `esc` / `backspace` / `←` | output | Go back (reads stop; running changes keep going) |

### The local web UI

`moin web` opens the matching 5-tab UI on `127.0.0.1` (random free port, one-time URL token, `cmd+k`/`ctrl+k` command palette, live CLI preview, streaming console). **Settings** of an app shows what its `moin.yml` says. **Deploy** and **Set up app** use the folder where you started it. Simple actions ask for a Confirm click; risky actions ask you to type the name first. Stop with `ctrl+c` or **Quit** and it disappears. See [The local web UI](/docs/security#the-local-web-ui).

## app

| Command | What it does | Example |
| --- | --- | --- |
| `moin app` | List apps, deploy, state, and address (`--app`, `--server`, `--json`). | `moin app --server web-1` |
| `moin app deploy` | Deploy the last commit. With more than one app in the folder, it asks which. An app with `follow` deploys the newest commit of its branch or tag. | `moin app deploy` |
| `moin app deploy --all` | Deploy every app in this folder and the folders below. | `moin app deploy --all` |
| `moin app deploy --file <path>` | Deploy one file, like `moin.staging.yml` or `apps/web/moin.yml`. | `moin app deploy --file moin.staging.yml` |
| `moin app deploy --app <app>` | Deploy the app with this name (`--server` for one server). | `moin app deploy --app shop` |
| `moin app deploy --no-backup` | Deploy without a database backup before it. | `moin app deploy --no-backup` |
| `moin app deploy --force` | Deploy even when this folder does not have the commit that runs live. [How a deploy works](/docs/apps#how-a-deploy-works) | `moin app deploy --force` |
| `moin app history` | List deploys (`--app`, `--server`, `--json`). [Every deploy](/docs/apps#every-deploy) | `moin app history --app shop --server web-1` |
| `moin app history v7` | Print deploy `v7`'s saved log. | `moin app history v7 --app shop --server web-1` |
| `moin app logs` | Print last 200 lines (`--follow`, `--tail 1000`, max 10,000, `--json` without `--follow`). | `moin app logs --follow --app shop --server web-1` |
| `moin app rollback` | Run an older deploy (`--to v3`, `--yes`, `--json`). | `moin app rollback --to v3 --app shop --server web-1` |
| `moin app restart` | Restart the live deploy with current env and password. | `moin app restart --app shop --server web-1` |
| `moin app stop` | Stop the app (stays stopped after reboot; data stays). | `moin app stop --app shop --server web-1` |
| `moin app start` | Start a stopped app. | `moin app start --app shop --server web-1` |
| `moin app exec -- <command>` | Run a command in the app container (`--service db` picks another service, such as `psql` or `sqlite3`). | `moin app exec --app shop --server web-1 -- ls` |
| `moin app compose` | Print standalone Docker Compose file without secret values (`--json`). [Stop, remove, or export](/docs/apps#stop-remove-or-export) | `moin app compose --app shop --server web-1` |
| `moin app rm` | Remove containers, images, env, and domains; keeps the app's own volumes and backups (`--yes`). [Stop, remove, or export](/docs/apps#stop-remove-or-export) | `moin app rm --app shop --server web-1` |

`moin.yml` and its `dockerfile:` or `compose:` file must be committed. `moin app deploy --json` prints one object, and a list for more than one app.

### env

| Command | What it does | Example |
| --- | --- | --- |
| `moin env` | List env var names, never values (`--app`, `--server`, `--json`). | `moin env --app shop --server web-1` |
| `moin env set <NAME>` | Set one value (hidden prompt or stdin; never an arg). Apply with `moin app restart`. | `moin env set API_KEY --app shop --server web-1` |
| `moin env set --file <file\|->` | Set names from a `.env` file, piped stdin (`-`), or pasted `.env` lines in a terminal, TUI (`Bulk .env`), or `moin web` (`Single` / `Bulk .env`); previews names only and asks first (`--yes`). Apply with `moin app restart`. | `moin env set --file .env --app shop --server web-1` |
| `moin env rm <NAME>` | Remove one name (`--yes`). Apply with `moin app restart`. | `moin env rm API_KEY --app shop --server web-1` |

### domain

| Command | What it does | Example |
| --- | --- | --- |
| `moin domain` | List custom domains and service routes (`--app`, `--server`, `--json`). Read-only: edit `domains:` or `service_domains:` in `moin.yml` and run `moin app deploy`. | `moin domain --app shop --server web-1` |

### network

| Command | What it does | Example |
| --- | --- | --- |
| `moin network` | List per-server private Docker networks and connected apps (`--server`, `--json`). Read-only: edit `networks:` in `moin.yml` and run `moin app deploy`. | `moin network --server web-1` |

### password

| Command | What it does | Example |
| --- | --- | --- |
| `moin password` | List basic-auth users, never passwords (`--app`, `--server`, `--json`). | `moin password --app shop --server web-1` |
| `moin password set` | Enable HTTP basic auth (`--user <name>`, default `moin`; hidden prompt or stdin). Apply with `moin app restart`. [Password](/docs/apps#password) | `moin password set --user admin --app shop --server web-1` |
| `moin password rm` | Remove basic auth (`--yes`). Apply with `moin app restart`. | `moin password rm --app shop --server web-1` |

### follow

| Command | What it does | Example |
| --- | --- | --- |
| `moin follow` | List the git branch or tag each app follows, and what it waits for (`--app`, `--server`, `--json`). Read-only: edit `follow` in `moin.yml` and run `moin app deploy`. | `moin follow --app shop --server web-1` |

### catalog

| Command | What it does | Example |
| --- | --- | --- |
| `moin catalog` | List the 51 ready apps with their category ([Catalog](/docs/catalog); `--json`). Scaffold one with `moin init --catalog <name>`. | `moin catalog --json` |

## server

| Command | What it does | Example |
| --- | --- | --- |
| `moin server` | List servers, moin version, and moin cloud status (`--json`). | `moin server --json` |
| `moin server add <user@host>` | Add a Linux server over SSH and install Docker and moin (`--name`, `--yes`). | `moin server add root@203.0.113.7 --name web-1` |
| `moin server rm` | Forget a server locally without changing it (stops if apps exist or unreachable; `--yes`). | `moin server rm --server web-1` |
| `moin server rm --force` | Forget a server even if apps remain or it is unreachable. | `moin server rm --server web-1 --force` |
| `moin server secure` | Close public SSH behind Tailscale, add nftables firewall, optional Cloudflare Tunnel. [Security](/docs/security) | `moin server secure --server web-1` |
| `moin server secure --tunnel off` | Disable Cloudflare Tunnel and reopen ports 80 and 443. | `moin server secure --tunnel off --server web-1` |
| `moin server update` | Update only this server to this CLI's version. | `moin server update --server web-1` |

- `moin server add` accepts `user@host`, an IP, a Tailscale name, or a `~/.ssh/config` host, and starts with no Traefik proxy until your first deploy ([Cloudflare Tunnel and the firewall](/docs/security#cloudflare-tunnel-and-the-firewall)).

### key

| Command | What it does | Example |
| --- | --- | --- |
| `moin key` | List authorized root SSH keys (`--server`, `--json`). | `moin key --server web-1` |
| `moin key add <file.pub>` | Add a plain public key with `--name`. | `moin key add anna.pub --name anna --server web-1` |
| `moin key rm <key>` | Remove a key by name or fingerprint (`--yes`; refuses to remove the last key). [The team](/docs/security#the-team) | `moin key rm anna --server web-1` |

### registry

| Command | What it does | Example |
| --- | --- | --- |
| `moin registry` | List logged-in private registries, never tokens (`--server`, `--json`). | `moin registry --server web-1` |
| `moin registry add <registry> <user>` | Log the server in (token prompted hidden or read from stdin). | `moin registry add ghcr.io you --server web-1` |
| `moin registry rm <registry>` | Log the server out (`--yes`). | `moin registry rm ghcr.io --server web-1` |

### daemon

Run directly on the server as root:

| Command | What it does | Example |
| --- | --- | --- |
| `moin daemon unlock` | Open public port 22 again from your provider's web console. | `moin daemon unlock` |
| `moin daemon uninstall` | Remove moin while keeping apps, data, Traefik, and tunnel running (reopens port 22, removes firewall; `--yes`). | `moin daemon uninstall` |
| `moin daemon uninstall --apps` | Remove moin plus every app, volume, image, network, Traefik, tunnel, firewall, and `/etc/moin` (Docker stays; `--yes`). | `moin daemon uninstall --apps` |

After uninstalling on the server, run `moin cloud disconnect --server my-server` and `moin server rm --server my-server` on your computer.

## backup

| Command | What it does | Example |
| --- | --- | --- |
| `moin backup` | Show S3 and moin cloud destinations, lock check, backups, schedule, and last 10 restore checks (`--app`, `--server`, `--json`). | `moin backup --app shop --server web-1` |
| `moin backup --from <server>` | List backups created by another (or lost) server. | `moin backup --from old-web --app shop --server web-1` |
| `moin backup add` | Take a backup now (`--json`). | `moin backup add --app shop --server web-1` |
| `moin backup restore` | Restore `--to <backup>` (ID, UTC time, or `undo-…`), saving an undo copy (`--db`, `--yes`, `--json`). | `moin backup restore --to 2026-11-27T14:07 --app shop --server web-1` |
| `moin backup restore --from <server>` | Restore another server's backup using your key (`--key-file`). | `moin backup restore --from old-web --to 2026-11-27T14:07 --key-file key.txt --app shop --server web-1` |
| `moin backup download` | Stream and decrypt a backup on your computer (`--backup`, `--out`, `--key-file`, `--db`). [Download a backup](/docs/backups#download-a-backup) | `moin backup download --backup 20261127T140700Z-118204 --out shop.db --app shop --server web-1` |
| `moin backup set --bucket <name>` | Configure the server's S3 bucket (and show a new backup key once if none exists). | `moin backup set --bucket my-backups --server web-1` |
| `moin backup set --new-key` | Generate a new post-quantum backup key for the server (`--yes` when replacing). | `moin backup set --new-key --server web-1` |
| `moin backup set --public-key <age1pq1…>` | Reuse an existing backup key from another server. | `moin backup set --public-key age1pq1… --server web-1` |
| `moin backup confirm` | Verify your backup key by decrypting a fresh backup (`--key-file`). | `moin backup confirm --server web-1` |

- `moin backup set` configures server-level storage and keys one setting at a time (only `--public-key` may pair with `--bucket`). In scripts, `--bucket` takes `--endpoint` and `--access-key` (optional `--region`, `--path`), reads the secret key from stdin, and requires `--public-key`. See [S3 bucket](/docs/backups#s3-bucket).
- Per-app backup schedules (`backups:`), retention (`keep:`), and opt-in app file backups (`files: true`) live in `moin.yml` and apply on `moin app deploy`.
- Use `--db <name>` for multi-database apps (`--db files` for app files), `--out -` for stdout, and `--key-file -` for stdin.

## cloud

| Command | What it does | Example |
| --- | --- | --- |
| `moin cloud` | Connected servers, 30d uptime, plan, trial days (`--json` includes 24h/7d/30d/90d). | `moin cloud --json` |
| `moin cloud billing` | Open Stripe Checkout or Billing Portal (`--no-open`, `--json`). | `moin cloud billing --no-open` |
| `moin cloud connect` | Connect a server to [moin cloud](/docs/cloud). | `moin cloud connect --server web-1` |
| `moin cloud disconnect` | Stop reporting (`--yes`). | `moin cloud disconnect --server web-1` |
| `moin cloud logout` | Sign this computer out (servers keep reporting). [Sessions](/docs/cloud#sessions) | `moin cloud logout` |

### git

| Command | What it does | Example |
| --- | --- | --- |
| `moin git` | List git hosts each server has a read-only token for (`--server`, `--json`). | `moin git --server web-1` |
| `moin git add <host>` | Save a read-only token for a git host on a server (token is asked or read from stdin; write `username:token` for another username than `x-access-token`). Public repos need none. | `moin git add github.com --server web-1` |
| `moin git rm <host>` | Remove a git host token from a server (`--yes`). | `moin git rm github.com --server web-1 --yes` |

### alert

| Command | What it does | Example |
| --- | --- | --- |
| `moin alert` | List alert channels, numbered (`--server`, `--json`). | `moin alert --server web-1` |
| `moin alert add telegram` | Add Telegram (asks hidden bot token and finds chat; `--token`, `--chat-id` in scripts). | `moin alert add telegram --server web-1` |
| `moin alert add slack` | Add Slack or `discord` (`--url`). | `moin alert add slack --url https://hooks.slack.com/… --server web-1` |
| `moin alert add webhook` | Add a signed JSON webhook (`--url`; prints secret once). [Webhooks](/docs/cloud#webhooks) | `moin alert add webhook --url https://example.com/hook --server web-1` |
| `moin alert add email` | Add SMTP alerts (`--to`, `--smtp`, `--user`, optional `--from`; password hidden or stdin). | `moin alert add email --to you@example.com --smtp smtp.example.com:587 --user you@example.com --server web-1` |
| `moin alert rm <number>` | Remove a channel by number (`--yes`). | `moin alert rm 1 --server web-1` |

`moin alert add` sends a test alert first and saves only if delivery succeeds.

## Scripts

Every reading command except `moin backup download` takes `--json` (lists always serialize as JSON arrays). Write commands `moin init`, `moin app deploy`, `moin app rollback`, `moin backup add`, `moin backup restore`, and `moin cloud billing` also accept `--json`, sending logs to stderr and JSON to stdout.

Failed commands exit non-zero with a clear reason (`moin app exec` passes through the container exit code).

AI coding agents drive the CLI directly with `--json`, `--yes`, `CI=1`, and `moin help --json` (no MCP server needed). See [Agents](/docs/teams#agents).

### Asking first

Commands that delete, disconnect, overwrite, or set up a server (`rm`, `moin app rollback`, `moin backup restore`, `moin backup set --new-key`, `moin cloud disconnect`, `moin daemon uninstall`, `moin env set --file`, `moin server add`) ask `y/N` in a terminal. In scripts and agents, pass `--yes` or the command stops.

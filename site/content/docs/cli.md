---
title: "CLI"
nav: "CLI Reference"
description: "Every moin command in one pattern: moin <thing> <action>. The terminal UI. Every app command names --app and --server. --json on every reading command for scripts and AI agents."
group: "Docs"
order: 9
---

`moin` is one program: CLI, 5-tab TUI, and `moin web` on your computer, and the deploy/backup daemon on your server. Run `moin help` or add `--help` (`-h`) to any command.

See what each command runs natively on the server in [What moin runs](/docs/what-moin-runs).

## One pattern

1. **Every command is `moin <thing> <action>`.** Things are singular: `server`, `app`, `env`, `domain`, `network`, `password`, `follow`, `preview`, `catalog`, `backup`, `key`, `registry`, `alert`, `cloud`, `daemon`.
2. **The thing alone lists.** `moin domain` lists domains; `moin domain add` changes them.
3. **Then the target value** (like `my-app.example.com`) and flags (`--app`, `--server`, optional long flags). Flags may come before or after the value.
4. **Every app command names `--app` and `--server`.** Server commands name `--server`. moin never guesses from your folder. List commands show everything when flags are omitted, and narrow with `--server` (and `--app`).
5. **Servers live in `~/.config/moin/servers`**, mapping each server name to its SSH target and optional tailnet address. Unknown names or empty `--app`/`--server` values stop immediately.

### Names

Servers, apps, SSH keys, and networks use lowercase letters, digits, and dashes, 1 to 63 characters, starting and ending with a letter or digit.

### When you leave out `--server` or `--app`

In a terminal, moin opens a picker one question at a time (type to filter, `↑↓` move, `enter` pick, `esc` stop) and prints the full command at the end with placeholders like `<domain>` so secrets never appear. Even with one choice, moin still asks.

`moin app deploy` adds `+ New app` at the top with your folder name pre-filled. Missing required values are prompted the same way (secrets are hidden); optional flags are never asked. Destructive actions still ask `y/N` unless `--yes` is passed.

Without a terminal (scripts, pipes, or `CI=1`), moin never prompts: it stops and prints the exact command to run with the choices available.

## moin

| Command | What it does | Example |
| --- | --- | --- |
| `moin` | Open the 5-tab terminal UI, or print a table of every server, app, and `!` warning (`--json`). | `moin --json` |
| `moin top` | Live CPU, load, memory, and disk (`--watch` every 2s, `--app`, `--server`, `--json` snapshot without `--watch`). | `moin top --watch --server web-1` |
| `moin history` | See who changed what on your servers (`--limit <n>`, default 50, max 500; `--app`, `--server`, `--json`). | `moin history --limit 20 --server web-1` |
| `moin web` | Open the local `127.0.0.1` web UI (`--no-open` prints the one-time URL without opening a browser). | `moin web --no-open` |
| `moin update` | Update the CLI, then update every server one by one (run `sudo moin update` if the binary isn't writable). | `moin update` |
| `moin version` | Show version (`--json`). | `moin version --json` |
| `moin help` | List every command and its flags (`--json`). | `moin help --json` |

Under the `moin` table, `!` lines flag what needs you (crashed apps, missing backups, unproven daily checks, unconfirmed keys, open port 22, published ports, expiring certs or Tailscale keys, unconnected servers) with the exact command to fix each.

In a terminal, the CLI checks GitHub Releases at most once an hour and prints a notice when a newer version is out (`MOIN_NO_UPDATE_CHECK=1` turns it off). CLI and servers always run one version. See [Updates](/docs/security#updates).

### The terminal UI

Run `moin` in a terminal to open the 5-tab TUI (`Apps`, `Servers`, `Backups`, `Catalog`, `Cloud`), refreshed every 5 seconds. Every action runs the real `moin` CLI in the background, previews mutating commands before running, turns prompts and secrets into inline dialogs, and supports mouse clicks and scroll.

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

`moin web` opens the matching 5-tab UI on `127.0.0.1` (random free port, one-time URL token, `cmd+k`/`ctrl+k` command palette, live CLI preview, streaming console). Simple actions ask for a Confirm click; risky actions ask you to type the name first. Stop with `ctrl+c` or **Stop** and it disappears. See [The local web UI](/docs/security#the-local-web-ui).

## app

| Command | What it does | Example |
| --- | --- | --- |
| `moin app` | List apps, deploy, state, and address (`--app`, `--server`, `--json`). | `moin app --server web-1` |
| `moin app deploy` | Deploy the last commit of this folder (`--json`). | `moin app deploy --app shop --server web-1` |
| `moin app deploy --image <image>` | Run a registry image (`ghcr.io/you/shop:1.4`) or stream a local Docker image (`shop:dev`) over SSH. [Deploy an image](/docs/deploy#deploy-an-image-from-your-registry) | `moin app deploy --image ghcr.io/you/shop:1.4 --app shop --server web-1` |
| `moin app deploy --catalog <name>` | Deploy a [catalog](/docs/catalog) app (`--domain` attaches a domain before start). | `moin app deploy --catalog umami --domain stats.example.com --app umami --server web-1` |
| `moin app deploy --no-backup` | Deploy without a pre-deploy database backup. | `moin app deploy --no-backup --app shop --server web-1` |
| `moin app deploy --force` | Deploy even when local git doesn't move the app forward or replaces an existing app. [A deploy only moves forward](/docs/deploy#a-deploy-only-moves-forward) | `moin app deploy --force --app shop --server web-1` |
| `moin app history` | List deploys (`--app`, `--server`, `--json`). [Every deploy](/docs/deploy#every-deploy) | `moin app history --app shop --server web-1` |
| `moin app history v7` | Print deploy `v7`'s saved log. | `moin app history v7 --app shop --server web-1` |
| `moin app logs` | Print last 200 lines (`--follow`, `--tail 1000`, max 10,000, `--json` without `--follow`). | `moin app logs --follow --app shop --server web-1` |
| `moin app rollback` | Run an older deploy (`--to v3`, `--yes`, `--json`). | `moin app rollback --to v3 --app shop --server web-1` |
| `moin app restart` | Restart the live deploy with current env, domains, and password. | `moin app restart --app shop --server web-1` |
| `moin app stop` | Stop the app (stays stopped after reboot; data stays). | `moin app stop --app shop --server web-1` |
| `moin app start` | Start a stopped app. | `moin app start --app shop --server web-1` |
| `moin app exec -- <command>` | Run a command in the app container (`--service db` picks another service). | `moin app exec --app shop --server web-1 -- ls` |
| `moin app sql "<query>"` | Query the app database read-only (`--limit` up to 10,000, `--db <name>`, `--json`). [Look at your data](/docs/deploy#look-at-your-data) | `moin app sql "select count(*) from users" --app shop --server web-1` |
| `moin app sql --tables` | List database tables. | `moin app sql --tables --app shop --server web-1` |
| `moin app sql "<statement>" --write` | Change data in a transaction after asking (`--yes`) and backing up (`--no-backup` skips; undo with `--to before-sql`). | `moin app sql "delete from sessions" --write --app shop --server web-1` |
| `moin app compose` | Print standalone Docker Compose file without secret values (`--json`). [Stop or remove](/docs/deploy#stop-or-remove) | `moin app compose --app shop --server web-1` |
| `moin app update` | Update a [catalog](/docs/catalog#update-one) app (`--version`), backing up databases first when a bucket is set. | `moin app update --version 2.15.1 --app umami --server web-1` |
| `moin app rm` | Remove containers, images, env, domains, and any live previews (with their preview volumes); keeps the app's own volumes and backups (`--yes`). [Stop or remove](/docs/deploy#stop-or-remove) | `moin app rm --app shop --server web-1` |

Apps following a branch reject manual folder deploys until you run `moin follow rm`. See [Deploy](/docs/deploy).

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
| `moin domain` | List domains (`--app`, `--server`, `--json`). | `moin domain --app shop --server web-1` |
| `moin domain add <domain>` | Add a domain with automatic HTTPS (`--service api` for another service). Apply with `moin app restart`. | `moin domain add shop.example.com --app shop --server web-1` |
| `moin domain rm <domain>` | Remove a domain (`--yes`). Apply with `moin app restart`. | `moin domain rm shop.example.com --app shop --server web-1` |

### network

| Command | What it does | Example |
| --- | --- | --- |
| `moin network` | List per-server private networks (`--server`, `--json`). | `moin network --server web-1` |
| `moin network add <name>` | Attach an app to a network right away without restarting (`--service worker` for another service). [Several apps on one server](/docs/deploy#several-apps-on-one-server) | `moin network add internal --app shop --server web-1` |
| `moin network rm <name>` | Detach an app (`--service`); deletes network with its last app (`--yes`). | `moin network rm internal --app shop --server web-1` |

### password

| Command | What it does | Example |
| --- | --- | --- |
| `moin password` | List basic-auth users, never passwords (`--app`, `--server`, `--json`). | `moin password --app shop --server web-1` |
| `moin password set` | Enable HTTP basic auth (`--user <name>`, default `moin`; hidden prompt or stdin). Apply with `moin app restart`. [Password](/docs/deploy#password) | `moin password set --user admin --app shop --server web-1` |
| `moin password rm` | Remove basic auth (`--yes`). Apply with `moin app restart`. | `moin password rm --app shop --server web-1` |

### follow

| Command | What it does | Example |
| --- | --- | --- |
| `moin follow` | List what each app follows (`--app`, `--server`, `--json`). | `moin follow --app shop --server web-1` |
| `moin follow add --repo <url> --branch <name>` | Deploy each new commit on a branch (`--path <dir>` for a monorepo subfolder). [Deploy from CI](/docs/deploy#deploy-from-ci) | `moin follow add --repo git@github.com:you/shop.git --branch main --path apps/web --app shop --server web-1` |
| `moin follow add --image <ref>` | Deploy whenever a CI-pushed image tag changes fingerprint. [Deploy from CI](/docs/deploy#deploy-from-ci) | `moin follow add --image ghcr.io/you/shop:main --app shop --server web-1` |
| `moin follow rm` | Stop following and remove the deploy key unless previews are still enabled (`--yes`). | `moin follow rm --app shop --server web-1` |

### preview

| Command | What it does | Example |
| --- | --- | --- |
| `moin preview` | List active branch previews (`--app`, `--server`, `--json`). | `moin preview --app shop --server web-1` |
| `moin preview add --domain <preview-domain>` | Deploy up to 10 non-base branches to `*.<preview-domain>` (`--repo <url>`, `--base <branch>` defaults to followed branch or `main`). [Preview deploys](/docs/deploy#preview-deploys) | `moin preview add --domain preview.example.com --repo git@github.com:you/shop.git --base main --app shop --server web-1` |
| `moin preview rm` | Turn off previews and remove every preview app and its volumes (`--yes`). | `moin preview rm --app shop --server web-1` |

### catalog

| Command | What it does | Example |
| --- | --- | --- |
| `moin catalog` | List built-in open source apps ([Catalog](/docs/catalog); `--json`). | `moin catalog --json` |

## server

| Command | What it does | Example |
| --- | --- | --- |
| `moin server` | List servers, moin version, and moin cloud status (`--json`). | `moin server --json` |
| `moin server add <user@host>` | Add a server and install moin (`--name`, `--yes`). | `moin server add root@203.0.113.7 --name web-1` |
| `moin server create` | Create a server at your provider and install moin (`--provider`, `--name`, `--place`, `--size`, `--key`, `--yes`, `--json`). | `moin server create --provider hetzner --name web-1 --place fsn1 --size cx23` |
| `moin server rm` | Forget a server locally without changing it (stops if apps exist or unreachable; `--yes`). | `moin server rm --server web-1` |
| `moin server rm --force` | Forget a server even if apps remain or it is unreachable. | `moin server rm --server web-1 --force` |
| `moin server secure` | Close public SSH behind Tailscale, add nftables firewall, optional Cloudflare Tunnel. [Security](/docs/security) | `moin server secure --server web-1` |
| `moin server secure --tunnel off` | Disable Cloudflare Tunnel and reopen ports 80 and 443. | `moin server secure --tunnel off --server web-1` |
| `moin server update` | Update only this server to this CLI's version. | `moin server update --server web-1` |

- `moin server add` accepts `user@host`, an IP, a tailnet name, or a `~/.ssh/config` host, and starts with no proxy until your first deploy ([Cloudflare Tunnel and the firewall](/docs/security#cloudflare-tunnel-and-the-firewall)).
- `moin server create` supports `hetzner`, `digitalocean`, `vultr`, `linode`, `scaleway`, and `upcloud` (`HCLOUD_TOKEN`, `DIGITALOCEAN_ACCESS_TOKEN`, `VULTR_API_KEY`, `LINODE_TOKEN`, `SCW_SECRET_KEY`, `UPCLOUD_TOKEN`; tokens stay local and moin never deletes servers).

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
| `moin daemon uninstall` | Remove moin while keeping apps, data, proxy, and tunnel running (reopens port 22, removes firewall and deploy keys; `--yes`). | `moin daemon uninstall` |
| `moin daemon uninstall --apps` | Remove moin plus every app, volume, image, network, proxy, tunnel, firewall, and `/etc/moin` (Docker stays; `--yes`). | `moin daemon uninstall --apps` |

After uninstalling on the server, run `moin cloud disconnect --server my-server` and `moin server rm --server my-server` on your laptop.

## backup

| Command | What it does | Example |
| --- | --- | --- |
| `moin backup` | Show backup destinations, lock check, backups, schedule, and last 10 restore checks (`--app`, `--server`, `--json`). | `moin backup --app shop --server web-1` |
| `moin backup --from <server>` | List backups created by another (or lost) server. | `moin backup --from old-web --app shop --server web-1` |
| `moin backup add` | Take a backup now (`--json`). | `moin backup add --app shop --server web-1` |
| `moin backup restore` | Restore `--to <backup>` (ID, UTC time, `undo-…`, `before-sql`), saving an undo copy (`--db`, `--yes`, `--json`). | `moin backup restore --to 2026-11-27T14:07 --app shop --server web-1` |
| `moin backup restore --from <server>` | Restore another server's backup using your key (`--key-file`). | `moin backup restore --from old-web --to 2026-11-27T14:07 --key-file key.txt --app shop --server web-1` |
| `moin backup download` | Stream and decrypt a backup on your laptop (`--backup`, `--out`, `--key-file`, `--db`). [Download a backup](/docs/backups#download-a-backup) | `moin backup download --backup 20261127T140700Z-118204 --out shop.db --app shop --server web-1` |
| `moin backup set --every <1h> --keep <7d>` | Set app schedule and retention. [How often](/docs/backups#how-often) | `moin backup set --every 1h --keep 30d --app shop --server web-1` |
| `moin backup set --bucket <name>` | Configure S3 bucket (and show a new backup key once if none exists). | `moin backup set --bucket my-backups --server web-1` |
| `moin backup set --new-key` | Generate a new post-quantum backup key (`--yes` when replacing). | `moin backup set --new-key --server web-1` |
| `moin backup set --public-key <age1pq1…>` | Reuse an existing backup key from another server. | `moin backup set --public-key age1pq1… --server web-1` |
| `moin backup files <on\|off>` | Toggle encrypted backups of app files and named volumes to your bucket. [App files](/docs/backups#app-files) | `moin backup files on --app shop --server web-1` |
| `moin backup confirm` | Verify your backup key by decrypting a fresh backup (`--key-file`). | `moin backup confirm --server web-1` |

- `moin backup set` changes one setting at a time (only `--public-key` may pair with `--bucket`). In scripts, `--bucket` takes `--endpoint` and `--access-key` (optional `--region`, `--path`), reads the secret key from stdin, and requires `--public-key`. See [The bucket](/docs/backups#the-bucket).
- Use `--db <name>` for multi-database apps (`--db files` for app files), `--out -` for stdout, and `--key-file -` for stdin.

## cloud

| Command | What it does | Example |
| --- | --- | --- |
| `moin cloud` | Connected servers, 30d uptime, plan, trial days (`--json` includes 24h/7d/30d/90d). | `moin cloud --json` |
| `moin cloud billing` | Open Stripe Checkout or Billing Portal (`--no-open`, `--json`). | `moin cloud billing --no-open` |
| `moin cloud connect` | Connect a server to [moin cloud](/docs/cloud). | `moin cloud connect --server web-1` |
| `moin cloud disconnect` | Stop reporting (`--yes`). | `moin cloud disconnect --server web-1` |
| `moin cloud logout` | Sign this computer out (servers keep reporting). [Sessions](/docs/cloud#sessions) | `moin cloud logout` |
| `moin cloud status` | List public status pages (`--json`). [Public status pages](/docs/cloud#public-status-pages) | `moin cloud status --json` |
| `moin cloud status add <slug>` | Create or update `https://status.moin.run/<slug>` (`--title`, `--domains <a,b>`, `--off`, `--on`, `--json`). | `moin cloud status add my-app --title "My App" --domains app.example.com,api.example.com` |
| `moin cloud status rm <slug>` | Remove a status page (`--yes`). | `moin cloud status rm my-app` |
| `moin cloud heartbeat` | List cron heartbeats (`--json`). [Cron heartbeats](/docs/cloud#cron-heartbeats) | `moin cloud heartbeat --json` |
| `moin cloud heartbeat add <name>` | Create a heartbeat and print its ping URL once (`--every <1h>`, `--grace <5m>`, `--json`). | `moin cloud heartbeat add nightly-job --every 1d --grace 15m` |
| `moin cloud heartbeat rm <name>` | Remove a cron heartbeat (`--yes`). | `moin cloud heartbeat rm nightly-job` |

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

Every reading command except `moin backup download` takes `--json` (lists always serialize as JSON arrays). Write commands `moin app deploy`, `moin app rollback`, `moin backup add`, `moin backup restore`, `moin server create`, `moin cloud billing`, `moin cloud status add`, and `moin cloud heartbeat add` also accept `--json`, sending logs to stderr and JSON to stdout.

Failed commands exit non-zero with a clear reason (`moin app exec` passes through the container exit code).

AI coding agents drive the CLI directly with `--json`, `--yes`, `CI=1`, and `moin help --json` (no MCP server needed). See [Agents](/docs/teams#agents).

### Asking first

Commands that delete, disconnect, overwrite, or set up a server (`rm`, `moin backup restore`, `moin app sql --write`, `moin backup set --new-key`, `moin cloud disconnect`, `moin daemon uninstall`, `moin env set --file`, `moin server add`, `moin server create`) ask `y/N` in a terminal. In scripts and agents, pass `--yes` or the command stops.

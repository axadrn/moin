---
title: "What moin runs"
nav: "What moin runs"
description: "Every moin command and the exact ssh, Docker, Docker Compose, Railpack, Traefik v3.8.3, nftables, Tailscale, S3, and age operations on your computer and server."
group: "Docs"
order: 2
hidden: false
---

moin runs normal Linux tools. Every command runs in three predictable steps:

1. Your computer verifies `/usr/local/bin/moin version` on the server matches your local CLI (a mismatch exits `95`), then runs `ssh root@server-1 /usr/local/bin/moin on-server …`.
2. On the server, `moin on-server …` acquires the per-app lock and executes the operation (only SSH can invoke it).
3. Under the hood, moin runs plain `docker`, `docker compose`, `nft`, `tailscale`, `systemd`, and file updates in `/var/lib/moin` and `/etc/moin/config.yml`. The reverse proxy is pinned `traefik:v3.8.3` (`moin-traefik`) on the `moin-proxy` network with no Docker socket access.

Where a step says "Go code", moin performs the file, S3, TLS, or `age` operation directly without shelling out.

## moin

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin` | Opens the 5-tab TUI (`Apps`, `Servers`, `Backups`, `Catalog`, `Cloud`) | Computer: reads `~/.config/moin/servers`, runs `ssh root@server-1 /usr/local/bin/moin on-server apps` per server |
| `moin init` | Creates or edits `moin.yml` or `moin.<environment>.yml` (`--catalog <name>` also writes `compose.yml`) | Computer only: reads `git remote get-url origin` for `follow`, validates and writes the files; nothing remote |
| `moin stats` | Live CPU, load, memory, and disk stats (one snapshot with `--json`) | Computer: `ssh … on-server stats --stream` and reads one JSON line per sample, about once per second. Server: reads `/proc/*`, disk usage (app disk every 5 minutes), `docker stats --no-stream` |
| `moin history` | Audit log of SSH and deploy changes | Computer: `ssh … on-server history`. Server: reads `history` table in `/var/lib/moin/state.db` (Go code) |
| `moin web` | Opens local web UI on `127.0.0.1` | Computer: starts `127.0.0.1` HTTP server on a random port with a one-time URL token; spawns local `moin` CLI for actions |
| `moin help` / `version` | Lists commands / prints version | Computer only; nothing remote |
| `moin update` | Updates CLI, then every server | Computer: downloads release, verifies Ed25519 signature + SHA-256, runs `<temp> version`, replaces binary, then runs `moin server update` per server |

## app

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin app` | Lists apps and state | Server: `docker compose -p my-app ps --status running --quiet`, reads `app.json` |
| `moin app deploy` | Deploys latest committed `HEAD` and syncs `moin.yml` | Computer: finds every `moin.yml` with `git ls-files`, checks it and its `dockerfile:` or `compose:` file with `git status`, checks the branch or tag of `follow` with `git ls-remote`, streams `git archive --format=tar.gz HEAD` over `ssh`. Server: unpacks, reads `moin.yml`, builds, backs up DBs if bucket set, swaps or runs `up -d`, writes Traefik route ([Deploy steps](#deploy-steps)) |
| `moin app deploy` of an app with `follow` | Deploys the newest commit of its branch or tag now | Server: `git ls-remote` and `git clone --depth=1` over HTTPS, with the host token from `/etc/moin/config.yml` when set, then the same [deploy steps](#deploy-steps) |
| `moin app rm` | Removes app, keeps volumes and backups | Server: disconnects `moin-traefik`, `docker compose -p my-app down --rmi all --remove-orphans` (app volumes stay), deletes `deploys/`, `routes/my-app.yml`, `app.env`, prunes unused moin networks |
| `moin app logs` | Prints or follows container logs | Server: `docker compose -p my-app logs --no-color --timestamps --tail 200` (`--follow` adds `--follow`) |
| `moin app history` | Lists deploys or shows a deploy log | Server: reads `deploys/<n>/deploy.json` and `deploy.log` (Go code) |
| `moin app rollback` | Re-deploys an older build | Server: creates new deploy from `deploys/<old>/base.json` and pinned images, backs up DBs if bucket set, swaps or runs `up -d`, rewrites route |
| `moin app stop` / `start` / `restart` | Stops, starts, or restarts app | Server: `stop` sets `stopped: true` and stops containers; `start` runs `up -d --force-recreate`; `restart` swaps running single-service web apps or recreates with pending env/password changes |
| `moin app exec -- <cmd>` | Runs command inside a container | Server: `docker compose -p my-app -f … exec [-T] <service> <cmd>` |
| `moin app compose` | Exports standalone Docker Compose | Server: rewrites `deploys/<n>/compose.json` and `base.json` with relative paths and `traefik:v3.8.3` config (Go code) |

### Deploy steps

1. Waits until no other deploy runs on the server (`flock` on `/var/lib/moin/locks/_deploys.lock`), then unpacks `git archive HEAD` to `/var/lib/moin/apps/my-app/deploys/<n>/src`.
2. Reads `moin.yml` and writes `deploys/<n>/compose.json`: your `from:` `compose:` file runs as it is, else a Compose file with one service and your `volumes`. `from: railpack` runs `railpack prepare`, `dockerfile:` builds that Dockerfile, and `image:` runs `docker pull`. `docker compose config` fills in `${NAME}` from `app.env`.
3. Applies `domains`, `service_domains`, `networks` (`docker network create --label moin.network=true`), `backups`/`keep`/`files` (into `/etc/moin/config.yml`), and `follow`.
4. Runs `docker compose -p my-app -f … build` (or pulls and pins images), then backs up detected databases when the server has a bucket (`--no-backup` skips).
5. Starts `traefik:v3.8.3` if needed, runs zero-downtime swap (below) or `docker compose -p my-app -f … up -d --remove-orphans --wait --wait-timeout 120`.
6. Connects `moin-traefik` and writes `/var/lib/moin/routes/my-app.yml`, then scans services and mounted volumes for databases.

### Zero-downtime swap

For a running web app (including multi-service stacks when only the main service changes, with no host `ports`, fixed `container_name`, shared networks, or helper changes):

1. `docker compose -p my-app -f … up -d --no-recreate --no-deps --scale <main>=2 <main>`.
2. Waits for the container healthcheck or TCP readiness; on failure prints 20 log lines, runs `docker rm -f <new>`, and keeps the old container serving traffic.
3. Rewrites `/var/lib/moin/routes/my-app.yml`, probes `moin-traefik` until the new route is active, waits for active requests to drain (up to 10 seconds), then runs `docker stop <old>` and `docker rm <old>`.

### git

| Command | What it does | Under the hood |
| --- | --- | --- |
| `moin git` | Lists git hosts each server has a token for | Server: reads `git` in `/etc/moin/config.yml`; tokens never leave the server |
| `moin git add <host>` | Saves a read-only git token on a server | Computer sends the token over SSH (never in arguments); server stores it in `/etc/moin/config.yml` |
| `moin git rm <host>` | Removes a git host token | Server: deletes that entry from `/etc/moin/config.yml` |

### env, domain, network, password, follow, catalog

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin env` | Lists env var names | Server: reads keys of `apps/my-app/app.env` (Go code) |
| `moin env set` / `rm` | Sets one or many (`--file` / `--file -`) or removes env vars | Computer: reads secret value or `.env` lines over stdin (never CLI args). Server: edits `apps/my-app/app.env` and marks pending until `moin app restart` |
| `moin domain` | Lists active domains | Server: reads `apps/my-app/app.json` (Go code). Edit `domains:` / `service_domains:` in `moin.yml` and run `moin app deploy` to change |
| `moin network` | Lists private Docker networks | Server: reads `apps/*/app.json` (Go code; Docker networks labeled `moin.network=true`). Edit `networks:` in `moin.yml` and deploy to change |
| `moin password` | Lists HTTP basic-auth users | Server: reads `app.json` (Go code) |
| `moin password set` / `rm` | Sets or removes HTTP basic auth | Server: bcrypt-hashes password into `app.json` (pending until `moin app restart`, which updates `basicAuth` in `routes/my-app.yml`) |
| `moin follow` | Lists followed git branches and tags | Server: reads `app.json` (Go code). Edit `follow` in `moin.yml` and deploy to change; the daemon runs `git ls-remote` every 5 seconds, fetches a new commit with `git clone --depth=1`, and asks the registry for its image with an HTTPS `HEAD` request |
| `moin catalog` | Lists the 51 built-in apps by category | Computer: prints list embedded in the `moin` binary; nothing remote |

## Database detection

After every deploy, and periodically in `moin-daemon`, moin looks at the images in your Compose file and reads the first 100 bytes of every file in your volumes (Go code). See [How moin detects databases](/docs/backups#how-moin-detects-databases).

## server

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin server` | Lists registered servers | Computer: reads `~/.config/moin/servers`, runs `ssh … on-server apps` per server |
| `moin server add <user@host>` | Adds Linux VPS and installs moin | Computer: probes over `ssh`, updates `~/.config/moin/servers`. Server: installs Docker (`get.docker.com`) if missing, verifies and installs `/usr/local/bin/moin`, writes `name:` in `/etc/moin/config.yml`, enables `moin-daemon.service` |
| `moin server rm` | Forgets server locally | Computer: verifies over `ssh` no apps remain (skipped with `--force`), deletes entry from `~/.config/moin/servers`; server untouched |
| `moin server update` | Updates one server's binary | Computer: uploads binary over `ssh`. Server: verifies `sha256sum -c` and `moin.new version`, moves to `/usr/local/bin/moin`, restarts `moin-daemon` |
| `moin server secure` | Tailscale SSH, `nftables`, optional tunnel | Server: installs `tailscale` and `nftables` if missing, loads `inet moin` (`/etc/moin/firewall.nft` + `moin-firewall.service`) with a 2-minute `systemd-run --on-active=120 /usr/local/bin/moin daemon unlock` guard timer, optionally starts `moin-cloudflared` on `moin-proxy` |
| `moin server secure --tunnel off` | Reopens ports 80 and 443 | Server: `docker rm -f moin-cloudflared`, restarts `moin-traefik` (`traefik:v3.8.3`) on 80/443, rewrites `nft` rules |

### key, registry, daemon

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin key` / `add` / `rm` | Lists, adds, or removes SSH keys | Server: reads, appends validated plain public keys to, or removes lines from `/root/.ssh/authorized_keys` (Go code) |
| `moin registry` / `add` / `rm` | Lists, logs in, or logs out | Server: reads `/root/.docker/config.json`, or runs `docker login --password-stdin` / `docker logout` |
| `moin daemon unlock` | Reopens public SSH port 22 | Server (root): rewrites `nft` rules without Tailscale-only SSH, enables `ssh`/`sshd`, clears `ssh_on_tailscale` |
| `moin daemon uninstall` | Removes moin, keeps running apps | Server (root): stops/deletes `moin-daemon`, deletes `inet moin` firewall and `moin-firewall.service`, enables `ssh`, deletes `/usr/local/bin/moin` |
| `moin daemon uninstall --apps` | Removes moin and all apps/data | Server (root): above plus `docker compose down --volumes --rmi all`, removes `moin-traefik`, `moin-cloudflared`, networks, `/var/lib/moin`, `/etc/moin/config.yml`, `/etc/moin/backup.key` |

## backup

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin backup` | Lists backups, Object Lock status, and daily checks | Server: S3 API list + lock test (Go code). Computer: also fetches `moin cloud` backups over HTTPS when signed in |
| `moin backup add` | Takes a backup immediately | Server: `pg_dump -Fc`, `mariadb-dump`/`mysqldump` + gzip, `mongodump --archive --gzip`, ClickHouse `BACKUP ALL`, SQLite `VACUUM INTO` + gzip, or `tar` + gzip (when `files: true` in `moin.yml`); encrypts with post-quantum `age` and uploads to S3 |
| `moin backup restore` | Restores a backup with automatic undo copy | Server: saves undo copy, decrypts with `age`, runs `pg_restore` + rename, `mariadb`/`mysql`, `mongorestore`, ClickHouse `RESTORE ALL`, atomic SQLite swap, or tar extract |
| `moin backup download` | Downloads and decrypts to your computer | Server: streams encrypted backup over `ssh`. Computer: decrypts locally with your `age` key (Go code) |
| `moin backup set` | Sets S3 bucket or `age` backup key | Server: edits `bucket` or `backup_key.public` in `/etc/moin/config.yml` (key generated on your computer). Per-app `backups:`, `keep:`, and `files: true` are configured in `moin.yml` |
| `moin backup confirm` | Verifies your saved `age` backup key | Computer: streams one encrypted backup over `ssh`, decrypts locally, sets `backup_key.confirmed: true` |

## cloud

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin cloud` | Shows connected servers, 30d uptime, and plan | Computer: `ssh … on-server apps` + HTTPS `GET` to `cloud.moin.run` with `~/.config/moin/cloud.json` |
| `moin cloud billing` | Opens Stripe Checkout or Billing Portal | Computer: HTTPS `POST /api/cloud/billing`; nothing on server |
| `moin cloud connect` / `disconnect` | Starts or stops server reporting and cloud backups | Computer: registers/deletes server over HTTPS. Server: writes or removes `cloud:` in `/etc/moin/config.yml`; daemon sends 1-minute HTTPS reports and uploads locked R2 backups |
| `moin cloud logout` | Signs computer out of `moin cloud` | Computer: HTTPS `POST /api/cli/logout` and deletes `~/.config/moin/cloud.json` |
| `moin alert` / `add` / `rm` | Lists, tests & saves, or removes alert channels | Server: sends test HTTPS POST or TLS/STARTTLS email, then edits `alerts:` in `/etc/moin/config.yml` (Telegram chat discovery runs on your computer if `--chat-id` is omitted) |

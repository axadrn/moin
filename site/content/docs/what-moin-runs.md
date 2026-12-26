---
title: "What moin runs"
description: "For every command: what really happens, and on which machine. moin is a thin shortcut over ssh, docker, nft, tailscale and files."
group: "Docs"
order: 13
hidden: true
---

Every command travels in three hops:

1. Your computer runs `ssh root@server-1 /usr/local/bin/moin on-server …` after verifying `/usr/local/bin/moin version` matches the CLI (a mismatch exits 95).
2. On the server, `moin on-server …` does the work (only SSH can start it).
3. The work is plain `docker`, `nft`, `tailscale`, systemd, and files in `/var/lib/moin` and `/etc/moin/config.yml`. The proxy is `moin-traefik` on `moin-proxy`.

Where a step says "Go code", moin does it directly with no shell command.

## moin

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin` | Shows servers, apps, what needs you | Laptop: reads `~/.config/moin/servers`, runs `ssh root@server-1 /usr/local/bin/moin on-server apps` per server |
| `moin top` | Live CPU, load, memory, disk | Laptop: `ssh … on-server top` (every 2s with `--watch`). Server: reads `/proc/*`, disk usage, `docker stats --no-stream` |
| `moin history` | Who changed what | Laptop: `ssh … on-server history`. Server: reads `history` table in `/var/lib/moin/state.db` (Go code) |
| `moin web` | Opens local web UI on `127.0.0.1` | Laptop: starts `127.0.0.1` HTTP server with random port and one-time token; spawns local `moin` CLI for actions |
| `moin help` / `version` | Lists commands / prints version | Laptop only; nothing remote |
| `moin update` | Updates CLI, then every server | Laptop: downloads release, checks Ed25519 + SHA-256, runs `<temp> version`, replaces binary, then runs `moin server update` per server |

## app

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin app` | Lists apps and state | Server: `docker compose -p my-app ps --status running --quiet`, reads `app.json` |
| `moin app deploy` | Deploys last commit | Laptop: `git archive --format=tar.gz HEAD` over `ssh`. Server: unpacks, resolves compose, backs up DBs if bucket set, builds, swaps or runs `up -d`, writes route ([Deploy steps](#deploy-steps)) |
| `moin app deploy --image …` | Runs registry or local image | Server: `docker pull --quiet` (or laptop `docker save` piped over `ssh` into `docker load`), `docker tag` pin, swap or `up -d --remove-orphans --wait --wait-timeout 120` |
| `moin app deploy --catalog …` | Runs a catalog app | Server: writes catalog `compose.yml` to `deploys/<n>/src`, pulls images, swaps or `up -d` |
| `moin app rm` | Removes app and previews, keeps app volumes | Server: removes live preview containers and preview volumes, disconnects `moin-traefik`, `docker compose -p my-app down --rmi all --remove-orphans` (app volumes stay), deletes `deploys/`, `routes/my-app.yml`, `app.env`, deploy key, prunes unused moin networks |
| `moin app logs` | Prints logs | Server: `docker compose -p my-app logs --no-color --timestamps --tail 200` (`--follow` adds `--follow`) |
| `moin app history` | Lists deploys / deploy log | Server: reads `deploys/<n>/deploy.json` and `deploy.log` (Go code) |
| `moin app rollback` | Runs an older deploy | Server: new deploy from `deploys/<old>/base.json` and pinned images, backs up DBs if bucket set, swaps or `up -d`, rewrites route |
| `moin app stop` / `start` / `restart` | Stops, starts, or restarts app | Server: `stop` sets `stopped: true`; `start` runs `up -d --force-recreate`; `restart` swaps running single-service web apps or recreates |
| `moin app exec -- <cmd>` | Runs command in container | Server: `docker compose -p my-app -f … exec [-T] <service> <cmd>` |
| `moin app sql "<query>"` | Queries or writes DB | Server: Postgres `psql`, MySQL/MariaDB `mariadb`/`mysql`, SQLite Go code (read-only by default, 200 rows / `--limit` 10,000 / 16 MiB cap; `--write` backs up and uses a transaction) |
| `moin app compose` | Exports standalone Compose | Server: rewrites `deploys/<n>/compose.json` and `base.json` with relative paths and Traefik (Go code) |
| `moin app update` | Updates a catalog app | Server: updates `VERSION` in `app.env`, backs up DBs if bucket set, `docker compose pull`, swaps or `up -d` |

### Deploy steps

1. Unpacks archive to `apps/my-app/deploys/<n>/src` and resolves `deploys/<n>/compose.json` (compose, Dockerfile, or Railpack).
2. Backs up databases when the server has a bucket, then runs `docker compose -p my-app -f … build`.
3. Swaps a live single-service web app without downtime (below) or runs `docker compose -p my-app -f … up -d --remove-orphans --wait --wait-timeout 120`.
4. Connects `moin-traefik` and writes `/var/lib/moin/routes/my-app.yml`.

### Zero-downtime swap

For a running single-service web app (no host ports, fixed `container_name`, shared networks, or helper changes):

1. `docker compose -p my-app -f … up -d --no-recreate --no-deps --scale <main>=2 <main>`.
2. Waits for healthcheck or TCP readiness; on failure prints 20 log lines, runs `docker rm -f <new>`, keeps old container live.
3. Rewrites `/var/lib/moin/routes/my-app.yml`, waits until Traefik confirms the new route and active requests drain (up to 10 seconds), runs `docker stop <old>` and `docker rm <old>`.

### env

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin env` | Lists env var names | Server: reads keys of `apps/my-app/app.env` (Go code) |
| `moin env set` / `rm` | Sets one or many (`--file` / `--file -`) or removes env vars | Laptop: reads value, `.env` file, or piped/pasted lines over stdin (never CLI args). Server: edits `apps/my-app/app.env` and records a pending change in `app.json` until `moin app restart` |

### domain

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin domain` | Lists domains | Server: reads `apps/my-app/app.json` (Go code) |
| `moin domain add` / `rm` | Adds or removes domains | Server: updates `app.json` (pending until `moin app restart`, which writes `routes/my-app.yml`; Traefik watches it and gets Let's Encrypt certs in `traefik/acme.json`) |

### network

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin network` | Lists networks | Server: reads `apps/*/app.json` (Go code; Docker networks labeled `moin.network=true`) |
| `moin network add` / `rm` | Connects or disconnects app | Server: `docker network create` / `connect --alias` / `disconnect` / `rm` (with last app) and updates `app.json` |

### password

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin password` | Lists basic-auth users | Server: reads `app.json` (Go code) |
| `moin password set` / `rm` | Sets or removes basic auth | Server: bcrypt-hashes password into `app.json` (pending until `moin app restart`, which updates `basicAuth` in `routes/my-app.yml`) |

### follow

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin follow` | Lists followed repos/images | Server: reads `app.json` (Go code) |
| `moin follow add --repo …` | Deploys new commits | Server: `ssh-keygen -t ed25519 -f apps/my-app/deploy.key` (laptop adds via `gh` if logged in). Daemon polls `git ls-remote` every minute, clones depth 1, archives, deploys |
| `moin follow add --image …` | Deploys new image digests | Server: daemon checks tag digest via registry HTTPS `HEAD` every minute, pulls and deploys |
| `moin follow rm` | Stops following | Server: clears `follow` in `app.json`, deletes `deploy.key` and `known_hosts` (kept while branch previews are still enabled) |

### preview

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin preview` | Lists active previews | Server: reads `preview` state in `app.json` (Go code) |
| `moin preview add` / `rm` | Enables or removes previews | Server: daemon polls `git ls-remote` every minute, deploys non-base branches under `*.<domain>`, removes deleted branches (or removes all previews on `rm`) |

### catalog

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin catalog` | Lists built-in open source apps | Laptop: prints list embedded in binary; nothing remote |

## server

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin server` | Lists servers | Laptop: reads `~/.config/moin/servers`, runs `ssh … on-server apps` per server |
| `moin server add <user@host>` | Adds server, installs moin | Laptop: `ssh`, updates `~/.config/moin/servers`. Server: installs Docker if missing, uploads verified `/usr/local/bin/moin`, starts `moin-daemon` ([steps below](#server-setup-and-securing)) |
| `moin server create` | Creates VPS and installs moin | Laptop: calls provider HTTPS API with local token and SSH public key, waits for SSH, runs `moin server add` |
| `moin server rm` | Forgets server locally | Laptop: checks over `ssh` that no apps are left (skipped with `--force`), then deletes the line from `~/.config/moin/servers`; server untouched |
| `moin server update` | Updates one server | Laptop: sends binary over `ssh`. Server: checks `sha256sum -c` and `moin.new version`, moves to `/usr/local/bin/moin`, restarts `moin-daemon` |
| `moin server secure` | Tailscale SSH, firewall, optional tunnel | Server: installs Tailscale + nftables, loads `inet moin` with 2-minute guard timer, optionally starts `moin-cloudflared` ([steps below](#server-setup-and-securing)) |
| `moin server secure --tunnel off` | Reopens 80 and 443 | Server: `docker rm -f moin-cloudflared`, restarts `moin-traefik` on 80/443, rewrites `nft` rules |

### Server setup and securing

`moin server add` installs Docker (`get.docker.com`) if missing, verifies and installs `/usr/local/bin/moin`, writes `name:` in `/etc/moin/config.yml`, and enables `moin-daemon.service`.

`moin server secure` installs Tailscale and `nftables` if missing, loads `inet moin` (`/etc/moin/firewall.nft` + `moin-firewall.service`), schedules `systemd-run --on-active=120 /usr/local/bin/moin daemon unlock` until Tailscale SSH confirms, and optionally starts `moin-cloudflared` on `moin-proxy`.

### key

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin key` / `add` / `rm` | Lists, adds, or removes SSH keys | Server: reads, appends validated plain public keys to, or removes lines from `/root/.ssh/authorized_keys` (Go code) |

### registry

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin registry` / `add` / `rm` | Lists, logs in, or logs out | Server: reads `/root/.docker/config.json`, or runs `docker login --password-stdin` / `docker logout` |

### daemon

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin daemon unlock` | Reopens port 22 | Server (root): rewrites `nft` rules without Tailscale-only SSH, enables `ssh`/`sshd`, clears `ssh_on_tailscale` |
| `moin daemon uninstall` | Removes moin, keeps apps | Server (root): stops/deletes `moin-daemon`, deletes `inet moin` firewall and `moin-firewall.service`, enables `ssh`, deletes deploy keys and `/usr/local/bin/moin` |
| `moin daemon uninstall --apps` | Removes moin and all apps | Server (root): above plus `docker compose down --volumes --rmi all`, removes `moin-traefik`, `moin-cloudflared`, networks, `/var/lib/moin`, `/etc/moin/config.yml`, `/etc/moin/backup.key` |

## backup

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin backup` | Lists backups, lock status, checks | Server: S3 API list + lock test (Go code). Laptop: also fetches moin cloud backups over HTTPS when signed in |
| `moin backup add` | Takes a backup now | Server: `pg_dump -Fc`, `mariadb-dump`/`mysqldump` + gzip, `mongodump --archive --gzip`, ClickHouse `BACKUP ALL`, or SQLite `VACUUM INTO` + gzip; encrypts with post-quantum `age` and uploads |
| `moin backup restore` | Restores a backup with undo | Server: saves undo copy, decrypts with `age`, runs `pg_restore` + rename, `mariadb`/`mysql`, `mongorestore`, ClickHouse `RESTORE ALL`, or atomic SQLite swap |
| `moin backup download` | Downloads and decrypts locally | Server: streams encrypted backup over `ssh`. Laptop: decrypts with your key (Go code) |
| `moin backup set` | Sets schedule, bucket, or key | Server: edits `backups`, `bucket`, or `backup_key.public` in `/etc/moin/config.yml` (key generated on laptop) |
| `moin backup files on\|off` | Toggles app file backups | Server: sets `files:` in `config.yml`; daemon tars/gzips non-DB bind mounts and named volumes, encrypts with `age`, uploads `.tar.gz.age` to bucket |
| `moin backup confirm` | Verifies your backup key | Laptop: streams one encrypted backup over `ssh`, decrypts locally, sets `backup_key.confirmed: true` |

## cloud

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin cloud` | Status, servers, plan | Laptop: `ssh … on-server apps` + HTTPS `GET` to `cloud.moin.run` with `~/.config/moin/cloud.json` |
| `moin cloud billing` | Opens Stripe Checkout/Portal | Laptop: HTTPS `POST /api/cloud/billing`; nothing on server |
| `moin cloud connect` / `disconnect` | Starts or stops server reporting | Laptop: registers/deletes server over HTTPS. Server: writes or removes `cloud:` in `/etc/moin/config.yml`; daemon sends 1-minute HTTPS reports |
| `moin cloud logout` | Signs laptop out | Laptop: HTTPS `POST` logout and deletes `~/.config/moin/cloud.json` |
| `moin cloud status` / `heartbeat` | Manages status pages and heartbeats | Laptop: HTTPS `GET`/`PUT`/`POST`/`DELETE` to `cloud.moin.run`; nothing on server |

### alert

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin alert` / `add` / `rm` | Lists, tests & saves, or removes alerts | Server: sends test HTTPS POST or TLS/STARTTLS email, then edits `alerts:` in `/etc/moin/config.yml` (Telegram chat discovery runs on laptop if `--chat-id` omitted) |

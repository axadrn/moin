---
title: "What moin runs"
description: "For every command: what really happens, and on which machine. moin is a thin shortcut over ssh, docker, nft, tailscale and files."
group: "Docs"
order: 13
hidden: true
---

A command travels in three hops.

1. Your computer runs `moin app logs --app my-app --server server-1`. It runs `ssh root@server-1 /usr/local/bin/moin here logs …`. First, a line of `sh` on the server checks that `/usr/local/bin/moin version` says the CLI's version. Another version exits with 95, and nothing runs.
2. On the server, `moin here …` does the work. Only SSH can start it.
3. The work is plain `docker`, `nft`, `tailscale`, systemd and files in `/var/lib/moin`. The tables below name each one.

An app lives in `/var/lib/moin/apps/my-app/`: `deploys/<n>/` (one folder per deploy), `volumes/`, `app.env`, `app.json`. Server settings are in `/etc/moin/config.yml`. The proxy is Traefik, in the container `moin-traefik` on the network `moin-proxy`.

Where a step says "Go code", it has no shell command. moin does it itself.

## moin

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin` | Shows servers, apps, what needs you | Your computer: reads `~/.config/moin/servers`, runs `ssh root@server-1 /usr/local/bin/moin here apps` once per server |
| `moin help` | Lists every command | Your computer: nothing remote. Prints the command table |
| `moin version` | Shows the version | Your computer: nothing remote |
| `moin update` | Updates this CLI, then every server | Your computer: Go code. Downloads the binary, checks the Ed25519 signature and SHA-256, runs `<temp> version`, replaces the binary. Then the new binary runs `moin update` once, and that does `moin server update` for each server in `~/.config/moin/servers` |

## server

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin server` | Lists your servers | Your computer: reads `~/.config/moin/servers`. Asks each one with `ssh root@server-1 /usr/local/bin/moin here apps` |
| `moin server add root@203.0.113.7` | Adds a server, installs moin | Your computer: `ssh`, saves the server in `~/.config/moin/servers`. Server: `curl -fsSL https://get.docker.com \| sh` if Docker is missing, uploads `/usr/local/bin/moin.new` (checks `sha256sum -c` and `moin.new version`, moves to `/usr/local/bin/moin`), checks `docker version`, writes `name:` in `/etc/moin/config.yml` and `/etc/systemd/system/moin-daemon.service` (`ExecStart=/usr/local/bin/moin daemon`), `systemctl daemon-reload`, `systemctl enable --now moin-daemon` |
| `moin server rm` | Forgets a server | Your computer: removes one line of `~/.config/moin/servers`. The server is not touched |
| `moin server update --server server-1` | Puts only this server on this version | Your computer: checks `docker version`. Sends the binary over `ssh`. Server: writes `/usr/local/bin/moin.new`, checks `sha256sum -c` and `moin.new version`, moves it to `/usr/local/bin/moin`, `systemctl stop moin-daemon`, `moin here upgrade`, then `systemctl start moin-daemon`. `moin here upgrade` is for this version only, and runs again (with the same daemon stop and start) on a server that has this version already: it moves the old cloud list in `/etc/moin/config.yml` into `cloud:` (keeping only moin cloud's entry, and every other key and comment) and drops `former_names:`, moves the open problems in `state.db` from the table `alerts` to `problems` (renaming the cloud problem key), moves each app's `releases/` to `deploys/`, renames the backup columns and `cloud-copy` problem keys in `state.db` and the backup keys in `app.json` and `deploy.json`, moves this server's objects in its own bucket from `copies/` to `backups/` (a file it may not delete stays in both), moves each app's Docker names off the `moin-` prefix (retags `moin-<app>…` images to `<app>…`, checks or pulls `alpine:3`, stops the app, creates `<app>_<vol>`, copies and checks each `moin-<app>_<vol>` volume with a throwaway `alpine:3` container, rewrites the deploy files and `routes/<app>.yml`, starts the app again, and only then removes the old volumes), then `docker inspect` finds the apps whose containers still mount a file from `releases/`, and `docker compose -p my-app -f … up -d --remove-orphans` starts them again |
| `moin server secure` | SSH only over Tailscale, firewall, optional Cloudflare Tunnel | Server: `curl -fsSL https://tailscale.com/install.sh \| sh` if missing, `tailscale up --timeout=5m --hostname=server-1`, `apt-get install -y -q nftables` if missing, `nft -f -` with table `inet moin` (saved to `/etc/moin/firewall.nft`), writes `/etc/systemd/system/moin-firewall.service`, `systemctl daemon-reload`, `systemctl enable moin-firewall.service`. A timer from `systemd-run --on-active=120 /usr/local/bin/moin daemon unlock` opens port 22 again after 2 minutes unless a new Tailscale SSH session confirms it. When you paste a Cloudflare Tunnel token on a terminal: `docker run -d --name moin-cloudflared --restart unless-stopped --network moin-proxy -e TUNNEL_TOKEN cloudflare/cloudflared:<version> tunnel --no-autoupdate run`, and `moin-traefik` restarts with no open port |
| `moin server secure --tunnel off` | Ports 80 and 443 again | Server: `docker rm -f moin-cloudflared`, `moin-traefik` restarts with ports 80 and 443, `nft -f -` rewrites the firewall rules |

## app

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin app` | Lists apps and their state | Server: `docker compose -p my-app ps --status running --quiet`, reads `app.json` |
| `moin app deploy` | Deploys this folder's last commit | Your computer: `git archive --format=tar.gz HEAD`, sent over `ssh`. Server: unpacks to `apps/my-app/deploys/<n>/src`, resolves and writes `deploys/<n>/compose.json` (Go code and `docker compose config`, from your compose file, Dockerfile or Railpack), backs up databases before updating a live app, `docker compose -p my-app -f … build`, `docker compose -p my-app -f … up -d --remove-orphans --wait --wait-timeout 120`, connects `moin-traefik`, writes `/var/lib/moin/routes/my-app.yml` |
| `moin app deploy --image ghcr.io/you/my-app:1.4` | Runs an image, builds nothing | Server: `docker pull --quiet -- <image>` when in a registry; for a local image, your computer runs `docker save -- <image>` piped over `ssh` into `docker load` on the server. Then `docker tag` to pin it and the same `up -d --remove-orphans --wait --wait-timeout 120` |
| `moin app deploy --catalog umami` | Runs a catalog app | Server: writes the catalog's `compose.yml` to `deploys/<n>/src`, pulls missing images with `docker compose -p my-app -f … pull`, then `up -d --remove-orphans --wait --wait-timeout 120 --force-recreate` |
| `moin app rm` | Removes the app, keeps its volumes | Server: disconnects `moin-traefik` from the app's networks, `docker compose -p my-app down --rmi all --remove-orphans`, deletes `deploys/`, `routes/my-app.yml`, `app.env` and the deploy key, prunes unused moin networks |
| `moin app logs` | Prints the logs | Server: `docker compose -p my-app logs --no-color --timestamps --tail 200` (`--follow` adds `--follow`) |
| `moin app history` | Lists the deploys | Server: reads `deploys/<n>/deploy.json` (and `deploys/<n>/deploy.log` for one deploy). Go code, no shell command |
| `moin app rollback` | Goes back to an older deploy | Server: starts a new deploy from `deploys/<old>/base.json` and its pinned images, backs up databases first, runs `docker compose -p my-app -f … up -d --remove-orphans --wait --wait-timeout 120`, rewrites `routes/my-app.yml` |
| `moin app stop` | Stops the app | Server: `docker compose -p my-app -f … stop`. Sets `stopped: true` in `app.json` |
| `moin app start` | Starts a stopped app | Server: a new deploy of the live deploy: rewrites `compose.json` and runs `docker compose -p my-app -f … up -d --remove-orphans --wait --wait-timeout 120 --force-recreate` |
| `moin app restart` | Starts it again with env and domains as now | Same as `moin app start` |
| `moin app exec -- <command>` | Runs a command in the container | Server: `docker compose -p my-app -f … exec [-T] <service> <command>` |
| `moin app sql "<query>"` | Asks the app's database | Server: Postgres `docker exec -i <container> psql …` (read-only transaction), MySQL/MariaDB `docker exec -i <container> mariadb` or `mysql` (read-only session), SQLite Go code opens the file read-only. Output is capped (200 rows, 16 MiB). `--write` runs in a transaction and takes a backup first |
| `moin app compose` | Prints the compose file moin runs | Server: reads `deploys/<n>/compose.json` and `base.json`, rewrites server paths to relative ones and adds Traefik when there are domains. Go code. Run it yourself with `docker compose up -d` |
| `moin app update` | Updates a catalog app | Server: sets the version in `app.env` when `--version` is given, then `docker compose -p my-app -f … pull` and `up -d --remove-orphans --wait --wait-timeout 120 --force-recreate` |

## env

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin env` | Lists the names, never a value | Server: reads the keys of `apps/my-app/app.env`. Go code |
| `moin env set API_KEY` | Sets one value | Server: rewrites `apps/my-app/app.env` and records a pending change in `app.json` without restarting. Run `moin app restart` to apply |
| `moin env set --file .env` | Sets each name of a file | The same, for every name in the file |
| `moin env rm API_KEY` | Removes one | The same file edit without restarting. Run `moin app restart` to apply |

## domain

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin domain` | Lists domains | Server: reads `apps/my-app/app.json`. Go code |
| `moin domain add example.com` | Adds a domain, certificate follows | Server: saves the domain in `apps/my-app/app.json` and records a pending change without restarting. Run `moin app restart` to write `/var/lib/moin/routes/my-app.yml` (Go code); Traefik watches that folder, no reload. Let's Encrypt over the HTTP challenge, stored in `/var/lib/moin/traefik/acme.json` |
| `moin domain rm example.com` | Removes it | The same, one domain less, applied on `moin app restart` |

## network

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin network` | Lists networks | Server: reads networks from `apps/*/app.json` (Go code; moin tracks its Docker networks with `docker network ls --filter label=moin.network`) |
| `moin network add backend` | Puts the app on a network | Server: `docker network ls --filter label=moin.network`, `docker network create --label moin.network=true backend` if new, saves it in `app.json`, `docker network connect --alias my-app backend <container>` |
| `moin network rm backend` | Takes it off | Server: removes it from `app.json`, `docker network disconnect backend <container>`. For the last app out: `docker network rm backend` |

## backup

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin backup` | Lists backups, schedule, last check | Server: lists the bucket with the S3 API (Go code), reads `/etc/moin/config.yml` and checks the bucket with an S3 put and delete. Your computer also lists backups in moin cloud over HTTPS when signed in |
| `moin backup add` | Takes a backup now | Server, by database: Postgres `docker exec -i <container> pg_dump -Fc`, MySQL/MariaDB `mariadb-dump` or `mysqldump` (gzipped in Go), MongoDB `mongodump --quiet --archive --gzip`, ClickHouse `clickhouse-client` `BACKUP ALL … TO File(…)`, SQLite `VACUUM INTO` and gzip (Go code). Then Go code encrypts with age (post-quantum hybrid keys: `/etc/moin/backup.key` and your public key in `config.yml`) and uploads to the bucket |
| `moin backup restore` | Goes back to a backup, can be undone | Server: keeps an undo first (a renamed database in Postgres, a hard link next to a SQLite file, or a dump in `apps/my-app/undos/<service>/` for MySQL, MongoDB and ClickHouse). Go code decrypts with age, then `pg_restore --exit-on-error` and database rename, `mariadb`/`mysql` client, `mongorestore --quiet --archive --gzip`, `clickhouse-client` `RESTORE ALL FROM File(…)`, or atomic file replace for SQLite |
| `moin backup download` | One backup as a file | Server: streams the encrypted backup from the bucket over `ssh`. Your computer: Go code decrypts it with your backup key and writes the file |
| `moin backup set --every 1h --keep 30d` | Schedule and how long to keep | Server: writes `backups.apps.<app>` in `/etc/moin/config.yml`. The daemon's timer does the rest. Go code |
| `moin backup set --bucket my-bucket` | Where backups go | Server: checks the bucket with an S3 put and delete (testing Object Lock too), then writes `bucket:` in `/etc/moin/config.yml`. Go code |
| `moin backup set --new-key` | A new backup key | Your computer: Go code makes a post-quantum age key and shows it once. Server: stores only the public half under `backup_key:` in `/etc/moin/config.yml` |
| `moin backup confirm` | Shows you hold the new key | Your computer: checks the key you paste matches `backup_key.public`, streams one encrypted backup over `ssh`, decrypts and checks it locally (Go code), then sets `backup_key.confirmed: true` in `/etc/moin/config.yml` |

## alert

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin alert` | Lists where alerts go | Server: reads `alerts:` in `/etc/moin/config.yml`. Go code |
| `moin alert add telegram` | Adds a channel, sends a test | Your computer, on a terminal without `--chat-id`: asks Telegram's `getMe` and `getUpdates` with the token, for the chat. Server: sends a test first (one HTTPS POST to Telegram, Slack, Discord or your webhook, or one SMTP mail with TLS/STARTTLS), then writes `alerts:` in `/etc/moin/config.yml`. Go code |
| `moin alert rm 1` | Removes one | Server: removes the entry from `alerts:` in `/etc/moin/config.yml`. Go code |

## key

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin key` | Lists SSH keys that may log in | Server: reads `/root/.ssh/authorized_keys`. Go code |
| `moin key add anna.pub --name anna` | Lets one more key in | Server: checks it is a plain public key (Go code), appends a line to `/root/.ssh/authorized_keys` |
| `moin key rm anna` | Takes a key out | Server: removes that line from `/root/.ssh/authorized_keys` |

## registry

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin registry` | Lists registries it is logged in to | Server: reads `/root/.docker/config.json` (or `$DOCKER_CONFIG/config.json`). Go code |
| `moin registry add ghcr.io you` | Logs in, token asked | Server: `docker login --username=you --password-stdin ghcr.io` |
| `moin registry rm ghcr.io` | Logs out | Server: `docker logout ghcr.io` |

## follow

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin follow` | Lists what apps follow | Server: reads `app.json`. Go code |
| `moin follow add --repo git@github.com:you/my-app.git --branch main` | Deploys each new commit | Server: `ssh-keygen -q -t ed25519 -N "" -f apps/my-app/deploy.key` makes a deploy key (your computer adds it with `gh repo deploy-key add` when `gh` is logged in, else you add it). Every minute the daemon runs `git ls-remote`, then `git clone --quiet --depth=1 --single-branch --branch=main` and `git archive --format=tar.gz`, then a normal deploy |
| `moin follow add --image ghcr.io/you/my-app:main` | Deploys each new image | Server: every minute the daemon checks the tag's digest with an HTTPS `HEAD` to the registry (Go code), then `docker pull --quiet` and deploys |
| `moin follow rm` | Stops following | Server: clears `follow` in `app.json`, deletes `apps/my-app/deploy.key` and `apps/my-app/known_hosts` |

## cloud

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin cloud` | Which servers report, your plan | Your computer: asks each server with `ssh root@server-1 /usr/local/bin/moin here apps`, and sends an HTTPS `GET` to moin cloud with `~/.config/moin/cloud.json` when signed in |
| `moin cloud connect` | A server reports to moin cloud | Your computer: browser sign-in, saves `~/.config/moin/cloud.json`, registers the server over HTTPS. Server: sends a test report, writes `cloud:` into `/etc/moin/config.yml`. The daemon then sends one HTTPS report a minute. Go code |
| `moin cloud disconnect` | It stops reporting | Your computer: HTTPS `DELETE` to moin cloud. Server: removes `cloud:` from `/etc/moin/config.yml` |
| `moin cloud logout` | Signs this computer out | Your computer: HTTPS `POST` to end the session and deletes `~/.config/moin/cloud.json` |

## password

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin password` | Which apps ask for a password | Server: reads `app.json`. Go code |
| `moin password set --app my-app` | Asks every visitor for a password | Server: Go code hashes it with bcrypt, saves it in `apps/my-app/app.json`, and records a pending change without restarting. Run `moin app restart` to write the `basicAuth` rule into `routes/my-app.yml` for Traefik |
| `moin password rm --app my-app` | Lets everyone in | Server: removes the hash from `apps/my-app/app.json` and records a pending change without restarting. Run `moin app restart` to remove the `basicAuth` rule from `routes/my-app.yml` |

## catalog

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin catalog` | Lists open source apps to deploy | Your computer: prints the list built into the binary. Nothing remote |

## daemon

| `moin command` | What it does | What runs, natively |
| --- | --- | --- |
| `moin daemon unlock` | Opens port 22 again | Server, as root: rewrites the firewall with `nft -f -` without the SSH-only-over-Tailscale rule, runs `systemctl enable --now ssh.service` (or `sshd.service`) when nothing listens on port 22, clears `ssh_on_tailscale` in `/etc/moin/config.yml` |
| `moin daemon uninstall` | Removes moin, apps keep running | Server, as root: `systemctl disable --now moin-daemon`, deletes `/etc/systemd/system/moin-daemon.service`, `systemctl daemon-reload`, removes the firewall (`nft delete table inet moin` and `moin-firewall.service`) and starts `ssh.service`/`sshd.service` if needed, deletes deploy keys and `/usr/local/bin/moin` |
| `moin daemon uninstall --apps` | Removes apps, data, proxy, firewall too | Server, as root: the same, plus `docker compose -p my-app down --volumes --rmi all --remove-orphans` and `docker volume rm -f` per app, `docker rm -f moin-traefik moin-cloudflared`, `docker network rm moin-proxy` and moin networks, deletes `/var/lib/moin`, `/etc/moin/config.yml` and `/etc/moin/backup.key` |

Commands this page does not list are not shortcuts for anything native.

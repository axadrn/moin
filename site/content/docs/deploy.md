---
title: "Deploy"
nav: "Deploy"
description: "Six ways to put an app online over SSH. Rollbacks, env vars, domains, networks, passwords, logs, one-off commands, and plain Docker Compose export."
group: "Docs"
order: 3
---

Every deploy gets a number (`v1`, `v2`, `v3`). When your server has a bucket, moin backs up your databases first. If the new version fails to start, the old one stays live.

Always pass `--app` and `--server`. moin never guesses from your folder: in a terminal it opens a picker, and in scripts it prints the exact command to run. See [When you leave out `--server` or `--app`](/docs/cli#when-you-leave-out---server-or---app).

## Deploy

| You have | Command | Who builds |
| --- | --- | --- |
| A git commit | `moin app deploy --app my-app --server my-server` | Server |
| A Git branch | `moin follow add --repo <url> --branch main --app my-app --server my-server` | Server, on push |
| A registry image | `moin app deploy --app my-app --server my-server --image ghcr.io/you/my-app:1.4` | CI (server pulls) |
| A CI image tag | `moin follow add --image ghcr.io/you/my-app:main --app my-app --server my-server` | CI (server pulls) |
| A [catalog](/docs/catalog) app | `moin app deploy --app umami --server my-server --catalog umami` | Ready image |
| A local Docker image | `moin app deploy --app my-app --server my-server --image my-app:dev` | Your laptop (over SSH) |

```bash
moin app deploy --app my-app --server my-server
```

moin sends your last commit (up to 200 MB) over SSH, builds with `compose.yml`, a `Dockerfile`, or [Railpack](https://railpack.com), waits for HTTPS, and prints your link. Uncommitted files stay local; unpushed commits warn (`"pushed": false` in `--json`).

When the server has a bucket, existing apps back up their databases before deploying (`--no-backup` skips it). Running inside a monorepo subfolder like `apps/web` sends only that folder and remembers it.

### A deploy only moves forward

moin checks that your local git history contains the live commit and matches the same folder. If you are behind, run `git pull` (or `git fetch --unshallow` in shallow CI clones).

Use `--force` only after a rebase, squash, or catalog replacement. Apps following a branch reject manual deploys until you run `moin follow rm`.

### What moin reads from compose.yml

moin reads plain `compose.yml`, `compose.yaml`, `docker-compose.yml`, or `docker-compose.yaml`.

- **Main service:** the only service, else the only service with `build`, else the one named `web`.
- **Port:** `ports` or `expose`, then `PORT`, then Dockerfile `EXPOSE`, then `8080`. Prefer `expose: ["8000"]` (published `ports` bypass HTTPS; bind to `127.0.0.1:8000:8000` if needed).
- **Volumes & safety:** named and bind-mounted `volumes` stay across deploys. Privileged settings, Docker socket mounts, `moin-proxy`, and conflicting aliases are refused unless allowed in [Server config](/docs/config#mounts). `traefik.` labels are ignored.

### Deploys without downtime

```text
┌─────────┐  ┌──────────┐  ┌──────────────┐
│ v1 live │─▶│ start v2 │─▶│ check health │
└─────────┘  └──────────┘  └──────┬───────┘
                                  │
             ┌──── healthy ───────┴── fails ──┐
             ▼                                ▼
┌──────────────────────────┐       ┌───────────────────┐
│ switch traffic to v2     │       │ delete broken v2  │
│ finish requests, stop v1 │       │ v1 stays live     │
└──────────────────────────┘       └───────────────────┘
```

For a running web app (including multi-service apps like web + Postgres when only the main service changes), moin starts the new container beside the old one, waits until it passes its healthcheck (or answers TCP for 10 seconds), switches traffic, waits until the proxy confirms the new route and active requests drain (up to 10 seconds), and stops the old container. Both versions share files and the database briefly, so keep migrations backward-compatible.

If the new container fails to get healthy, moin prints its logs, removes it, and leaves the old version live. First deploys, stopped apps, shared networks, host `ports`, fixed `container_name`, scale > 1, `.env` or volume changes in multi-service apps, and changes to other services restart briefly in place.

### Deploy an image from your registry

```bash
moin app deploy --app my-app --server my-server --image ghcr.io/you/my-app:1.4
```

moin pins the exact image fingerprint (sha256) so rollbacks always work even if the tag changes later. Match your server's CPU (`linux/amd64` or `linux/arm64`). For a local image without a registry (`--image my-app:dev`), Docker on your laptop streams it straight over SSH.

Log into private registries with a read-only token (stored root-only in `/root/.docker/config.json`):

```bash
moin registry add ghcr.io you --server my-server
moin registry --server my-server
moin registry rm ghcr.io --server my-server
```

## Deploy from CI

Your server pulls updates itself. Your CI never gets an SSH key to it.

```bash
moin follow add --repo git@github.com:you/my-app.git --branch main --app my-app --server my-server
```

moin creates a read-only deploy key (`/var/lib/moin/apps/<app>/deploy.key`), adds it on GitHub via `gh` when logged in (or prints it to paste), and checks every minute over SSH. Check status with `moin follow` or stop with `moin follow rm --app my-app --server my-server`.

To deploy only after CI tests pass, follow an image tag instead (deploy once with `moin app deploy` first to save `compose.yml`):

```bash
moin follow add --image ghcr.io/you/my-app:main --app my-app --server my-server
```

moin checks the tag's image fingerprint every minute and deploys when it changes. If a deploy fails, you get one alert and the old version stays live.

### Subfolders

Follow one folder inside a monorepo with `--path`:

```bash
moin follow add --repo git@github.com:you/mono.git --branch main --path apps/web --app web --server my-server
```

moin deploys only when files inside `apps/web` change and builds only that folder. If the app needs shared packages above it, build the image in CI and use `moin follow add --image`.

## Preview deploys

Give every non-base branch its own temporary HTTPS link under `*.preview.example.com`:

```text
┌───────────────────────┐
│ git push feature/cart │
└───────────┬───────────┘
            │
            ├───────────────────────────────┐
            ▼                               ▼
┌───────────────────────┐      ┌──────────────────────────┐
│ main (live app)       │      │ cart preview (temp)      │
│ stays untouched       │      │ own link + own database  │
│ keeps serving users   │      │ removed on branch delete │
└───────────────────────┘      └──────────────────────────┘
```

```bash
moin preview add --domain preview.example.com --app my-app --server my-server
```

Point `*.preview.example.com` at your server's IP. Within a minute, moin deploys up to 10 non-base branches at `https://<app>-<branch>.preview.example.com` (override `--base` or `--repo` as needed).

- **Isolated:** `--domain` must be separate from live app domains; previews get their own compose containers and volumes, never `mounts` or `server_access`. They inherit the live app's env vars and basic-auth passwords, so an external `DATABASE_URL` is shared and only trusted people should push branches.
- **Subfolders:** if the app follows a repo subfolder with `--path`, previews build that same subfolder.
- **Auto-cleaned:** deleting a branch removes its preview containers, routes, and volumes.

Inspect with `moin preview --app my-app --server my-server`, or turn off and delete all previews with `moin preview rm --app my-app --server my-server`.

## Env vars

```bash
moin env --app my-app --server my-server
moin env set API_KEY --app my-app --server my-server
moin env set --file prod.env --app my-app --server my-server
cat .env | moin env set --file - --app my-app --server my-server --yes
moin env rm API_KEY --app my-app --server my-server
```

Values are write-only: prompted without echo (or read from stdin), never passed as CLI args, never printed back, and stored root-only in `/var/lib/moin/apps/<app>/app.env`. Keep your own copy in a password manager.

To set several variables at once, pass `--file prod.env` or `--file -`. Piped input needs `--yes` because stdin is not a terminal; running `--file -` in a terminal asks you to paste `.env` lines privately and previews variable names before you confirm. In the TUI, pick **Bulk .env** on the app's Env tab. In `moin web`, switch between **Single** and **Bulk .env** in the Set env dialog. Only variable names are shown before you confirm.

An app receives only the variables its `compose.yml` names via `${NAME}` or `- NAME` (apps without compose, and catalog app services, get all except `PORT` and `DATA_DIR`). Don't commit `.env` or use `env_file: .env`.

### Pending changes

Changes to `env`, `domain`, and `password` save right away and wait for `moin app restart --app my-app --server my-server` so you can batch edits. Until then, CLI, TUI, and `moin web` show a pending-changes count.

## Domains

Every app gets a free HTTPS link (`https://my-app.<ip>.sslip.io`, except behind NAT). Add your own domain:

```bash
moin domain add my-app.example.com --app my-app --server my-server
moin domain --app my-app --server my-server
moin domain rm www.my-app.example.com --app my-app --server my-server
```

Point an A (and AAAA) record at your server, then run `moin app restart`. Let's Encrypt gets and renews certificates automatically 30 days before expiry. Adding both `example.com` and `www.example.com` redirects `www` to the main domain. Use `--service api` for another service.

### Password

Add HTTP basic auth in front of staging or internal apps:

```bash
moin password set --app my-app --server my-server
moin password --app my-app --server my-server
moin password rm --app my-app --server my-server
```

Default user is `moin` (override with `--user ada`), stored as a bcrypt hash, applied on `moin app restart`. `Authorization` headers conflict with basic auth; moin cloud treats `401` as up.

### Several apps on one server

Each app runs on its own Docker network. Connect two apps privately without restarting:

```bash
moin network add shop --app shop-api --server my-server
moin network add shop --app shop-db --server my-server
moin network --server my-server
moin network rm shop --app shop-db --server my-server
```

`shop-api` can reach `shop-db:5432` right away (`--service worker` aliases as `<app>-<service>`). Networks are created and deleted with their first and last app; `external: true` networks in `compose.yml` are refused.

## Roll back

```bash
moin app rollback --app my-app --server my-server
moin app rollback --to v3 --app my-app --server my-server
```

Deploys the pinned images of `v3` as a new deploy using current env vars and domains (moin keeps the last 5 builds on disk). Rollback changes code, not data; see [Restore](/docs/backups#restore).

### Every deploy

```bash
moin app history --app my-app --server my-server
moin app history v7 --app my-app --server my-server
```

Shows each deploy's number, time, origin, state, duration, and commit or image. Pass `v7` for its saved log (last 1 MB) or `--json` for scripts.

## Logs

```bash
moin app logs --app my-app --server my-server
moin app logs --app my-app --server my-server --follow
moin app logs --app my-app --server my-server --tail 1000
```

Logs rotate at 3 × 10 MB per service. Use `--json` (without `--follow`) for structured output.

### Run a command

```bash
moin app exec --app my-app --server my-server -- bin/rails db:migrate
moin app exec --app my-app --server my-server --service db -- psql -U postgres
```

Runs inside the container and returns its exit code.

### Look at your data

Query SQLite, Postgres, MySQL, or MariaDB with nothing extra installed:

```bash
moin app sql --app my-app --server my-server --tables
moin app sql "SELECT id, email FROM users ORDER BY id DESC" --app my-app --server my-server
```

Read-only by default (200 rows; `--limit 1000` or `--json`). Add `--write` to change data: moin asks first (`--yes` in scripts), takes a backup (`--no-backup` skips), and runs in a transaction (undo with `--to before-sql`; note MySQL/MariaDB `ALTER`/`DROP` can't roll back).

### If it breaks

If a build or container startup fails, the old version stays live. Inspect the full deploy log with `moin app history v7 --app my-app --server my-server`. If port 80 is already taken, stop any pre-installed web server (`systemctl disable --now nginx`) and deploy again.

## Stop or remove

```bash
moin app restart --app my-app --server my-server
moin app stop --app my-app --server my-server
moin app start --app my-app --server my-server
moin app rm --app my-app --server my-server
```

A stopped app stays stopped after reboots, keeps its data, and never alerts. `moin app rm` removes containers, images, env vars, domains, deploy keys, and any live preview containers and preview volumes, while keeping your app's volumes and backups (`--yes` in scripts).

Leave moin anytime with a standalone Docker Compose file (no secret values included):

```bash
moin app compose --app my-app --server my-server > compose.yml
```

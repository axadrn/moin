---
title: "Deploy"
nav: "Deploy"
description: "Declarative moin.yml deploys over SSH using Docker Compose, Dockerfile, Railpack, or container images. Zero-downtime swaps, env vars, domains, networks, rollbacks, logs, and Compose export."
group: "Docs"
order: 3
---

Every app is declared in a committed `moin.yml` file in your git repository. Run `moin app deploy` and moin streams your latest commit over SSH, syncs domains, networks, backup schedules, and CI `follow` rules from `moin.yml`, backs up databases when a bucket is configured, and swaps containers with zero downtime.

Every deploy gets a monotonic version number (`v1`, `v2`, `v3`). If a build or healthcheck fails, the previous container stays live.

## moin.yml

Run `moin init` inside your repository to generate `moin.yml` interactively (or with `--app`, `--server`, `--domain`, `--backups`, `--yes` in scripts). Commit `moin.yml` before deploying; `moin app deploy` refuses uncommitted `moin.yml` changes so git and your server never drift.

```yaml
app: shop
server: prod-1
domains:
  - shop.example.com
  - www.shop.example.com
service_domains:
  api:
    - api.example.com
backups: hourly
keep: 30d
files: true
networks:
  - shared-internal
follow:
  repo: git@github.com:you/shop.git
  branch: main
  path: apps/web
```

| Field | Required | Meaning |
| --- | --- | --- |
| `app` | Yes | Lowercase app name (`a-z`, `0-9`, `-`, max 63 chars) |
| `server` | Yes | Target server name from `moin server` (override per deploy with `--server`) |
| `domains` | No | Block list of domains for the main service; first domain is primary and controls `www` redirect direction |
| `service_domains` | No | Map of `compose.yml` service name to block list of domains |
| `backups` | No | Database backup schedule: `hourly`, `daily`, `off`, or a span like `15m`, `6h`, `1d` (min `5m`, default `1h`) |
| `keep` | No | Backup retention span like `7d` or `30d` (min `1d`, default `7d`) |
| `files` | No | `true` to enable encrypted backups of non-DB app bind mounts and named volumes to your S3 bucket |
| `networks` | No | Private Docker networks shared with other apps on the same server |
| `follow` | No | Auto-deploy from a git branch (`repo`, `branch`, optional `path`) or registry image tag (`image`), mutually exclusive |
| `image` | No | Default container image to run instead of building (same as `--image`) |

Unknown YAML keys fail validation immediately. Keep secrets out of `moin.yml`; store secrets with `moin env set`.

## Examples

### 1. Docker Compose (web + PostgreSQL)

`compose.yml`:

```yaml
services:
  web:
    build: .
    expose:
      - "8080"
    environment:
      DATABASE_URL: postgres://app:${DB_PASSWORD}@db:5432/app
    depends_on:
      - db
  db:
    image: postgres:17
    environment:
      POSTGRES_USER: app
      POSTGRES_PASSWORD: ${DB_PASSWORD}
      POSTGRES_DB: app
    volumes:
      - db:/var/lib/postgresql/data
volumes:
  db:
```

`moin.yml`:

```yaml
app: shop
server: prod-1
domains:
  - shop.example.com
  - www.shop.example.com
backups: hourly
keep: 30d
```

```bash
moin env set DB_PASSWORD --app shop --server prod-1
git add compose.yml moin.yml && git commit -m "init shop"
moin app deploy
```

### 2. Stateless Dockerfile

When you deploy a `Dockerfile` without a `compose.yml`, moin runs it as a strictly stateless container, reading `EXPOSE` (default `8080`) and setting `PORT`. Need persistent files or SQLite? Add a short `compose.yml` with explicit `volumes:` (`./data:/app/data` means left is persisted on your VPS under `/var/lib/moin/apps/<app>/volumes/data`, right is the path inside your container).

`Dockerfile`:

```dockerfile
FROM golang:1.25-alpine AS build
WORKDIR /src
COPY . .
RUN go build -o /app ./cmd/server

FROM alpine:3.21
COPY --from=build /app /app
EXPOSE 8080
CMD ["/app"]
```

`moin.yml`:

```yaml
app: notes
server: prod-1
domains:
  - notes.example.com
backups: off
```

Commit `Dockerfile` and `moin.yml`, and run `moin app deploy`. For SQLite or uploaded files, add a short `compose.yml` with explicit `volumes:` (for example `- ./data:/app/data`).

### 3. No Dockerfile (Railpack)

With neither `compose.yml` nor `Dockerfile`, moin builds your repository as a stateless container with [Railpack](https://railpack.com) (Go, Node.js, Python, Ruby, PHP, Rust, static sites) and sets `PORT=8080`.

`moin.yml`:

```yaml
app: landing
server: prod-1
domains:
  - landing.example.com
backups: off
```

```bash
git add moin.yml && git commit -m "add moin.yml"
moin app deploy
```

## Deploy

```bash
moin app deploy
moin app deploy --file moin.staging.yml
moin app deploy --server staging --no-backup
```

moin streams `git archive HEAD` (up to 200 MB) over SSH. Uncommitted files stay on your computer; unpushed commits print a warning (`"pushed": false` in `--json`). Running from a monorepo subdirectory (for example `apps/web`) archives only that subdirectory and records it.

### How deploys work

- **Forward-only check:** moin checks that your local git history contains the live commit and comes from the same subdirectory. Run `git pull` if you are behind, or pass `--force` after an intentional rebase or squash. Apps with `follow:` enabled reject manual deploys unless you remove `follow:` from `moin.yml` and pass `--force`.
- **Docker Compose rules:** moin reads `compose.yml`, `compose.yaml`, `docker-compose.yml`, or `docker-compose.yaml`. The main service is the only service, else the only service with `build:`, else `web`. Traffic routes to `ports` or `expose`, then `PORT`, then Dockerfile `EXPOSE`, then `8080`. Prefer `expose: ["8080"]` because published host `ports` bypass Traefik HTTPS. Privileged modes, Docker socket mounts, `moin-proxy`, and `external: true` networks are refused unless allowed in [Server config](/docs/config#mounts).

### Persistence and backups

Keep two separate layers in mind for application state:

1. **Persistence (Docker volumes):** Containers are ephemeral, so any data that must survive deploys needs an explicit Docker volume under `volumes:` in `compose.yml` (bind mounts like `./data:/app/data` are persisted on your VPS under `/var/lib/moin/apps/<app>/volumes/data`; named volumes stay in Docker). Deploys without `compose.yml` are strictly stateless with zero hidden mounts.
2. **Backups (moin on top):** On top of your mounted volumes, moin automatically backs up and daily test-restores database services in `compose.yml` (PostgreSQL, MySQL, MariaDB, MongoDB, ClickHouse) plus any SQLite database inside mounted volumes (detected by its 100-byte SQLite header). Setting `files: true` in `moin.yml` also backs up all other files in your mounted volumes and bind mounts to your S3 bucket. See [Backups](/docs/backups).

### Zero-downtime swap

```text
┌─────────┐  ┌──────────┐  ┌──────────────┐
│ v1 live │─▶│ start v2 │─▶│ check health │
└─────────┘  └──────────┘  └──────┬───────┘
                                  │
             ┌──── healthy ───────┴── fails ──┐
             ▼                                ▼
┌──────────────────────────┐       ┌───────────────────┐
│ switch Traefik to v2     │       │ remove broken v2  │
│ drain requests, stop v1  │       │ v1 stays live     │
└──────────────────────────┘       └───────────────────┘
```

For a running web app (including multi-service stacks when only the main service changes), moin starts the new container alongside the old one (`--scale <main>=2`), waits for its Docker `HEALTHCHECK` (or 10 seconds of TCP stability), updates `/var/lib/moin/routes/<app>.yml`, waits until `traefik:v3.8.3` confirms the new route and active requests drain (up to 10 seconds), then stops and removes the old container. Keep database migrations backward-compatible while both containers overlap briefly.

If the new container fails readiness, moin prints its last 20 log lines, deletes it, and leaves `v1` serving traffic. First deploys, stopped apps, shared networks, published host `ports`, fixed `container_name`, `scale > 1`, `.env` or volume changes in multi-service apps, and helper service changes recreate in place.

### Container images

Deploy a prebuilt registry image or a local Docker image (with `moin.yml` committed in git):

```bash
moin app deploy --image ghcr.io/you/my-app:1.4
moin app deploy --image my-app:dev
```

Or set `image: ghcr.io/you/my-app:1.4` directly in `moin.yml`. moin pins the image digest (`sha256`) so rollbacks always run the exact same image. Match the server CPU architecture (`linux/amd64` or `linux/arm64`). Local images without a registry stream from Docker on your computer over SSH via `docker save | ssh ... docker load`.

Authenticate private registries on the server with a read-only token (stored root-only in `/root/.docker/config.json`):

```bash
moin registry add ghcr.io you --server prod-1
moin registry --server prod-1
moin registry rm ghcr.io --server prod-1
```

## Deploy from CI

Your server pulls updates itself over SSH or HTTPS. Your CI pipeline never holds an SSH key to your server.

Add a `follow:` block to `moin.yml` and deploy once:

```yaml
app: shop
server: prod-1
follow:
  repo: git@github.com:you/shop.git
  branch: main
  path: apps/web   # optional monorepo subfolder
```

On deploy, the server generates a read-only Ed25519 deploy key (`/var/lib/moin/apps/<app>/deploy.key`), adds it on GitHub via `gh` when logged in (or prints it to add manually), and polls `git ls-remote` every minute.

To deploy only after CI builds and passes tests, follow a registry image tag instead:

```yaml
app: shop
server: prod-1
follow:
  image: ghcr.io/you/shop:main
```

`moin-daemon` checks the tag digest every minute via registry HTTPS `HEAD` and deploys when the digest changes. If an auto-deploy fails, moin sends one alert and keeps the previous version live. Inspect active rules with `moin follow --server prod-1`; remove `follow:` from `moin.yml` and run `moin app deploy --force` to stop following.

## Env vars

```bash
moin env --app shop --server prod-1
moin env set API_KEY --app shop --server prod-1
moin env set --file prod.env --app shop --server prod-1
cat .env | moin env set --file - --app shop --server prod-1 --yes
moin env rm API_KEY --app shop --server prod-1
```

Secret values are write-only: prompted without echo or read over stdin, never passed as CLI arguments, never printed back, and stored root-only (`0600`) in `/var/lib/moin/apps/<app>/app.env`. Keep a copy in your password manager.

`compose.yml` services receive only variables referenced via `${NAME}` or `- NAME` (apps without `compose.yml` receive all variables except `PORT`). Never commit `.env` files with secrets or reference `env_file: .env`.

### Pending changes

Changes made with `moin env` and `moin password` save immediately and wait for `moin app restart --app shop --server prod-1` so you can batch secret updates before restarting. CLI, TUI, and `moin web` show the pending-change count until you restart. Changes in `moin.yml` (`domains`, `networks`, `backups`, `files`, `follow`) apply directly on `moin app deploy`.

## Domains

Without custom domains in `moin.yml`, every app gets an instant HTTPS URL (`https://<app>.<ip>.sslip.io`, except behind NAT). To attach custom domains, list them in `moin.yml` and deploy:

```yaml
domains:
  - example.com
  - www.example.com
service_domains:
  api:
    - api.example.com
```

Point `A` (and `AAAA`) DNS records at your server's IP. Traefik (`traefik:v3.8.3`) fetches and renews Let's Encrypt TLS certificates automatically 30 days before expiry.

- **Primary domain and `www` redirects:** The first domain in `domains:` is primary. When both an apex domain (`example.com`) and its `www.` pair (`www.example.com`) appear in the list, the one listed first is canonical and the other automatically gets a permanent `301` redirect:
  - `example.com` first, `www.example.com` second -> `https://www.example.com/*` redirects (`301`) to `https://example.com/*`.
  - `www.example.com` first, `example.com` second -> `https://example.com/*` redirects (`301`) to `https://www.example.com/*`.
- **Inspect active domains:** `moin domain --app shop --server prod-1` (read-only).

### Password

Put HTTP basic authentication in front of staging or internal apps:

```bash
moin password set --app shop --server prod-1
moin password --app shop --server prod-1
moin password rm --app shop --server prod-1
```

Default username is `moin` (override with `--user ada`), stored as a bcrypt hash and applied on `moin app restart`. Note that apps expecting their own `Authorization` header conflict with basic auth; `moin cloud` treats HTTP `401` as healthy.

### Private networks

Each app runs on its own isolated Docker network. To let two apps on the same server talk privately (for example `shop-api` calling `shop-db:5432`), declare the same network name in both apps' `moin.yml` and deploy:

```yaml
networks:
  - shop-internal
```

Docker networks labeled `moin.network=true` are created automatically on first use and pruned when the last app leaves. Inspect active networks with `moin network --server prod-1`.

## Rollbacks, logs, and exec

```bash
moin app rollback --app shop --server prod-1
moin app rollback --to v3 --app shop --server prod-1
```

Rollbacks re-deploy the pinned images of an earlier build (moin retains the last 5 builds on disk) with current env vars and domains. Rollbacks revert code only, not database state; see [Restore](/docs/backups#restore).

### Every deploy

```bash
moin app history --app shop --server prod-1
moin app history v7 --app shop --server prod-1
```

Lists each deploy's version, timestamp, origin, state, duration, and commit or image. Pass `v7` to read its saved log (last 1 MB) or `--json` for scripts.

### Logs and exec

```bash
moin app logs --app shop --server prod-1
moin app logs --app shop --server prod-1 --follow
moin app logs --app shop --server prod-1 --tail 1000
moin app exec --app shop --server prod-1 -- bin/rails db:migrate
moin app exec --app shop --server prod-1 --service db -- psql -U app
```

Container logs rotate automatically at `3 x 10 MB` per service. `moin app logs --json` returns structured JSON lines (without `--follow`). `moin app exec` runs inside the container and returns its exit code.

## Stop, remove, or export

```bash
moin app restart --app shop --server prod-1
moin app stop --app shop --server prod-1
moin app start --app shop --server prod-1
moin app rm --app shop --server prod-1
```

A stopped app stays stopped across reboots, keeps its volumes, and does not trigger alerts. `moin app rm` removes containers, images, env vars, domains, and deploy keys while preserving app volumes and S3 backups (`--yes` in scripts).

Export a standalone Docker Compose file anytime to leave moin with zero lock-in (secret values are omitted):

```bash
moin app compose --app shop --server prod-1 > compose.yml
```

---
title: "Deploy"
description: "Six ways to deploy over SSH. Rollback, env vars, domains, networks, passwords, logs, one-off commands, and plain Docker Compose export."
group: "Run"
order: 1
---

Every deploy gives your app a number (`v1`, `v2`, `v3`), backs up its databases first, and rolls back automatically if it fails to start.

Always pass `--app` and `--server`—moin never guesses from your folder. Leave one out in a terminal and moin asks; in scripts it prints the exact command to run. [CLI](/docs/cli#name-the-app-and-its-server)

## Six ways to deploy

| You have | Command | Who builds |
| --- | --- | --- |
| A git commit | `moin app deploy --app my-app --server my-server` | Server |
| A GitHub/GitLab branch | `moin follow add --repo <url> --branch main --app my-app --server my-server` | Server, on push |
| A registry image | `moin app deploy --app my-app --server my-server --image ghcr.io/you/my-app:1.4` | CI (server pulls) |
| A CI image tag | `moin follow add --image ghcr.io/you/my-app:main --app my-app --server my-server` | CI (server pulls) |
| A [catalog](/docs/catalog) app | `moin app deploy --app umami --server my-server --catalog umami` | Ready image |
| A local Docker image | `moin app deploy --app my-app --server my-server --image my-app:dev` | Your laptop (sent via SSH) |

## Deploy your code

```bash
moin app deploy --app my-app --server my-server
```

moin sends your last commit (max 200 MB) over SSH, builds on the server (`compose.yml`, `Dockerfile`, or [Railpack](https://railpack.com) for Node, Bun, Python, Ruby, PHP, and Go), waits for the HTTPS certificate, and prints the live URL.

- Uncommitted changes stay on your computer. Unpushed commits still deploy with a warning (`"pushed": false` in `--json`).
- Existing apps get a database backup before the new deploy starts; if it fails, the deploy stops. Skip with `--no-backup`.
- Let's Encrypt renews certificates automatically 30 days before expiry and alerts 14 days before if renewal fails.
- Forgot `--app` or `--server` in a terminal? moin shows a picker with `+ New app` at the top. [When you leave out --server or --app](/docs/cli#when-you-leave-out---server-or---app)

### Deploy from a folder of a monorepo

Run `moin app deploy --app web --server my-server` inside `apps/web`. Only that folder is sent, and moin remembers it so another folder can't overwrite the wrong app.

### A deploy only moves forward

Before uploading, moin checks that your local git history contains the live commit and comes from the same folder.

- If you're behind, run `git pull`. In shallow CI clones, run `git fetch --unshallow`.
- Override intentionally (e.g. after rebase/squash or replacing a catalog/image app) with `--force` (`--yes` never overrides this).
- Apps following a branch reject manual folder deploys until you run `moin follow rm`.

## What moin reads from compose.yml

Plain Docker Compose (`compose.yml`, `compose.yaml`, `docker-compose.yml`, `docker-compose.yaml`):

- **Main service**: the only service, or the only built service, or the one named `web`.
- **Port**: `ports`/`expose`, then `PORT` env var, then Dockerfile `EXPOSE`, then `8080`.
- **Use `expose`, not `ports`.** Published `ports: ["8000:8000"]` bypasses the proxy and HTTPS. Use `expose: ["8000"]` or bind to `127.0.0.1:8000:8000`.
- **Readiness**: container `healthcheck` plus 10 seconds without restarting.
- **Data**: `volumes` persist across deploys.
- **Isolation**: `privileged: true`, Docker socket mounts, `moin-proxy`, and conflicting `aliases`/`hostname` are refused unless allowed in [Server config](/docs/config#mounts-and-server_access). `traefik.` labels are ignored.

## Deploy an image from your registry

```bash
moin app deploy --app my-app --server my-server --image ghcr.io/you/my-app:1.4
```

Run from your app's git folder. moin pins images by content digest (so a moved tag never breaks rollback). Without a `compose.yml`, the image runs as service `web`. Match the server CPU (`linux/amd64` or `linux/arm64`).

### Private registries

```bash
moin registry add ghcr.io you --server my-server
moin registry --server my-server
moin registry rm ghcr.io --server my-server
```

Give a read-only token (e.g. GitHub `read:packages`). moin prompts without echoing (or reads from stdin) and stores it in `/root/.docker/config.json` on the server only.

## Deploy an image from your computer

```bash
moin app deploy --app my-app --server my-server --image my-app:dev
```

Needs local Docker. moin streams the image over SSH directly to the server (no registry required).

## Deploy from CI

The server pulls—CI never gets an SSH key.

```bash
moin follow add --repo git@github.com:you/my-app.git --branch main --app my-app --server my-server
```

- Generates a read-only deploy key (`/var/lib/moin/apps/<app>/deploy.key`). Uses `gh` to add it on GitHub automatically, or prints the public key to paste manually.
- Polls over SSH every minute (https URLs convert to SSH; embedded tokens are rejected).
- Failed deploys alert once and keep the previous version running.
- Check status with `moin follow`; stop with `moin follow rm --app my-app --server my-server`.

## Deploy after your tests pass

Follow a container tag instead of a branch so only green CI builds deploy:

```bash
moin follow add --image ghcr.io/you/my-app:main --app my-app --server my-server
```

```yaml
- run: go test ./...
- uses: docker/login-action@v3
  with:
    registry: ghcr.io
    username: ${{ github.actor }}
    password: ${{ secrets.GITHUB_TOKEN }}
- uses: docker/build-push-action@v6
  with:
    push: true
    tags: ghcr.io/you/my-app:main
```

The server checks the tag digest every minute with a lightweight HEAD request (Docker Hub doesn't count it as a pull) and deploys only when it changes. Deploy once with `moin app deploy` first so `compose.yml` is stored.

## Every deploy

```bash
moin app history --app my-app --server my-server
moin app history v7 --app my-app --server my-server
```

Shows deploy number, timestamp, origin (`computer`, `follow`, `catalog`, `rollback`, `apply`), state, duration, and commit/image. Passing `v7` prints its saved log (last 1 MB). Add `--json` for scripts.

## Roll back

```bash
moin app rollback --app my-app --server my-server
moin app rollback --to v3 --app my-app --server my-server
```

Re-deploys the pinned images of `v3` as a new deploy using your current env vars and domains. Rollback restores **code**, not data—for data, use [Restore](/docs/backups#restore).

## Restart. Stop. Start.

```bash
moin app restart --app my-app --server my-server
moin app stop --app my-app --server my-server
moin app start --app my-app --server my-server
```

A stopped app stays stopped after reboots, keeps its data, and never triggers alerts (shown grey in the TUI, moin web, and moin cloud).

## Remove an app

```bash
moin app rm --app my-app --server my-server
```

Removes containers, images, deploys, env vars, domains, and follow keys. Keeps volumes and backups so redeploying the same name finds your data. Asks first (`--yes` in scripts).

## Env vars

```bash
moin env --app my-app --server my-server
moin env set API_KEY --app my-app --server my-server
moin env set --file prod.env --app my-app --server my-server
moin env rm API_KEY --app my-app --server my-server
```

- Values are prompted without echo or read from stdin—never passed as CLI arguments and never printed.
- Stored only on the server at `/var/lib/moin/apps/<app>/app.env` (root-only). Keep your own copy in a password manager.
- Works before the first deploy. `moin env set` and `moin env rm` save changes without restarting automatically, and prompt you to run `moin app restart` when you are ready.
- In `compose.yml`, only services that reference `${NAME}` (or `- NAME`) receive it; apps without a compose file (and catalog main services) receive all vars except `PORT` and `DATA_DIR`.
- Don't commit `.env` and expect `env_file: .env` to work—upload values with `moin env set --file .env` and reference them in `environment:`.

## Domains

Every app starts with an instant HTTPS address (`https://my-app.<ip>.sslip.io`, except behind NAT).

```bash
moin domain add my-app.example.com --app my-app --server my-server
moin domain --app my-app --server my-server
moin domain rm www.my-app.example.com --app my-app --server my-server
```

Point an A record (and AAAA if IPv6) at your server's IP. Adding both `example.com` and `www.example.com` redirects www to the apex domain. Use `--service api` to route a domain to a non-main service.

## Several apps on one server

Apps are isolated on their own networks by default. Join two apps on a shared private network:

```bash
moin network add shop --app shop-api --server my-server
moin network add shop --app shop-db --server my-server
```

Now `shop-api` reaches `shop-db:5432` immediately without restarting. Use `--service worker` to attach another service (aliased as `<app>-<service>`).

```bash
moin network --server my-server
moin network rm shop --app shop-db --server my-server
```

Networks are per-server, never touch the proxy, and auto-create/delete with the first/last app. `external: true` networks in `compose.yml` are refused.

## Password

Put HTTP basic auth in front of staging or internal apps:

```bash
moin password set --app my-app --server my-server
moin password --app my-app --server my-server
moin password rm --app my-app --server my-server
```

Default user is `moin` (override with `--user ada`). Stored as a bcrypt hash only. Note that `Authorization` headers will conflict with basic auth; moin cloud counts 401 as up.

## Logs

```bash
moin app logs --app my-app --server my-server
moin app logs --app my-app --server my-server --follow
moin app logs --app my-app --server my-server --tail 1000
```

Logs rotate automatically (3 × 10 MB per service). Use `--json` (without `--follow`) for structured output.

## Run a command

```bash
moin app exec --app my-app --server my-server -- bin/rails db:migrate
moin app exec --app my-app --server my-server --service db -- psql -U postgres
```

Runs inside the container and returns its exit code.

## Run it elsewhere

Export a standalone Docker Compose file with zero moin lock-in:

```bash
moin app compose --app my-app --server my-server > compose.yml
```

- Contains your services plus Traefik and routes—no env values (every `${NAME}` stays intact and values ≥ 6 chars are scrubbed/checked).
- Copy your data volumes, add a `.env`, point DNS, and run `docker compose up -d` (Compose 2.23.1+).
- For multiple apps on one host, keep one Traefik block and attach the other apps' `<app>_default` networks.
- Note: instant `sslip.io` addresses, basic-auth passwords, and moin networks stay on the old server; Railpack-built images must be rebuilt or pushed to a registry.

## If it breaks

- **Build fails.** Check output or re-read with `moin app history v7 --app my-app --server my-server`. Previous deploy stays live.
- **Start fails.** Previous deploy restarts automatically and prints the failing logs.
- **Port 80 taken.** Stop any pre-installed web server (`systemctl disable --now nginx`) and redeploy.
- **`✗ start: …`.** Shows Docker's exact error (usually a conflicting port).

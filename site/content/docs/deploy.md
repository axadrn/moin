---
title: "Deploy"
nav: "Deploy"
description: "Six ways to deploy over SSH. Rollback, env vars, domains, networks, passwords, logs, one-off commands, and plain Docker Compose export."
group: "Docs"
order: 3
---

Every deploy gives your app a number (`v1`, `v2`, `v3`), backs up its databases first, and rolls back automatically if it fails to start.

Always pass `--app` and `--server`. moin never guesses from your folder; if you leave one out in a terminal it asks, and in scripts it prints the exact command to run.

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

moin sends your last commit (up to 200 MB) over SSH and builds it on the server with `compose.yml`, a `Dockerfile`, or [Railpack](https://railpack.com) for Node, Bun, Python, Ruby, PHP, and Go. It waits for the HTTPS certificate and prints the live address.

Uncommitted changes stay on your computer. Unpushed commits still deploy with a warning (`"pushed": false` in `--json`).

Existing apps get a database backup before the new deploy starts. If that backup fails, the deploy stops; pass `--no-backup` to skip it. Let's Encrypt renews certificates automatically 30 days before expiry and alerts 14 days before if renewal fails.

If you leave out `--app` or `--server` in a terminal, moin opens a picker with `+ New app` at the top. See [When you leave out --server or --app](/docs/cli#when-you-leave-out---server-or---app).

### Deploy from a folder of a monorepo

Run `moin app deploy --app web --server my-server` inside `apps/web`. Only that folder is sent, and moin remembers it so another folder cannot overwrite the wrong app.

### A deploy only moves forward

Before uploading, moin checks that your local git history contains the live commit and comes from the same folder. If you are behind, run `git pull` (or `git fetch --unshallow` in shallow CI clones).

To override intentionally after a rebase, squash, or catalog replacement, pass `--force`. The `--yes` flag never overrides this check. Apps following a branch reject manual folder deploys until you run `moin follow rm`.

## What moin reads from compose.yml

moin accepts plain Docker Compose files (`compose.yml`, `compose.yaml`, `docker-compose.yml`, or `docker-compose.yaml`).

The main service is the only service, the only built service, or the one named `web`. moin detects its port from `ports` or `expose`, then `PORT`, then Dockerfile `EXPOSE`, and finally `8080`.

Use `expose: ["8000"]` instead of published `ports: ["8000:8000"]`, which bypasses the proxy and HTTPS. If a port must be published, bind it to `127.0.0.1:8000:8000`.

Readiness uses the container `healthcheck` plus ten seconds without restarting. Named and bind-mounted `volumes` persist across deploys.

Privileged containers, Docker socket mounts, `moin-proxy`, and conflicting `aliases` or `hostname` entries are refused unless allowed in [Server config](/docs/config#mounts-and-server_access). Any `traefik.` labels are ignored.

## Deploy an image from your registry

```bash
moin app deploy --app my-app --server my-server --image ghcr.io/you/my-app:1.4
```

Run this from your app's git folder. moin pins images by content digest so a moved tag never breaks rollback. Without a `compose.yml`, the image runs as service `web`. Make sure the image matches your server's CPU (`linux/amd64` or `linux/arm64`).

### Private registries

```bash
moin registry add ghcr.io you --server my-server
moin registry --server my-server
moin registry rm ghcr.io --server my-server
```

Give a read-only token such as GitHub `read:packages`. moin prompts without echo or reads from stdin, storing it only in `/root/.docker/config.json` on the server.

## Deploy an image from your computer

```bash
moin app deploy --app my-app --server my-server --image my-app:dev
```

This requires local Docker. moin streams the image over SSH directly to the server with no registry needed.

## Deploy from CI

The server pulls updates on its own, so CI never receives an SSH key to your server.

```bash
moin follow add --repo git@github.com:you/my-app.git --branch main --app my-app --server my-server
```

moin creates a read-only deploy key at `/var/lib/moin/apps/<app>/deploy.key`. It uses `gh` to add the key on GitHub automatically, or prints the public key for you to paste.

The daemon polls over SSH every minute (https URLs convert to SSH, and embedded tokens are rejected). Failed deploys alert once and leave the previous version running. Check status with `moin follow` or stop with `moin follow rm --app my-app --server my-server`.

## Deploy after your tests pass

Follow a container tag instead of a branch so only green CI builds go live:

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

The server checks the tag digest every minute with a lightweight HEAD request and deploys only when it changes. Deploy once with `moin app deploy` first so `compose.yml` is stored.

## Every deploy

```bash
moin app history --app my-app --server my-server
moin app history v7 --app my-app --server my-server
```

History shows the deploy number, timestamp, origin (`computer`, `follow`, `catalog`, `rollback`, `apply`), state, duration, and commit or image. Passing `v7` prints its saved log (the last 1 MB). Add `--json` for scripts.

## Roll back

```bash
moin app rollback --app my-app --server my-server
moin app rollback --to v3 --app my-app --server my-server
```

Rollback re-deploys the pinned images of `v3` as a new deploy using your current env vars and domains. It restores code, not data. For data, see [Restore](/docs/backups#restore).

## Restart, stop, and start

```bash
moin app restart --app my-app --server my-server
moin app stop --app my-app --server my-server
moin app start --app my-app --server my-server
```

A stopped app stays stopped after reboots, keeps its data, and never triggers alerts.

## Pending changes

Changes to `env`, `domain`, and `password` save immediately without restarting your app. That lets you batch several edits before applying them cleanly.

Until you apply them, moin shows a pending-changes count in the CLI, the TUI, and `moin web`. Run `moin app restart --app my-app --server my-server` when you are ready for the live app to pick them up.

## Remove an app

```bash
moin app rm --app my-app --server my-server
```

This removes containers, images, deploys, env vars, domains, and follow keys. Volumes and backups stay so redeploying the same name finds your data. Pass `--yes` in scripts.

## Env vars

```bash
moin env --app my-app --server my-server
moin env set API_KEY --app my-app --server my-server
moin env set --file prod.env --app my-app --server my-server
moin env rm API_KEY --app my-app --server my-server
```

Values are prompted without echo or read from stdin. They are never passed as CLI arguments and never printed back.

moin stores them only on the server at `/var/lib/moin/apps/<app>/app.env` (root-only), so keep your own copy in a password manager.

You can set env vars before the first deploy. After deploy, `moin env set` and `moin env rm` save immediately without auto-restarting and show a pending-changes count until you run `moin app restart`.

In `compose.yml`, only services that reference `${NAME}` (or `- NAME`) receive that variable. Apps without a compose file and catalog main services receive all variables except `PORT` and `DATA_DIR`.

Avoid committing `.env` and relying on `env_file: .env`. Upload values with `moin env set --file .env` and reference them in `environment:`.

## Domains

Every app starts with an instant HTTPS address (`https://my-app.<ip>.sslip.io`, except behind NAT).

```bash
moin domain add my-app.example.com --app my-app --server my-server
moin domain --app my-app --server my-server
moin domain rm www.my-app.example.com --app my-app --server my-server
```

Point an A record (and AAAA for IPv6) at your server's IP. Adding both `example.com` and `www.example.com` redirects `www` to the apex domain. Use `--service api` to route a domain to another service.

Like env vars and passwords, domain changes save immediately without restarting your app and increment the pending-changes count until `moin app restart`.

## Several apps on one server

Apps are isolated on their own Docker networks by default. Join two apps on a shared private network when they need to talk:

```bash
moin network add shop --app shop-api --server my-server
moin network add shop --app shop-db --server my-server
```

`shop-api` can now reach `shop-db:5432` immediately without restarting. Use `--service worker` to attach another service (aliased as `<app>-<service>`).

```bash
moin network --server my-server
moin network rm shop --app shop-db --server my-server
```

Networks are per-server, never touch the proxy, and are created or deleted automatically with the first and last app. `external: true` networks in `compose.yml` are refused.

## Password

Put HTTP basic auth in front of staging or internal apps:

```bash
moin password set --app my-app --server my-server
moin password --app my-app --server my-server
moin password rm --app my-app --server my-server
```

The default user is `moin` (override with `--user ada`), stored only as a bcrypt hash. Password changes save immediately without auto-restarting and show in the pending-changes count until `moin app restart`.

Note that `Authorization` headers conflict with basic auth, and moin cloud treats `401` as up.

## Logs

```bash
moin app logs --app my-app --server my-server
moin app logs --app my-app --server my-server --follow
moin app logs --app my-app --server my-server --tail 1000
```

Logs rotate automatically at 3 × 10 MB per service. Use `--json` (without `--follow`) for structured output.

## Run a command

```bash
moin app exec --app my-app --server my-server -- bin/rails db:migrate
moin app exec --app my-app --server my-server --service db -- psql -U postgres
```

Commands run inside the container and pass through its exit code.

## Run it elsewhere

Export a standalone Docker Compose file with zero moin lock-in:

```bash
moin app compose --app my-app --server my-server > compose.yml
```

The export includes your services plus Traefik and routes, with no env values (`${NAME}` references stay intact). Copy your data volumes, add a `.env`, point DNS, and run `docker compose up -d` (Compose 2.23.1+).

For multiple apps on one host, keep one Traefik block and attach the other apps' `<app>_default` networks. Instant `sslip.io` addresses, basic-auth passwords, and moin networks stay on the old server, and Railpack-built images must be rebuilt or pushed to a registry.

## If it breaks

When a build fails, the previous deploy stays live. Read the full log with `moin app history v7 --app my-app --server my-server`.

When a container fails to start, the previous deploy restarts automatically and moin prints the failing logs. If port 80 is already taken, stop any pre-installed web server (`systemctl disable --now nginx`) and redeploy.

---
title: "Catalog"
nav: "Catalog"
description: "8 curated open-source developer apps (Umami, Plausible, GlitchTip, Uptime Kuma, listmonk, n8n, Ghost, Infisical) scaffolded as plain compose.yml and moin.yml with moin init --catalog."
group: "Docs"
order: 6
---

moin ships 8 curated open-source developer apps embedded directly inside the signed binary. `moin init --catalog <name>` writes a normal `compose.yml` and `moin.yml` into your folder. From then on it is your app like any other.

## Available apps

| Slug | App | What it does | Database |
| --- | --- | --- | --- |
| `umami` | **Umami** | Cookie-free website analytics | PostgreSQL |
| `plausible` | **Plausible** | Privacy-friendly web analytics (give it 4 GB RAM) | PostgreSQL + ClickHouse |
| `glitchtip` | **GlitchTip** | Sentry-compatible error tracking and uptime checks | PostgreSQL |
| `uptime-kuma` | **Uptime Kuma** | Self-hosted status pages and monitors | SQLite |
| `listmonk` | **listmonk** | High-throughput newsletters and mailing lists | PostgreSQL |
| `n8n` | **n8n** | Workflow automation with 400+ integrations | PostgreSQL |
| `ghost` | **Ghost** | Publishing, newsletters, and paid memberships | MySQL |
| `infisical` | **Infisical** | Team secrets management and audit log | PostgreSQL |

Inspect the list from your terminal or browse [/catalog](/catalog):

```bash
moin catalog
moin catalog --json
```

## Scaffold and deploy

Create a directory, initialize git, and scaffold `compose.yml` and `moin.yml` on your computer:

```bash
mkdir umami && cd umami && git init
moin init --catalog umami
```

`moin init --catalog <name>` writes both files locally and prints one line per secret the app needs. Each line makes a random value and sends it to your server. Edit `compose.yml` or `moin.yml` freely (for example, add `files: true` in `moin.yml` for Ghost media uploads, or pin a specific image version in `compose.yml`), then set secrets, commit, and deploy:

```bash
openssl rand -hex 32 | moin env set APP_SECRET --app umami --server prod-1
openssl rand -hex 32 | moin env set DB_PASSWORD --app umami --server prod-1
git add compose.yml moin.yml && git commit -m "add umami"
moin app deploy
```

When you change the first domain of an app later, also change its address in `compose.yml` (`${APP_URL:-https://...}`), so the links the app makes point to the new domain.

Because the scaffolded `compose.yml` uses standard official database images (or SQLite under `./data`), moin automatically detects every database and backs it up on your `moin.yml` schedule with daily restore checks.

## Update an app

Because catalog apps are standard `compose.yml` files in your git repository, updates work identically to any custom app:

1. Edit the image tag (or `${VERSION:-latest}` default) in `compose.yml`.
2. Commit the change in git.
3. Run `moin app deploy`.

When your server has an S3 bucket, moin backs up the database before switching containers, and rolls back cleanly if the new version fails to start. Nothing updates automatically behind your back.

## Add an app

Open an [issue](https://github.com/axadrn/moin/issues) before submitting a PR adding `catalog/<slug>/app.md`, `compose.yml`, and `logo.svg` (merged PRs earn a [year of moin cloud free](https://github.com/axadrn/moin/discussions/178)). Images must support both `linux/amd64` and `linux/arm64`, use `expose` instead of published host `ports`, and store state in an official database image or SQLite under `./data`.

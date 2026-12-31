---
title: "Catalog"
nav: "Catalog"
description: "51 open-source apps like Umami, n8n, Nextcloud, and Vaultwarden on your own Linux VPS. moin init --catalog writes a plain compose.yml and moin.yml."
group: "Docs"
order: 7
---

51 open-source apps, ready to run. `moin init --catalog <name>` writes a normal `compose.yml` and `moin.yml` into your folder. From then on it is your app like any other.

## Available apps

| Category | Apps |
| --- | --- |
| AI | [Ollama](/catalog/ollama), [Open WebUI](/catalog/open-webui) |
| Analytics | [Grafana](/catalog/grafana), [Metabase](/catalog/metabase), [Plausible](/catalog/plausible), [Umami](/catalog/umami) |
| Automation | [Activepieces](/catalog/activepieces), [n8n](/catalog/n8n) |
| Communication | [Chatwoot](/catalog/chatwoot), [Gotify](/catalog/gotify), [ntfy](/catalog/ntfy), [Rocket.Chat](/catalog/rocketchat) |
| Developer tools | [Appsmith](/catalog/appsmith), [Directus](/catalog/directus), [Gitea](/catalog/gitea), [GlitchTip](/catalog/glitchtip), [IT Tools](/catalog/it-tools) |
| Documents | [Docmost](/catalog/docmost), [DocuSeal](/catalog/docuseal), [Nextcloud](/catalog/nextcloud), [Outline](/catalog/outline), [Paperless-ngx](/catalog/paperless-ngx), [Stirling-PDF](/catalog/stirling-pdf), [Wiki.js](/catalog/wikijs) |
| Finance | [Actual Budget](/catalog/actual) |
| Marketing | [listmonk](/catalog/listmonk), [Postiz](/catalog/postiz), [Twenty](/catalog/twenty) |
| Media | [Audiobookshelf](/catalog/audiobookshelf), [Jellyfin](/catalog/jellyfin), [Navidrome](/catalog/navidrome) |
| Monitoring | [Gatus](/catalog/gatus), [Healthchecks](/catalog/healthchecks), [Uptime Kuma](/catalog/uptime-kuma) |
| Productivity | [Homepage](/catalog/homepage), [Kanboard](/catalog/kanboard), [linkding](/catalog/linkding), [Mealie](/catalog/mealie), [Memos](/catalog/memos), [NocoDB](/catalog/nocodb), [Rallly](/catalog/rallly), [Seafile](/catalog/seafile), [Trilium](/catalog/trilium), [Vikunja](/catalog/vikunja) |
| Reading | [FreshRSS](/catalog/freshrss), [Miniflux](/catalog/miniflux) |
| Security | [Infisical](/catalog/infisical), [PrivateBin](/catalog/privatebin), [Vaultwarden](/catalog/vaultwarden) |
| Websites | [Ghost](/catalog/ghost), [WordPress](/catalog/wordpress) |

See them in your terminal, in the **Catalog** tab of `moin` and `moin web`, or on [/catalog](/catalog):

```bash
moin catalog
moin catalog --json
```

## Scaffold and deploy

A catalog app is a folder in one of your git repos, with a `compose.yml` and a `moin.yml`. Run it inside that folder:

```bash
mkdir umami && cd umami
moin init --catalog umami
```

moin asks the rest, writes both files here, and prints one line per secret the app needs. Each line makes a random value and sends it to your server:

```bash
openssl rand -hex 32 | moin env set APP_SECRET --app umami --server prod-1
openssl rand -hex 32 | moin env set DB_PASSWORD --app umami --server prod-1
git add compose.yml moin.yml && git commit -m "add umami"
moin app deploy --app umami
```

You can put all your apps into one repo this way: make one folder per app and run `moin init --catalog <name>` inside each. See [Many apps in one repo](/docs/deploy#many-apps-in-one-repo).

When you change the first domain of an app later, also change its address in `compose.yml` (`${APP_URL:-https://...}` and, where it is there, `${APP_DOMAIN:-...}`), so the links the app makes point to the new domain.

Because the scaffolded `compose.yml` uses standard official database images (or SQLite under `./data`), moin automatically detects every database and backs it up on your `moin.yml` schedule with daily restore checks.

## Update an app

Because catalog apps are standard `compose.yml` files in your git repository, updates work identically to any custom app:

1. Edit the image tag (or `${VERSION:-latest}` default) in `compose.yml`.
2. Commit the change in git.
3. Run `moin app deploy`.

When your server has an S3 bucket, moin backs up the database before switching containers, and rolls back cleanly if the new version fails to start. Nothing updates automatically behind your back.

## Add an app

Open an [issue](https://github.com/axadrn/moin/issues) before submitting a PR adding `catalog/<slug>/app.md`, `compose.yml`, and `logo.svg` (merged PRs earn a [year of moin cloud free](https://github.com/axadrn/moin/discussions/178)). Images must support both `linux/amd64` and `linux/arm64`, use `expose` instead of published host `ports`, and store state in an official database image or SQLite under `./data`.

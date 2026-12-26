---
title: "Catalog"
nav: "Catalog"
description: "Open source apps like Umami, n8n, and Vaultwarden on your server in one command, with daily checked database backups, and opt-in file backups with moin backup files on."
group: "Docs"
order: 6
---

Ready-to-run open source apps (Umami, n8n, Open WebUI, Grafana, Nextcloud, Vaultwarden, Outline, Paperless-ngx, and more) shipped inside `moin` and signed with every release.

## Browse

```bash
moin catalog
```

Or browse [/catalog](/catalog), or deploy from the **Catalog** tab in `moin` and `moin web`.

## Deploy one

```bash
moin app deploy --app umami --server my-server --catalog umami
```

No folder or git repo needed. Pass `--domain stats.example.com` right away or run `moin domain add` later. Secrets are generated locally on the server; `APP_URL` and `APP_DOMAIN` track your domain automatically. Override settings with `moin env set` and `moin app restart`.

## Update one

Catalog apps track their image tag in `VERSION` (`latest` by default):

```bash
moin app update --app umami --server my-server
moin app update --app umami --server my-server --version 2.15.1
```

When the server has a bucket, moin backs up databases first and stops if backup fails. Failed updates roll back automatically. Nothing updates on its own.

## Add an app

Open an [issue](https://github.com/axadrn/moin/issues) with the app name and link, then open a PR adding `catalog/<app>/app.md` and `compose.yml` (merged PRs earn a [free year of moin cloud](https://github.com/axadrn/moin/discussions/178)). Images must support `amd64` and `arm64`, with an official database service or SQLite under `./data`.

---
title: "Catalog"
nav: "Catalog"
description: "Open source apps like Umami, n8n, and Vaultwarden on your server in one command, with daily checked backups."
group: "Docs"
order: 6
---

The catalog bundles ready-to-run open source apps—Umami, n8n, Open WebUI, Grafana, Nextcloud, Vaultwarden, Outline, Paperless-ngx, and more. Every catalog file ships inside `moin`, signed with each release.

## Browse

```bash
moin catalog
```

You can also browse one page per app at [/catalog](/catalog), or deploy straight from the Catalog tab in `moin` or `moin web`.

## Deploy one

```bash
moin app deploy --app umami --server my-server --catalog umami
```

No folder or git repository is needed. Pass `--domain stats.example.com` to attach a domain right away, or run `moin domain add` later.

The server generates every secret (such as database passwords) locally so they never leave the server. `APP_URL` and `APP_DOMAIN` follow your domain automatically unless you override them.

Catalog apps behave like any other app with logs, env vars, domains, rollback, backups, and daily restore checks. Change any default setting with `moin env set`, such as `ENABLE_USER_REGISTRATION` to `false` on GlitchTip.

## Update one

Each catalog app tracks its image tag in `VERSION` (`latest` by default).

```bash
moin app update --app umami --server my-server
moin app update --app umami --server my-server --version 2.15.1
```

moin backs up the databases first and stops if the backup fails. If the update fails to start, the previous version rolls back automatically. moin never updates apps on its own.

## Add an app

Open an [issue](https://github.com/axadrn/moin/issues) with the app's name and link. After a yes, send a pull request adding `catalog/<app>/app.md` and `compose.yml`. A merged PR earns a [year of moin cloud free](https://github.com/axadrn/moin/discussions/178).

Images must support `amd64` and `arm64`, with databases running as their own official service (Postgres, MySQL, MariaDB, MongoDB, or ClickHouse) or SQLite under `./data`.

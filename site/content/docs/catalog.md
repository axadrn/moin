---
title: "Catalog"
description: "Open source apps like Umami and n8n and Vaultwarden on your server with one command. With backups and the daily restore check."
group: "Apps"
order: 2
---

The catalog holds open source apps, ready to run. Umami, n8n, Open WebUI, Grafana, Nextcloud, Vaultwarden, Outline, Paperless-ngx and more.

## See what is in it

```bash
moin catalog
```

Or browse it on the site: [/catalog](/catalog), one page per app.

## Deploy one

```bash
moin app deploy --app umami --server my-server --catalog umami
```

You need no folder and no code. `--app` names the app, here `umami`. For a second one, or another name, use `--app stats`.

Give it its domain right away:

```bash
moin app deploy --app umami --server my-server --catalog umami --domain stats.example.com
```

The app knows its own address from the first start: in `APP_URL` and `APP_DOMAIN`. Without a domain that is its instant address. Add one later with `moin domain add`, and the address follows it, unless you set it yourself.

- The server makes every secret the app needs, like its database password. They never leave the server.
- Some apps have a first sign-in, such as an admin password. The app's page in the catalog says how.
- Its compose file comes with moin itself, so it is signed with each release.

## Like any app

A catalog app is an ordinary app. Logs, env vars, domains, rollback, backups and the daily restore check all work the same. Its main service gets every env var, like the SMTP settings some apps need.

The fixed settings in its compose file, all but `PORT`, are only defaults. `moin env set` changes one: `moin env set ENABLE_USER_REGISTRATION --app glitchtip --server my-server`, then `false`, closes sign-ups after your first account.

```bash
moin domain add stats.example.com --app umami --server my-server
moin app logs --app umami --server my-server
```

## Update one

A catalog app runs the version in its env var `VERSION`, `latest` at first. `moin app` shows it.

```bash
moin app update --app umami --server my-server
moin app update --app umami --server my-server --version 2.15.1
```

`moin app update --app umami --server my-server` fetches the newest images of that version and starts them, after a backup of the databases. If that backup fails, the update stops before anything changes. `--version` sets a new one first. If the update fails, the version stays as it was and the old deploy runs again. Only you update it: moin never does it by itself.

## Add an app

Missing one? Open an [issue](https://github.com/axadrn/moin/issues) with its name and link. After a yes in the issue, send a pull request. A merged pull request earns a [year of moin cloud free](https://github.com/axadrn/moin/discussions/178). An app is one folder, `catalog/<app>`, with two files: `app.md` says what the app is, `compose.yml` runs it. A test checks the rules. Look at any folder in [catalog/](https://github.com/axadrn/moin/tree/main/catalog) to start.

Its image must run on `amd64` and `arm64`. Its database is its own service in the same compose file. It runs the official image of Postgres, MySQL, MariaDB, MongoDB or ClickHouse. Or it is SQLite under `./data`. Then moin can back it up. A database inside the app's own container gets no backups.

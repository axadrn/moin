---
title: "How to deploy a Go SaaS with Goilerplate and SQLite to your own server"
nav: "Go + SQLite"
description: "From goilerplate new to a live Go app with login, billing and HTTPS. SQLite in a volume. Backed up every hour. Checked every day."
group: "Guides"
order: 6
section: "Starters"
date: "2026-12-18"
---

You need a server set up with [Get started](/docs/getting-started).

## 1. Make the app

```bash
go install github.com/axadrn/goilerplate/v4/cmd/goilerplate@latest
goilerplate new
cd my-app
```

Pick SQLite. [Goilerplate](https://goilerplate.com) ships a `Dockerfile`, a `compose.yml` keeping `./data` outside each deploy, and an initial commit. (On projects older than v4.2.1, run `goilerplate update`.)

## 2. Set the values

```bash
cp .env.example .env.production.local
```

Fill in `APP_ENV=production`, `APP_URL=https://my-app.example.com`, SMTP, and payment keys, then upload:

```bash
moin env set --file .env.production.local --app my-app --server my-server
```

## 3. Deploy

```bash
moin app deploy --app my-app --server my-server
moin domain add my-app.example.com --app my-app --server my-server
moin app restart --app my-app --server my-server
```

`moin domain add` saves the domain without restarting your app, and `moin app restart` applies it. Point DNS for `my-app.example.com` at your server. The first start creates `data/app.db` and runs migrations.

Updates, logs, and rollback: [Deploy](/docs/deploy). Hourly backups and daily restore checks: [Backups](/docs/backups).

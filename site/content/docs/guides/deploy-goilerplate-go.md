---
title: "How to deploy a Go SaaS with Goilerplate and SQLite to your own server"
description: "From goilerplate new to a live Go app with login, billing and HTTPS. SQLite in a volume. Backed up every day."
group: "Guides"
section: "Starters"
date: "2026-12-18"
---

[Goilerplate](https://goilerplate.com) makes a Go SaaS on your computer: login, billing, emails and an admin. With SQLite, its data is one file.

You need a server with moin on it. [Get started](/docs/getting-started) sets one up in about two minutes.

## 1. Make the app

Goilerplate's own CLI:

```bash
go install github.com/axadrn/goilerplate/v4/cmd/goilerplate@latest
goilerplate new
cd my-app
```

Pick SQLite when it asks. The folder is a git repository with a first commit already.

It brings a `Dockerfile` and a `compose.yml`. The compose file keeps `./data`, where the database lives, outside each deploy. It hands every setting of `.env.example` to the app. The server builds from them.

Made your app before goilerplate v4.2.1? Its `compose.yml` passes no settings. `goilerplate update` brings the new one.

## 2. Set the values

Copy the settings into a file git ignores, and fill in the production values:

```bash
cp .env.example .env.production.local
```

- `APP_ENV=production`.
- `APP_URL=https://my-app.example.com`, your own domain.
- Your mail server and your payment keys.

Then send them to the server:

```bash
moin env set --file .env.production.local --app my-app --server my-server
```

moin shows the names, never a value. Keep a copy of the file in your password manager.

## 3. Deploy

```bash
moin app deploy --app my-app --server my-server
moin domain add my-app.example.com --app my-app --server my-server
```

```text
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
```

Point the DNS record of `my-app.example.com` to the server. Its certificate comes by itself.

## What you have

- Your SaaS on HTTPS, at the address in `APP_URL`. The first start makes `data/app.db` and runs the migrations.
- One SQLite file, found by moin on its own. Give the server a bucket once, and it is backed up every hour and one backup is restored every day: `moin backup set --server my-server --bucket backups`. [Backups](/docs/backups)
- The next deploy is the same command. A bad one goes back with `moin app rollback --app my-app --server my-server`.

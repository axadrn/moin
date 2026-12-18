---
title: "How to deploy a SvelteKit app with SQLite to your own server"
description: "From sv create to a live app with HTTPS. Drizzle and SQLite in a volume. Backed up every day. One script and one env var."
group: "Starters"
date: "2026-12-18"
---

SvelteKit's own CLI adds Drizzle with SQLite in one command. On your server, the database file must live where a new deploy finds it again.

You need a server with moin on it. [Get started](/docs/getting-started) sets one up in about two minutes.

## 1. Make the app

Svelte's own CLI:

```bash
npx sv create my-app
cd my-app
npx sv add drizzle="database:sqlite+client:better-sqlite3"
git init
```

You write no `Dockerfile`. The server builds the app with [Railpack](https://railpack.com). It sees `adapter-auto`, builds a Node server, and starts it with `node build`. That server listens on the port moin gives it, in `PORT`.

## 2. Make the tables on start

Drizzle makes its tables with `drizzle-kit push`. Let the server do that on each start, with a `start` script:

```bash
npm pkg set scripts.start="drizzle-kit push --force && node build"
```

- `push` makes the file and its tables, and changes them to match your schema.
- `--force` answers its questions, as nobody is there to type. It also says yes to a change that drops data, and drops every table your schema does not name. Check a schema change on your computer first.

Commit it:

```bash
git add -A
git commit -m "Deploy with moin"
```

## 3. Point the database at the data folder

moin keeps `/data` for the app, outside each deploy. Its path is also in `DATA_DIR`.

```bash
echo /data/local.db | moin env set DATABASE_URL --app my-app --server my-server
```

Forms that post to your app need one more thing. SvelteKit checks where a form came from, and behind moin's proxy it must read that from the proxy's headers:

```bash
echo x-forwarded-proto | moin env set PROTOCOL_HEADER --app my-app --server my-server
echo x-forwarded-host | moin env set HOST_HEADER --app my-app --server my-server
```

## 4. Deploy

```bash
moin app deploy --app my-app --server my-server
```

```text
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
```

## What you have

- Your app on HTTPS, at an address that needs no DNS. Your own domain: `moin domain add my-app.example.com --app my-app --server my-server`.
- One SQLite file, found by moin on its own. Give the server a bucket once, and it is backed up every hour and one backup is restored every day: `moin backup set --server my-server --bucket backups`. [Backups](/docs/backups)
- The next deploy is the same command. A bad one goes back with `moin app rollback --app my-app --server my-server`.

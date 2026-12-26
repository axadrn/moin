---
title: "How to deploy a SvelteKit app with SQLite to your own server"
nav: "SvelteKit + SQLite"
description: "From sv create to a live app with HTTPS. Drizzle and SQLite in a volume. Backed up every hour. Checked every day. Migrations in git, applied on start."
group: "Guides"
order: 5
section: "Starters"
date: "2026-12-18"
---

You need a server set up with [Get started](/docs/getting-started).

## 1. Make the app

```bash
npx sv create my-app
cd my-app
npx sv add drizzle="database:sqlite+client:better-sqlite3"
git init
```

[Railpack](https://railpack.com) detects `adapter-auto`, builds a Node server, and runs `node build` on `PORT`.

## 2. Run migrations

```bash
npm run db:generate
npm pkg set scripts.start="drizzle-kit migrate && node build"
git add -A
git commit -m "Deploy with moin"
```

Later schema changes are `npm run db:generate`, commit, deploy.

## 3. Set the values

```bash
echo /data/local.db | moin env set DATABASE_URL --app my-app --server my-server
echo x-forwarded-proto | moin env set PROTOCOL_HEADER --app my-app --server my-server
echo x-forwarded-host | moin env set HOST_HEADER --app my-app --server my-server
```

`PROTOCOL_HEADER` and `HOST_HEADER` let SvelteKit accept form POSTs behind moin's proxy.

## 4. Deploy

```bash
moin app deploy --app my-app --server my-server
```

```text
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
```

## Next

- **Add a domain:** [Domains](/docs/deploy#domains)
- **Go back a version:** [Roll back](/docs/deploy#roll-back) and [Logs](/docs/deploy#logs)
- **See your backups:** Hourly backups and daily restore checks for `/data/local.db`. See [Backups](/docs/backups).

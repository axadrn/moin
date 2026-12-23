---
title: "How to deploy a Next.js app to your own server"
description: "From create-next-app to a live app with HTTPS on your own server. No Dockerfile. No change to your code. One command."
group: "Guides"
section: "Starters"
date: "2026-12-18"
---

A Next.js app runs on any server with Node. `next start` is the whole production server.

You need a server with moin on it. [Get started](/docs/getting-started) sets one up in about two minutes.

## 1. Make the app

Next.js' own command:

```bash
npx create-next-app@latest my-app --yes
cd my-app
```

The folder is a git repository with a first commit already.

## 2. Nothing to change

You write no `Dockerfile`. The server builds the app with [Railpack](https://railpack.com): `npm run build`, then `npm start`. `next start` listens on the port moin gives it, in `PORT`.

## 3. Deploy

```bash
moin app deploy --app my-app --server my-server
```

```text
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
```

## What you have

- Your app on HTTPS, at an address that needs no DNS. Your own domain: `moin domain add my-app.example.com --app my-app --server my-server`.
- Server components, API routes and image resizing, all on your server.
- No database, so nothing to back up. Add one later, and moin finds it on its own. [Backups](/docs/backups)
- The next deploy is the same command. A bad one goes back with `moin app rollback --app my-app --server my-server`.

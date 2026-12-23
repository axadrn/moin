---
title: "How to deploy an Astro site to your own server"
description: "From npm create astro to a live site with HTTPS on your own server. No Dockerfile. No change to your code. One command."
group: "Guides"
section: "Starters"
date: "2026-12-18"
---

An Astro site builds to plain files by default. A small web server in front of them is all it needs.

You need a server with moin on it. [Get started](/docs/getting-started) sets one up in about two minutes.

## 1. Make the site

Astro's own command:

```bash
npm create astro@latest my-app
cd my-app
```

Say yes when it asks to make a git repository. It makes the first commit too.

## 2. Nothing to change

You write no `Dockerfile`. The server builds the site with [Railpack](https://railpack.com): `npm run build`, then Caddy serves `dist/` on the port moin gives it, in `PORT`.

## 3. Deploy

```bash
moin app deploy --app my-app --server my-server
```

```text
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
```

## What you have

- Your site on HTTPS, at an address that needs no DNS. Your own domain: `moin domain add my-app.example.com --app my-app --server my-server`.
- No database, so nothing to back up.
- The next deploy is the same command. A bad one goes back with `moin app rollback --app my-app --server my-server`.

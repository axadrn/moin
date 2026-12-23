---
title: "How to deploy an Astro site to your own server"
nav: "Astro"
description: "From npm create astro to a live site with HTTPS on your own server. No Dockerfile. No change to your code. One command."
group: "Guides"
order: 7
section: "Starters"
date: "2026-12-18"
---

An Astro site builds to static files and needs no `Dockerfile`. You need a server set up with [Get started](/docs/getting-started).

## 1. Make the site

```bash
npm create astro@latest my-app
cd my-app
```

Say yes when it asks to make a git repository (with the first commit).

## 2. Deploy

[Railpack](https://railpack.com) runs `npm run build` and serves `dist/` with Caddy on `PORT`.

```bash
moin app deploy --app my-app --server my-server
```

```text
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
```

Add a custom domain, roll back, or update anytime: [Deploy](/docs/deploy).

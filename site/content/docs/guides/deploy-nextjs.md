---
title: "How to deploy a Next.js app to your own server"
nav: "Next.js"
description: "From create-next-app to a live app with HTTPS on your own server. No Dockerfile. No change to your code. One command."
group: "Guides"
order: 6
section: "Starters"
date: "2026-12-18"
---

Next.js runs on any server with Node and needs no `Dockerfile`. You need a server set up with [Get started](/docs/getting-started).

## 1. Make the app

```bash
npx create-next-app@latest my-app --yes
cd my-app
```

`create-next-app` initializes git with the first commit.

## 2. Deploy

[Railpack](https://railpack.com) runs `npm run build`, then `npm start` on `PORT`.

```bash
moin app deploy --app my-app --server my-server
```

```text
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
```

Custom domains, rollback, and logs: [Deploy](/docs/deploy). Add a database later and moin backs it up automatically: [Backups](/docs/backups).

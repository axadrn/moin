---
title: "How to deploy a Rails app with SQLite to your own server"
nav: "Rails + SQLite"
description: "From rails new to a live app with HTTPS. SQLite in a volume. Backed up every hour. Checked every day. One small compose.yml and one command."
group: "Guides"
order: 2
section: "Starters"
date: "2026-12-18"
---

Rails 8 keeps its app, cache, queue, and cable SQLite files in `storage/`. Mount that folder so every deploy keeps your data. You need a server set up with [Get started](/docs/getting-started).

## 1. Make the app

```bash
rails new my-app
cd my-app
bundle remove kamal
```

Rails already ships a production `Dockerfile`. Removing `kamal` drops an unused gem the build doesn't need.

## 2. Keep your data

Add `compose.yml` next to `Dockerfile`:

```yaml
services:
  web:
    build: .
    expose: ["80"]
    environment:
      RAILS_MASTER_KEY: ${RAILS_MASTER_KEY}
    volumes:
      - ./data:/rails/storage
```

```bash
git add -A
git commit -m "Deploy with moin"
```

## 3. Set the key

```bash
moin env set RAILS_MASTER_KEY --app my-app --server my-server < config/master.key
```

## 4. Deploy

```bash
moin app deploy --app my-app --server my-server
```

```text
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
```

On first start, Rails runs `bin/rails db:prepare` and `/up` answers green.

## Next

- **Add a domain:** [Domains](/docs/deploy#domains)
- **Go back a version:** [Roll back](/docs/deploy#roll-back) and [Logs](/docs/deploy#logs)
- **See your backups:** Hourly backups and daily restore checks for all four SQLite files. See [Backups](/docs/backups).

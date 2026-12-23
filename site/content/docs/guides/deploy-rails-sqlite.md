---
title: "How to deploy a Rails app with SQLite to your own server"
description: "From rails new to a live app with HTTPS. SQLite in a volume. Backed up every day. One small compose.yml and one command."
group: "Guides"
section: "Starters"
date: "2026-12-18"
---

Rails 8 runs well on SQLite. The app, the cache, the queue and Action Cable each get a file in `storage/`. Keep that folder, and you keep your data.

You need a server with moin on it. [Get started](/docs/getting-started) sets one up in about two minutes.

## 1. Make the app

Rails' own command:

```bash
rails new my-app
cd my-app
bundle remove kamal
```

moin deploys the app, so Kamal can go. Kept, it pulls in a gem the `Dockerfile` can't build. Rails brings that `Dockerfile` for production. The server builds from it. Your computer needs no Docker.

## 2. Keep storage/ and pass the master key

Rails keeps every SQLite file in `storage/`. Put a `compose.yml` next to the `Dockerfile`:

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

- `./data` lives on the server, outside each deploy. A new deploy finds the same databases.
- Port 80 is Thruster, which the `Dockerfile` starts in front of Puma.
- `RAILS_MASTER_KEY` opens your credentials. It comes from the app's env, never from git.

Commit it:

```bash
git add -A
git commit -m "Deploy with moin"
```

## 3. Set the master key

The key is in `config/master.key`, which git ignores. Send it to the server:

```bash
moin env set RAILS_MASTER_KEY --app my-app --server my-server < config/master.key
```

moin never prints it. It lives on the server, readable only by root.

## 4. Deploy

```bash
moin app deploy --app my-app --server my-server
```

```text
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
```

The container runs `bin/rails db:prepare` on start. It makes the four databases in `storage/`.

## What you have

- Your app on HTTPS, at an address that needs no DNS. Your own domain: `moin domain add my-app.example.com --app my-app --server my-server`.
- A new app has no home page in production. `/up` answers green. Your first `bin/rails generate scaffold` gives it pages.
- Four SQLite files, found by moin on its own. Give the server a bucket once, and they are backed up every hour and one backup is restored every day: `moin backup set --server my-server --bucket backups`. [Backups](/docs/backups)
- The next deploy is the same command. A bad one goes back with `moin app rollback --app my-app --server my-server`.

---
title: "How to deploy a Go SaaS with Goilerplate and SQLite to your own server"
description: "From goilerplate new to a live Go app with login, billing and HTTPS. SQLite in a volume. Backed up every day."
group: "Starters"
date: "2026-12-18"
---

[Goilerplate](https://goilerplate.com) makes a Go SaaS on your laptop: login, billing, emails and an admin. With SQLite, its data is one file.

You need a server with moin on it. [Get started](/docs/getting-started) sets one up in about two minutes.

## 1. Make the app

Goilerplate's own CLI:

```bash
go install github.com/axadrn/goilerplate/v4/cmd/goilerplate@latest
goilerplate new
cd my-app
```

Pick SQLite when it asks. The folder is a git repository with a first commit already.

It brings a `Dockerfile` and a `compose.yml`. The compose file keeps `./data`, where the database lives, outside each deploy. The server builds from them.

## 2. Name the settings the app reads

In production the app needs its address, its mail server and your payment keys. Your own `compose.yml` gets only the env it names, as in plain Docker Compose. Name them in `compose.yml`. For the default stack, SMTP and Stripe:

```yaml
services:
  web:
    build: .
    expose: ["8090"]
    environment:
      - APP_URL
      - ADMIN_EMAILS
      - EMAIL_FROM
      - SMTP_HOST
      - SMTP_USERNAME
      - SMTP_PASSWORD
      - STRIPE_SECRET_KEY
      - STRIPE_WEBHOOK_SECRET
      - STRIPE_PRICE_ID_PRO_MONTHLY
      - STRIPE_PRICE_ID_PRO_YEARLY
      - STRIPE_PRICE_ID_ENTERPRISE_MONTHLY
      - STRIPE_PRICE_ID_ENTERPRISE_YEARLY
    volumes:
      - ./data:/app/data
```

Picked other options? `.env.example` lists every setting of your stack.

Commit it:

```bash
git add -A
git commit -m "Deploy with moin"
```

## 3. Set the values

Put the production values in a file that git ignores, like `prod.env`, with `APP_URL=https://my-app.example.com`. Then send them:

```bash
moin env set --file prod.env --app my-app --server my-server
```

moin shows the names, never a value. Keep your copy of the file in your password manager, not in the folder.

## 4. Deploy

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
- One SQLite file, found by moin on its own. Give the server a bucket once, and it is copied every hour and one copy is restored every day: `moin backup set --server my-server --bucket backups`. [Backups](/docs/backups)
- The next release is the same command. A bad one goes back with `moin app rollback --app my-app --server my-server`.

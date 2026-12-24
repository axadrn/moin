---
title: "Introduction"
nav: "Introduction"
description: "Step-by-step guides to deploy real frameworks on your own server with the same three steps and automated database backups."
group: "Guides"
order: 0
---

Every guide here deploys a real framework on your own server with the same three steps and automated database backups. No vendor lock-in, no dashboard holding your keys, and automatic HTTPS out of the box.

## The same three steps

1. **Add your server** once with `moin server add`.
2. **Create or open your app** in a git repository.
3. **Deploy** with `moin app deploy --app my-app --server my-server`.

moin detects your framework or `compose.yml`, builds on your server, issues HTTPS certificates, and backs up any SQLite, Postgres, MySQL, MariaDB, MongoDB, or ClickHouse database it finds.

## Framework guides

- [Next.js](/docs/guides/deploy-nextjs): from `create-next-app` to live HTTPS with no Dockerfile.
- [Astro](/docs/guides/deploy-astro): deploy an Astro site in one command.
- [SvelteKit + SQLite](/docs/guides/deploy-sveltekit-sqlite): Drizzle and SQLite in a persistent volume with migrations and daily backups.
- [Go + SQLite](/docs/guides/deploy-goilerplate-go): deploy a Go SaaS app with SQLite and automatic HTTPS.
- [Rails + SQLite](/docs/guides/deploy-rails-sqlite): a Rails app backed by SQLite with a small `compose.yml`.
- [Django + SQLite](/docs/guides/deploy-django-sqlite): five lines of settings and automated daily SQLite backups.
- [Laravel + SQLite](/docs/guides/deploy-laravel-sqlite): deploy Laravel with SQLite and no hand-written Dockerfile.
- [Docker Compose](/docs/guides/deploy-docker-compose-vps-https): bring your own `compose.yml` to a VPS with HTTPS.

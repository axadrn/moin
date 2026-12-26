---
title: "Introduction"
nav: "Introduction"
description: "Pick your framework. Copy the commands. Your app is live."
group: "Guides"
order: 0
---

Every guide starts with a server set up in [Get started](/docs/getting-started). From your app's git folder, `moin app deploy` builds on your server and sets up HTTPS. With a bucket connected, moin also backs up any SQLite, Postgres, MySQL, MariaDB, MongoDB, or ClickHouse database it finds.

Your code and keys stay on your computer and your server.

## Starters

- [Next.js](/docs/guides/deploy-nextjs): from `create-next-app` to live HTTPS with no Dockerfile.
- [Astro](/docs/guides/deploy-astro): deploy an Astro site in one command.
- [SvelteKit + SQLite](/docs/guides/deploy-sveltekit-sqlite): Drizzle and SQLite in a volume with migrations and hourly backups.
- [Go + SQLite](/docs/guides/deploy-goilerplate-go): deploy a Go SaaS app with SQLite and automatic HTTPS.
- [Rails + SQLite](/docs/guides/deploy-rails-sqlite): a Rails app backed by SQLite with a small `compose.yml`.
- [Django + SQLite](/docs/guides/deploy-django-sqlite): five lines of settings and hourly SQLite backups.
- [Laravel + SQLite](/docs/guides/deploy-laravel-sqlite): deploy Laravel with SQLite and no hand-written Dockerfile.

## Docker Compose

- [Docker Compose](/docs/guides/deploy-docker-compose-vps-https): bring your own `compose.yml` to a VPS with HTTPS.

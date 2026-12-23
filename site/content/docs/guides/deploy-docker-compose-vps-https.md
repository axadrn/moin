---
title: "How to deploy a Docker Compose app to a VPS with HTTPS"
nav: "Docker Compose"
description: "From a fresh VPS to your app live on HTTPS. Step by step. Docker. Your compose.yml. Caddy for certificates. Updates."
group: "Guides"
order: 3
section: "Deploy"
date: "2026-11-25"
---

Your app runs with `docker compose up` on your computer. The same file can run it on a server for a few dollars a month. Here is the whole way, with nothing hidden.

## 1. Get a server

Any VPS with Ubuntu or Debian works. For one small app, 2 GB of memory is enough. Hetzner, DigitalOcean, Vultr: pick one close to your users.

Add your SSH key when you create it. Then:

```bash
ssh root@203.0.113.9
```

## 2. Install Docker

Docker's own script installs Docker and the compose plugin:

```bash
curl -fsSL https://get.docker.com | sh
docker compose version
```

## 3. Bring your app

Copy your compose file to the server:

```bash
scp compose.yml root@203.0.113.9:/opt/my-app/
```

Secrets go next to it in a `.env` file, never in the repo. Compose reads `.env` by itself.

## 4. Add HTTPS

[Caddy](https://caddyserver.com) gets certificates from Let's Encrypt on its own and renews them. Add it to your compose file:

```yaml
services:
  app:
    image: ghcr.io/acme/my-app:1.4.2
    env_file: .env

  caddy:
    image: caddy:2
    ports:
      - "80:80"
      - "443:443"
    volumes:
      - ./Caddyfile:/etc/caddy/Caddyfile
      - caddy-data:/data

volumes:
  caddy-data:
```

And a `Caddyfile` next to it:

```
my-app.example.com {
  reverse_proxy app:8080
}
```

Point the DNS record of `my-app.example.com` to the server's IP. Caddy reaches the app by its service name. The app itself publishes no port.

## 5. Start it

```bash
cd /opt/my-app
docker compose up -d
docker compose logs -f
```

Open `https://my-app.example.com`. Done.

## 6. Update it

Change the image tag in `compose.yml`, then:

```bash
docker compose pull
docker compose up -d
```

Pin a version like `1.4.2` instead of `latest`. Then you know what runs, and going back is changing one line.

## What this does not do yet

This is a real deploy, and many apps run like this for years. But it leaves a few things to you:

- **Backups.** The database lives on one disk. See [How to back up Postgres and SQLite in Docker and test the restore](/docs/guides/postgres-sqlite-docker-backup-restore).
- **Security.** Port 22 is open to the world. See [How to run a VPS with no open ports](/docs/guides/vps-no-open-ports).
- **Knowing it is down.** Nothing tells you when the app stops answering.
- **Going back.** If `1.4.3` breaks, you SSH in and fix it by hand.

## How moin does it

[moin](/) takes the same `compose.yml` and does the rest with one command, `moin app deploy --app my-app --server my-server`: HTTPS from the first deploy, backups of SQLite, Postgres, MySQL and more with a check every day that a backup restores, moin cloud, which tells you when the server is gone, and rollback to an earlier deploy.

[Get started](/docs/getting-started) takes a fresh server to a live app in about two minutes.

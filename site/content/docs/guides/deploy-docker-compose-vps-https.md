---
title: "How to deploy a Docker Compose app to a VPS with HTTPS"
nav: "Docker Compose"
description: "From a fresh VPS to your app live on HTTPS. Step by step. Docker. Your compose.yml. Caddy for certificates. Updates."
group: "Guides"
order: 8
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

On the server, Docker's own script installs Docker and the compose plugin:

```bash
curl -fsSL https://get.docker.com | sh
docker compose version
exit
```

## 3. Write your files

Back on your computer, put three files in a folder: `compose.yml`, `Caddyfile`, and `.env`.

[Caddy](https://caddyserver.com) gets certificates from Let's Encrypt on its own and renews them. Add it next to your app in `compose.yml`:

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

Write `Caddyfile` next to it:

```
my-app.example.com {
  reverse_proxy app:8080
}
```

Put your secrets in `.env` next to them, never in git. Compose reads `.env` by itself.

Point the DNS record of `my-app.example.com` to `203.0.113.9`. Caddy reaches the app by its service name. The app itself publishes no port.

## 4. Copy them over

Create `/opt/my-app` on the server and copy all three files into it:

```bash
ssh root@203.0.113.9 mkdir -p /opt/my-app
scp compose.yml Caddyfile .env root@203.0.113.9:/opt/my-app/
```

## 5. Start it

Log back into the server and start Compose:

```bash
ssh root@203.0.113.9
cd /opt/my-app
docker compose up -d
docker compose logs -f
```

Open `https://my-app.example.com`. Done.

## 6. Update it

On the server, in `/opt/my-app`, change the image tag in `compose.yml`, then:

```bash
docker compose pull
docker compose up -d
```

Pin a version like `1.4.2` instead of `latest`. Then you know what runs, and going back is changing one line.

## What is missing

This is a real deploy, and many apps run like this for years. But it leaves a few things to you:

- **Backups.** The database lives on one disk. See [Backups](/docs/backups).
- **Security.** Port 22 is open to the world. See [No open ports](/docs/security#no-open-ports).
- **Knowing it is down.** Nothing tells you when the app stops answering.
- **Going back.** If `1.4.3` breaks, you SSH in and fix it by hand.

## With moin

With [moin](/), your `compose.yml` gets smaller:

1. Remove the `caddy` service and rename `app` to `web`.
2. List your secret names under `environment:` instead of `env_file`.
3. Commit `compose.yml` with `git init && git add compose.yml && git commit -m "Deploy with moin"`.
4. Send your secret values once with `moin env set --file .env --app my-app --server my-server`.
5. Deploy with `moin app deploy --app my-app --server my-server`.

moin handles the rest:

- Automatic HTTPS from the first deploy.
- Once you connect a bucket: hourly encrypted backups of SQLite, Postgres, MySQL, MariaDB, MongoDB, and ClickHouse, restored and checked every day.
- `moin cloud` alerts when a server goes silent or a domain stops answering.
- One-command rollback to any earlier deploy.

[Get started](/docs/getting-started) takes a fresh server to a live app in about two minutes.

---
title: "Server config"
nav: "Config"
description: "/etc/moin/config.yml key by key: name, cloud, alerts, bucket, backup_key, backups, mounts, server_access, security."
group: "Docs"
order: 10
---

Each server has one root-only config file: `/etc/moin/config.yml`. Commands edit it for you and preserve your comments. Only `mounts` and `server_access` are edited by hand.

| Command | Writes |
| --- | --- |
| `moin server add` | `name` |
| `moin cloud connect` / `disconnect` | `cloud` |
| `moin alert add` / `rm` | `alerts` |
| `moin backup set --bucket` | `bucket` |
| `moin backup set --new-key` / `confirm` | `backup_key` |
| `moin backup set --app … --every` | `backups` |
| `moin server secure` / `moin daemon unlock` | `security` |

## Every key

```yaml
name: my-server

cloud:
  url: https://cloud.moin.run
  token: <server-token>

alerts:
  - kind: telegram
    token: <bot-token>
    chat_id: <chat-id>
  - kind: slack          # slack, discord, or webhook
    url: https://hooks.slack.com/services/<hook>
  - kind: webhook
    url: https://hooks.example.com/moin
    secret: <signing-secret>
  - kind: email          # requires STARTTLS or TLS
    to: ada@example.com
    smtp: smtp.example.com:587
    user: alerts@example.com
    password: <smtp-password>

bucket:
  endpoint: https://s3.example.com   # omit for AWS S3
  region: auto                       # default: us-east-1
  bucket: backups
  path: moin                         # optional prefix
  access_key: <access-key>
  secret_key: <secret-key>
  locked: true                       # written automatically on check

backup_key:
  public: age1pq1…
  confirmed: true

backups:
  apps:
    my-app:
      every: 15m   # default 1h, min 5m
      keep: 30d    # default 7d, min 1d

mounts:
  - /mnt/media

server_access: false

security:
  ssh_on_tailscale: true
  firewall: true
  tunnel_token: <token>
```

## Rules

- Every key is optional; unknown keys fail validation so typos never slip past.
- Changes apply within a minute without restarting `moin-daemon`.
- While the file is invalid, the last good config stays active and the daemon alerts `the config has a mistake`.

## backups

Schedule per app using `m`, `h`, or `d` units. Default is `every: 1h` (min `5m`) and `keep: 7d` (min `1d`). The 3 newest backups and the last checked backup always stay. [How often](/docs/backups#how-often)

## bucket

`bucket`, `access_key`, and `secret_key` are required. Omit `endpoint` for AWS S3; Cloudflare R2 uses `region: auto`. `locked` is updated automatically by `moin backup set --bucket` and `moin backup`. [Lock your bucket](/docs/backups#lock-your-bucket)

## backup_key

Stores only the public half (`age1pq1…`) of your post-quantum backup key plus `confirmed`. The private half never sits on the server. [Your backup key](/docs/backups#your-backup-key)

## mounts and server_access

- `mounts`: extra host directories apps may bind-mount (e.g. `/mnt/media`).
- `server_access: true`: allows privileged compose settings like `/var/run/docker.sock` for every app on the server. Off by default.

## security

Managed by `moin server secure` and `moin daemon unlock`. Do not edit by hand. [Security](/docs/security)

## Elsewhere on the server

| Path | What |
| --- | --- |
| `/etc/moin/config.yml` | This file (override via `MOIN_CONFIG`) |
| `/etc/moin/backup.key` | Server's private backup key (root-only) |
| `/var/lib/moin/` | Apps, deploys, SQLite state, locks, routes, certs |
| `/root/.docker/config.json` | Private registry logins |
| `/usr/local/bin/moin` | CLI + daemon binary |
| `moin-daemon` | Systemd service |

Full tree: [Files on the server](/docs/how-it-works#files-on-the-server).

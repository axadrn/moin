---
title: "Server config"
nav: "Config"
description: "/etc/moin/config.yml key by key: name, cloud, alerts, bucket, backup_key, backups, mounts, server_access, security."
group: "Docs"
order: 10
---

Each server has one root-only config file: `/etc/moin/config.yml`. Commands edit it for you while preserving comments. Only `mounts` and `server_access` are edited by hand.

| Command | Writes |
| --- | --- |
| `moin server add` | `name` |
| `moin cloud connect` / `disconnect` | `cloud` |
| `moin alert add` / `rm` | `alerts` |
| `moin backup set --bucket` | `bucket` |
| `moin backup set --new-key` / `confirm` | `backup_key` |
| `moin backup set --app … --every` / `files` | `backups` |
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
      files: true  # default false; opt-in encrypted app files & volumes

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
- While invalid, the last good config stays active and the daemon alerts `the config has a mistake`.

## Backups

- **`backups`:** per-app `every` (default `1h`, min `5m`), `keep` (default `7d`, min `1d`; 3 newest + last checked stay), and `files: true` for opt-in app files & volumes. [How often](/docs/backups#how-often) · [App files](/docs/backups#app-files)
- **`bucket`:** `bucket`, `access_key`, and `secret_key` required. Omit `endpoint` for AWS S3; R2 uses `region: auto`. `locked` updates automatically. [Lock your bucket](/docs/backups#lock-your-bucket)
- **`backup_key`:** stores only your public key (`age1pq1…`) and `confirmed`; your private key never sits on the server. [Your backup key](/docs/backups#your-backup-key)

## Mounts

- **`mounts`:** extra host folders apps may bind-mount (e.g. `/mnt/media`).
- **`server_access: true`:** allows privileged compose settings like `/var/run/docker.sock` for apps on this server (off by default).
- **`security`:** managed by `moin server secure` and `moin daemon unlock`. Do not edit by hand. [Security](/docs/security)

## Server files

| Path | What |
| --- | --- |
| `/etc/moin/config.yml` | This file (override via `MOIN_CONFIG`) |
| `/etc/moin/backup.key` | Server's private backup key (root-only) |
| `/var/lib/moin/` | Apps, deploys, SQLite state, locks, routes, certs |
| `/root/.docker/config.json` | Private registry logins |
| `/usr/local/bin/moin` | CLI + daemon binary (`moin-daemon` systemd service) |

Full tree: [Server files](/docs/how-it-works#server-files).

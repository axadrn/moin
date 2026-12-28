---
title: "Server config"
nav: "Config"
description: "Complete reference for /etc/moin/config.yml on your Linux VPS: name, cloud, alerts, bucket, backup_key, backups, mounts, server_access, and security."
group: "Docs"
order: 11
---

Each server has one root-only (`0600`) configuration file: `/etc/moin/config.yml`. CLI commands and `moin.yml` syncs update it atomically while preserving comments. Only `mounts` and `server_access` are edited by hand.

| Source | Writes |
| --- | --- |
| `moin server add` | `name` |
| `moin cloud connect` / `disconnect` | `cloud` |
| `moin alert add` / `rm` | `alerts` |
| `moin backup set --bucket` | `bucket` |
| `moin backup set --new-key` / `confirm` | `backup_key` |
| `moin app deploy` (from `moin.yml`) | `backups` (`every`, `keep`, `files`, `off`) |
| `moin server secure` / `moin daemon unlock` | `security` |

## Every key

```yaml
name: prod-1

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
  bucket: my-backups
  path: moin                         # optional prefix
  access_key: <access-key>
  secret_key: <secret-key>
  locked: true                       # updated automatically on lock check

backup_key:
  public: age1pq1…
  confirmed: true

backups:
  apps:
    shop:
      every: 15m   # default 1h, min 5m (synced from moin.yml backups:)
      keep: 30d    # default 7d, min 1d (synced from moin.yml keep:)
      files: true  # default false (synced from moin.yml files: true)
    landing:
      off: true    # synced from moin.yml backups: off

mounts:
  - /mnt/media

server_access: false

security:
  ssh_on_tailscale: true
  firewall: true
  tunnel_token: <token>
```

## Rules

- Every top-level key is optional; unknown keys fail strict YAML decoding so typos are never silently ignored.
- `moin-daemon` reloads changes within one minute without restarting.
- If a manual edit introduces a syntax or validation error, the last valid configuration stays active and `moin-daemon` sends a `config` alert.

## Backups

- **`backups`:** per-app backup schedules synced automatically from `moin.yml` on `moin app deploy` (`every` default `1h`, min `5m`; `keep` default `7d`, min `1d`, keeping at least 3 newest + last verified; `files: true` for opt-in app files & volumes; `off: true` when `backups: off`). See [How often](/docs/backups#how-often) and [App files](/docs/backups#app-files).
- **`bucket`:** `bucket`, `access_key`, and `secret_key` are required. Omit `endpoint` for AWS S3; Cloudflare R2 uses `region: auto`. `locked` updates automatically on Object Lock checks. See [Lock your bucket](/docs/backups#lock-your-bucket).
- **`backup_key`:** holds only your public key (`age1pq1…`) and `confirmed` flag; your private key never resides on the server. See [Your backup key](/docs/backups#your-backup-key).

## Mounts

- **`mounts`:** allowlist of extra host directories containers are permitted to bind-mount (for example `/mnt/media`).
- **`server_access: true`:** opts a server into allowing privileged Compose directives such as `/var/run/docker.sock` (off by default).
- **`security`:** managed by `moin server secure` and `moin daemon unlock`. Do not edit manually. See [Security](/docs/security).

## Server files

| Path | Contents |
| --- | --- |
| `/etc/moin/config.yml` | Server configuration (override path with `MOIN_CONFIG`) |
| `/etc/moin/backup.key` | Server's private `age` backup key (`0600`) |
| `/var/lib/moin/` | Apps, deploys, SQLite audit/state DB, locks, Traefik routes, TLS certs |
| `/root/.docker/config.json` | Private Docker registry credentials |
| `/usr/local/bin/moin` | `moin` binary (`moin-daemon.service`) |

Full tree: [Server files](/docs/how-it-works#server-files).

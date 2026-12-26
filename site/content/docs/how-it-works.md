---
title: "How it works"
nav: "How it works"
description: "Two one-way roads, the repo layout, how deploys run, and every file moin keeps on your server."
group: "Docs"
order: 11
---

moin has two one-way roads:

- **Commands go in:** Your computer → Server, over SSH, with your key.
- **Reports go out:** Server → `moin cloud` (`cloud.moin.run`), over HTTPS.

Nothing comes back to command your server. The one exception: after a backup, `moin cloud` returns one single-use HTTPS PUT URL for that encrypted copy ([moin cloud](/docs/cloud#a-backup-your-server-cant-delete)).

```text
┌──────────────────────┐
│ Your computer        │
│ CLI, TUI, moin web   │
└──────────┬───────────┘
           │ commands over SSH (your key)
           ▼
┌──────────────────────┐            ┌──────────────────────┐
│ Your server          │            │ Your bucket          │
│                      ├─ backups ─▶│ locked backups       │
│ apps + moin daemon   │            └──────────────────────┘
│ daily restore checks │            ┌──────────────────────┐
│                      ├─ reports ─▶│ moin cloud           │
│ (takes no commands   │  + backups │ reports & backups    │
│  from outside)       │  (one-way) └──────────────────────┘
│                      │            ┌──────────────────────┐
│                      ├─ alerts ──▶│ Your alerts          │
│                      │            │ Telegram, Slack,     │
│                      │            │ Discord, email       │
└──────────────────────┘            └──────────────────────┘
```

## One binary

| Where | What runs |
| --- | --- |
| Your computer | CLI, 5-tab TUI (`moin`), and local `127.0.0.1` `moin web` (`Apps`, `Servers`, `Backups`, `Catalog`, `Cloud`). All share `internal/state` and command servers strictly over SSH. |
| Your server | `moin daemon` (`moin-daemon.service`) runs timers: app backups, hourly `state.db` backups (with a bucket), daily restore checks, 1-minute reports, alerts, `moin follow`, `moin preview`, firewall self-heal, and image cleanup. Takes no commands. |

## Repo layout

| Path | What lives there |
| --- | --- |
| `cmd/moin/` | The `moin` binary (CLI, TUI, `moin web`, daemon) |
| `protocol/` | Shared types and name validation across CLI, daemon, and `moin cloud` |
| `internal/cli/` | Command table (`table.go`) and CLI runner |
| `internal/daemon/` | On-server daemon, deploy engine, backups, restore checks, firewall, `follow`, `preview`, `top`, `history` |
| `internal/alert/` | Alert delivery (Telegram, Slack, Discord, email, signed webhooks) |
| `internal/build/` | Product name, version, release verification, and default `moin cloud` URL |
| `internal/report/` | Daemon-to-`moin cloud` report format and HTTP sender |
| `internal/runner/` | Shared CLI subprocess runner for TUI and `moin web` |
| `internal/tui/` | 5-tab terminal UI (`moin`) |
| `internal/web/` | Local `127.0.0.1` web UI (`routes`, `middleware`, `handler`, `service`, `model`, `ui`) |
| `internal/state/` | Shared state store for TUI and `moin web` |
| `internal/human/` | Plain-English formatting helpers (`Ago`, `Size`, `Duration`, `Count`, `Counted`) |
| `internal/ui/terminal/` | Terminal UI kit (prompts, pickers, tables, spinners, styles) |
| `internal/ui/components/` | Shared component library (`theme/`, base, layout, fonts, icons, flat `*.templ`/`*.css`/`*.js`) and `AssetTag()` |
| `internal/provider/` | Provider API clients (`hetzner`, `digitalocean`, `vultr`, `linode`, `scaleway`, `upcloud`) |
| `internal/docsurl/` | Single source of truth for `moin.run/docs` URLs |
| `site/` | Marketing site, docs, guides, catalog (`moin.run`) |
| `cloud/` | Headless `moin cloud` API (`cloud.moin.run`) |
| `catalog/` | Built-in open source app definitions (`app.md`, `compose.yml`) |
| `scripts/e2e/` | Local throwaway-server E2E scripts (`run.sh`, `cloud.sh`, `starters.sh`) |
| `.github/workflows/` | `test.yml` (`Test`), `site.yml` (`Publish Site`), `release.yml` (`Release`) |

## Deploy flow

1. Laptop streams `git archive HEAD` over SSH.
2. Server builds with `compose.yml`, `Dockerfile`, or [Railpack](https://railpack.com).
3. When the server has a bucket, server backs up existing databases first.
4. For a running single-service web app, moin starts the new container beside the old one, waits until healthy, switches `/var/lib/moin/routes/<app>.yml`, waits until the proxy confirms the new route and active requests drain (up to 10 seconds), and stops the old container.
5. On failure, moin removes the broken container and keeps the old version serving traffic.

## moin cloud

The headless API (`cloud.moin.run`) stores only metadata and hashed tokens, never app data, env vars, SSH keys, backup keys, or alert channels (channels live in memory only): `reports`, `domains`, `outages`, `status_pages`, `heartbeats`, `users`, `sessions`, `logins`, `workspaces`, `subscriptions`, `servers`, `backups`, `counts`.

## Server loss

- **Safe:** your git code, encrypted backups in your bucket or `moin cloud`, and outage/report history on `cloud.moin.run`.
- **Gone:** logs and env vars (keep a copy in your password manager).
- **Recover:** `moin server add`, `moin app deploy`, `moin backup restore --from <old-server>`. See [When the server is gone](/docs/backups#when-the-server-is-gone).

## Server files

Settings live in `/etc/moin`; data lives in `/var/lib/moin`. Traefik sees only `traefik/` and read-only `routes/`. Files marked `secret` are root-only (`0600`). See [Where your secrets live](/docs/security#where-your-secrets-live).

```text
/usr/local/bin/moin                       CLI + daemon binary
/etc/systemd/system/
├── moin-daemon.service                   daemon service
└── moin-firewall.service                 loads nftables rules at boot
/etc/moin/
├── config.yml                            config & firewall state (secret: bucket key, tokens)
├── backup.key                            secret: server's private backup key
└── firewall.nft                          saved nftables rules for boot
/var/lib/moin/
├── state.db                              SQLite state: problems, backups/checks, history (backed up hourly when bucket set)
├── locks/
│   ├── my-app.lock                       deploy/command lock
│   └── my-app.restore                    backup/restore lock
├── bin/railpack-<version>                Railpack binary
├── traefik/
│   └── acme.json                         HTTPS certificates (secret: private keys)
├── routes/
│   └── my-app.yml                        domains & bcrypt password hash (proxy reads read-only)
└── apps/
    ├── .tmp/                             staging area for uploads/backups/clones
    └── my-app/
        ├── app.json                      live deploy, images, domains, password hash, follow & preview state
        ├── app.env                       secret: app env vars
        ├── deploy.key                    secret: read-only deploy key (follow, preview)
        ├── known_hosts                   pinned git host key
        ├── undos/<service>/              pre-restore dumps (MySQL, MongoDB, ClickHouse)
        ├── volumes/                      bind-mounted folders (e.g. ./data)
        │   └── …/<db>.moin-before-<id>   pre-restore SQLite copy
        └── deploys/<n>/
            ├── src/                      source snapshot
            ├── .env                      repo .env (if present)
            ├── base.json                 parsed input compose
            ├── compose.json              resolved compose that runs
            ├── deploy.json               origin, result, findings, image pins
            ├── deploy.log                deploy log (last 1 MB)
            └── railpack-*.json           Railpack plan (if used)

# Managed outside /var/lib/moin:
/root/.ssh/authorized_keys                team SSH public keys
/root/.docker/config.json                 secret: private registry logins
/var/lib/docker/volumes/                  named Docker volumes (<app>_<volume>)
```

Read next: [What moin runs](/docs/what-moin-runs) · [How moin ships](/docs/shipping) · [Contributing](/docs/contributing).

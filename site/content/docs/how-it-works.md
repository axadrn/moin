---
title: "How it works"
nav: "How it works"
description: "Architecture of moin: two one-way channels, repository layout, declarative moin.yml deploy pipeline, and every file stored on your Linux VPS."
group: "Docs"
order: 13
---

moin operates over two strictly one-way channels:

- **Commands go in:** your computer → Linux VPS over SSH, authenticated with your SSH key.
- **Reports go out:** Linux VPS → `moin cloud` (`cloud.moin.run`) over outbound HTTPS.

Nothing from outside can send commands to your server. The sole response `moin-daemon` consumes from `moin cloud` is a single-use presigned HTTPS `PUT` URL bound to the exact byte length of an encrypted database backup ([moin cloud](/docs/cloud#a-backup-your-server-cant-delete)).

```text
┌──────────────────────┐
│ Your computer        │
│ CLI, TUI, moin web   │
└──────────┬───────────┘
           │ commands over SSH (your key)
           ▼
┌──────────────────────┐            ┌──────────────────────┐
│ Your Linux VPS       │            │ Your S3 bucket       │
│                      ├─ backups ─▶│ encrypted + locked   │
│ apps + moin-daemon   │            └──────────────────────┘
│ traefik:v3.8.3       │            ┌──────────────────────┐
│ daily restore checks ├─ reports ─▶│ moin cloud           │
│                      │  + backups │ alerts + R2 backups  │
│ (takes no commands   │  (one-way) └──────────────────────┘
│  from outside)       │            ┌──────────────────────┐
│                      ├─ alerts ──▶│ Your channels        │
│                      │            │ Telegram, Slack,     │
│                      │            │ Discord, email       │
└──────────────────────┘            └──────────────────────┘
```

## One binary

| Where | What runs |
| --- | --- |
| Your computer | CLI (`--json`), 5-tab TUI (`moin`), and local `127.0.0.1` `moin web` (`Apps`, `Servers`, `Backups`, `Catalog`, `Cloud`). All share `internal/state` and execute commands strictly over SSH. |
| Your Linux VPS | `moin-daemon` (`moin-daemon.service`) runs background loops: database and opt-in file backups, hourly `state.db` backups (when an S3 bucket is set), daily throwaway restore tests, 1-minute reports, local alerts, `follow:` polling, `nftables` self-healing, and image pruning. It exposes no listening command socket. |

## Repo layout

| Path | Responsibility |
| --- | --- |
| `cmd/moin/` | Entry point for the `moin` binary (CLI, TUI, `moin web`, daemon) |
| `protocol/` | Shared wire types, name/domain validators, and `moin.yml` manifest parser (`manifest.go`) |
| `internal/cli/` | Command table (`table.go`), `moin init`, SSH transport, and CLI subcommands |
| `internal/daemon/` | On-server deploy engine, `moin.yml` sync, `traefik:v3.8.3` proxy, backups, daily restore tests, `nftables`/Tailscale, `follow`, `top`, `history` |
| `internal/alert/` | Alert senders (Telegram, Slack, Discord, TLS/STARTTLS email, HMAC-signed webhooks) |
| `internal/build/` | Binary metadata, version checks, Ed25519 release verification, default `moin cloud` URL |
| `internal/report/` | Daemon-to-`moin cloud` report schema and HTTP client |
| `internal/runner/` | Subprocess runner shared by TUI and `moin web` |
| `internal/tui/` | 5-tab terminal UI (`moin`) |
| `internal/web/` | Local `127.0.0.1` web UI (`routes`, `middleware`, `handler`, `service`, `model`, `ui`) |
| `internal/state/` | Shared reactive state store for TUI and `moin web` |
| `internal/human/` | Human-readable formatting helpers (`Ago`, `Size`, `Duration`, `Count`, `Counted`) |
| `internal/ui/terminal/` | Terminal UI primitives (prompts, pickers, tables, spinners, styles) |
| `internal/ui/components/` | Shared HTML/CSS/JS component library and `AssetTag()` |
| `internal/docsurl/` | Single source of truth for `moin.run/docs` links |
| `site/` | Stateless docs and marketing site (`moin.run`) |
| `cloud/` | Headless `moin cloud` API (`cloud.moin.run`) |
| `catalog/` | 51 embedded open-source apps (`app.md`, `compose.yml`, `logo.svg`) |
| `scripts/e2e/` | Throwaway-VPS E2E test suites (`run.sh`, `cloud.sh`, `catalog.sh`) |
| `.github/workflows/` | `test.yml` (`Test`), `site.yml` (`Publish Site`), `release.yml` (`Release`) |

## Deploy flow

1. Your computer checks that `moin.yml` and its `dockerfile:` or `compose:` file are committed, and with `follow`, that the branch or tag has this commit. Then it streams `git archive HEAD` over SSH. After that first deploy, `moin-daemon` fetches new commits from the repo itself.
2. The server unpacks into `deploys/<n>/src` and reads `moin.yml`. With `from:` and `compose:` it uses that file. With `railpack`, `dockerfile:`, or `image:` it writes a Compose file with one service and your `volumes`. Then it applies `domains`, `networks`, `backups`, and `follow`.
3. When an S3 bucket is configured, the server backs up existing detected databases before switching containers (`--no-backup` skips).
4. For a live web app, moin starts the new container alongside the old one, waits for healthcheck or TCP stability, updates `/var/lib/moin/routes/<app>.yml`, waits until `traefik:v3.8.3` confirms the route and active connections drain (up to 10 seconds), then stops and removes the old container.
5. On build or startup failure, moin removes the broken container and leaves the previous version live.

## moin cloud

The headless `cloud.moin.run` API stores only operational metadata and SHA-256-hashed tokens in SQLite (`reports`, `domains`, `outages`, `users`, `sessions`, `logins`, `workspaces`, `subscriptions`, `servers`, `copies`, `counts`). It never stores app data, env vars, SSH keys, backup keys, or alert channel credentials (alert channels stay in memory only).

## Server loss

- **Safe:** your git repository (including `moin.yml`), encrypted backups in your S3 bucket or `moin cloud` R2, and outage history on `cloud.moin.run`.
- **Lost:** container logs and `/var/lib/moin/apps/<app>/app.env` (keep env vars in your password manager).
- **Recovery:** `moin server add`, `moin env set`, `moin app deploy`, and `moin backup restore --from <old-server>`. See [When the server is gone](/docs/backups#when-the-server-is-gone).

## Server files

Configuration lives in `/etc/moin`; runtime state and deploys live in `/var/lib/moin`. `moin-traefik` mounts only `traefik/` and read-only `routes/`. Files marked `secret` are root-only (`0600`). See [Where your secrets live](/docs/security#where-your-secrets-live).

```text
/usr/local/bin/moin                       CLI + daemon binary
/etc/systemd/system/
├── moin-daemon.service                   background daemon unit
└── moin-firewall.service                 loads nftables rules at boot
/etc/moin/
├── config.yml                            config & firewall state (secret: S3 key, tokens)
├── backup.key                            secret: server's private age backup key
└── firewall.nft                          saved nftables rules for boot
/var/lib/moin/
├── state.db                              SQLite state: alerts, backups/checks, audit history (backed up hourly when S3 set)
├── locks/
│   ├── my-app.lock                       per-app deploy/command lock
│   └── my-app.restore                    per-app backup/restore lock
├── bin/railpack-<version>                verified Railpack binary
├── traefik/
│   └── acme.json                         Let's Encrypt TLS certificates (secret: private keys)
├── routes/
│   └── my-app.yml                        domains, 301 redirects & bcrypt auth (read-only by Traefik)
└── apps/
    ├── .tmp/                             atomic staging area for uploads, backups, clones
    └── my-app/
        ├── app.json                      live deploy, pinned images, domains, password hash, follow state
        ├── app.env                       secret: app environment variables
        ├── deploy.key                    secret: read-only SSH deploy key (follow:)
        ├── known_hosts                   pinned git host key
        ├── undos/<service>/              pre-restore dumps (MySQL, MariaDB, MongoDB, ClickHouse)
        ├── volumes/                      persistent bind-mounted directories (e.g. ./data)
        │   └── …/<db>.moin-before-<id>   pre-restore SQLite undo snapshot
        └── deploys/<n>/
            ├── src/                      committed source snapshot (including moin.yml)
            ├── .env                      repo .env (if present), MOIN_COMMIT, and MOIN_TAG
            ├── base.json                 parsed input Compose config
            ├── compose.json              resolved Compose config executed by Docker
            ├── deploy.json               origin, detected DBs, image digest pins
            ├── deploy.log                deploy log (last 1 MB)
            ├── generated.json            Compose file moin wrote (without compose:)
            └── railpack-*.json           Railpack build plan (if used)

# Managed outside /var/lib/moin:
/root/.ssh/authorized_keys                team SSH public keys
/root/.docker/config.json                 secret: private Docker registry logins
/var/lib/docker/volumes/                  named Docker volumes (<app>_<volume>)
```

Read next: [What moin runs](/docs/what-moin-runs) · [How moin ships](/docs/shipping) · [Contributing](/docs/contributing).

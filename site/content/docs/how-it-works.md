---
title: "How it works"
nav: "How it works"
description: "Two one-way roads, the repo layout, how deploys run, and every file moin keeps on your server."
group: "Docs"
order: 11
---

moin has two roads, and each goes one way:

- **Commands go in.** Laptop → Server, over SSH, with your key.
- **Reports go out.** Server → `moin cloud` (`cloud.moin.run`), over HTTPS.

Nothing comes back to command your server. The one exception: after a backup, `moin cloud` returns one single-use HTTPS PUT URL for that encrypted backup. [moin cloud](/docs/cloud#a-backup-your-server-cant-delete)

```text
your computer (CLI, TUI, moin web)
   │ ssh, your key: commands
   ▼
┌──────────────────────────────┐   reports only, out   ┌────────────────────┐
│ server                       │──────────────────────▶│ moin cloud API     │
│  moin (run over ssh)         │                       │ (cloud.moin.run)   │
│  moin daemon (timers)        │── backups ──▶ bucket  │                    │
│                              │── backup ───▶ cloud   │                    │
│                              │── alerts ───▶ Telegram, Slack, Discord, email │
└──────────────────────────────┘                       └────────────────────┘
```

## One binary, two places

| Where | What runs |
| --- | --- |
| Your computer | CLI, 5-tab TUI (`moin`), and local `127.0.0.1` `moin web` (`Apps`, `Servers`, `Backups`, `Catalog`, `Cloud`). All share `internal/state` and command servers strictly over SSH. |
| Your server | `moin daemon` (`moin-daemon.service`) runs timers: backups, daily restore checks, 1-minute reports, alerts, `moin follow`, firewall self-heal, and image cleanup. Takes no commands. |

## Repository layout

| Path | What lives there |
| --- | --- |
| `cmd/moin/` | The `moin` binary (CLI, TUI, `moin web`, daemon) |
| `internal/state/` | Shared state store for the 5-tab TUI and `moin web` |
| `internal/ui/components/` | Shared component library (`theme/` tokens, base, layout, fonts, icons + flat `*.templ`, `*.css`, `*.js` for `Bar`/`AppBar`, `Tabs`, `Sidebar`, `Table`, `Compare`, `TOC`, `Card`, `Button`, `Kbd`, `DocsLink`, `Code`, `Dialog`, `Field`) and `AssetTag()` cache-busting for `moin web`, `site/`, and `cloud/` |
| `internal/web/` | Local `127.0.0.1` web UI (`routes`, `middleware`, `handler`, `service`, `model`, `ui`) |
| `internal/cli/` | Command table (`table.go`) and CLI runner |
| `internal/docsurl/` | Single source of truth for `moin.run/docs` section URLs |
| `site/` | Marketing site, docs, guides, catalog, and error pages (`moin.run`) |
| `cloud/` | Headless `moin cloud` API (`cloud.moin.run`) |
| `catalog/` | Built-in open source app definitions (`app.md`, `compose.yml`) |
| `scripts/e2e/` | Local throwaway-server E2E scripts (`run.sh`, `cloud.sh`, `starters.sh`) |
| `.github/workflows/` | Three GitHub workflows: `test.yml` (`Test`), `site.yml` (`Publish Site`), `release.yml` (`Release`) |

## What a deploy does

1. Laptop streams `git archive HEAD` over SSH.
2. Server builds with `compose.yml`, `Dockerfile`, or [Railpack](https://railpack.com).
3. Server backs up existing databases, starts the new deploy, and waits until healthy.
4. Traefik updates `/var/lib/moin/routes/<app>.yml` and fetches Let's Encrypt HTTPS.
5. If startup fails, the previous deploy starts back up automatically.

## What moin cloud stores

The headless API (`cloud.moin.run`) stores only metadata and hashed tokens, never app data, env vars, SSH keys, backup keys, or alert channels (channels live in memory only):

- `reports`, `domains` (`status_code`, `visited`, `code`, `reason`), `outages`
- `users`, `sessions`, `logins`, `workspaces`, `subscriptions`
- `servers` (hashed tokens), `backups` (timestamps & sizes), `counts`

## When a server dies

- **Safe:** your git code, encrypted backups in your bucket or `moin cloud`, and outage/report history on `cloud.moin.run`.
- **Gone:** logs and env vars (keep a copy in your password manager).
- Recover on a fresh server: `moin server add`, `moin app deploy`, `moin backup restore --from <old-server>`. [When the server is gone](/docs/backups#when-the-server-is-gone)

## Files on the server

Settings live in `/etc/moin`; data lives in `/var/lib/moin`. Each app has its own Docker network; Traefik sees only `traefik/` and read-only `routes/`. Files marked `secret` are root-only (`0600`). [Where your secrets live](/docs/security#where-your-secrets-live)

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
├── state.db                              SQLite state: open problems, backup/check history, restores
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
        ├── app.json                      live deploy, images, domains, password hash, follow state
        ├── app.env                       secret: app env vars
        ├── deploy.key                    secret: read-only deploy key (moin follow)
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

Every app runs as plain Docker Compose with zero moin lock-in.

## Further reading

To see the exact native `ssh`, `docker`, `nft`, `tailscale`, and file operations behind every command, read [What moin runs](/docs/what-moin-runs).

To see how changes move from a pull request to a signed release and onto `moin.run`, read [How moin ships](/docs/shipping).

To set up a local dev environment and send a pull request, read [Contributing](/docs/contributing).

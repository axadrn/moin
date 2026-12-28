---
title: "Roadmap"
description: "What moin does today and what comes later. No dates."
---

What moin does today, and what comes later. No dates.

## Now

- **Declarative `moin.yml` + `moin init`**: Put `app`, `server`, `domains` (with ordered `www`/apex 301 redirects), `service_domains`, `backups`, `keep`, `files`, `networks`, `follow`, and `image` in git. Scaffold new repos or catalog apps with `moin init`, then deploy with zero flags using `moin app deploy`. [Configuration](/docs/config)
- **Zero-downtime deploys over SSH**: Start the new Docker container beside the old one, switch Traefik once healthy, drain open requests, and stop the old one. Build with `compose.yml`, a `Dockerfile`, or Railpack, or deploy a registry/local container image. A failed deploy keeps the last good version live. [Deploy](/docs/deploy)
- **Git and image auto-deploys**: Set `follow:` in `moin.yml` to deploy every push to a git branch (including monorepo subfolders with `path:`) or whenever a CI-pushed container image digest changes. [Deploy from CI](/docs/deploy#deploy-from-ci)
- **Backups tested every day**: Post-quantum encrypted (`age` `ML-KEM-768` + `X25519`) backups of SQLite, Postgres, MySQL, MariaDB, MongoDB, and ClickHouse to your own S3 bucket and/or `moin cloud`, restored daily to prove they work. Plus opt-in encrypted app files and volumes (`files: true` in `moin.yml`) and hourly encrypted backups of each server's audit log and backup history. [Backups](/docs/backups)
- **moin cloud**: 1-minute external domain checks with 24h, 7d, 30d, and 90d uptime, server offline alerts, and un-deletable off-site backups. [moin cloud](/docs/cloud)
- **Live metrics and audit log**: `moin top` for live CPU, load, memory, and disk, and `moin history` for who changed what on every server. [CLI](/docs/cli)
- **Terminal UI, local web UI, and `--json`**: 5-tab TUI (`moin`), local `127.0.0.1` web UI (`moin web`), and `--json` on every reading command for scripts and AI coding agents, with declarative settings displayed read-only from `moin.yml`. [CLI](/docs/cli#the-terminal-ui)
- **Security and transparency**: Add any 64-bit Linux VPS over SSH (`moin server add`), close public SSH behind Tailscale, enable the nftables firewall and optional Cloudflare Tunnel (`moin server secure`), run `traefik:v3.8.3` with no Docker socket, manage named team SSH keys (`moin key`), and inspect every native command in [What moin runs](/docs/what-moin-runs). [Security](/docs/security)
- **Curated developer catalog**: 8 ready developer apps (Umami, Plausible, GlitchTip, Uptime Kuma, listmonk, n8n, Ghost, and Infisical) scaffolded with `moin init --catalog <name>` into plain `compose.yml` and `moin.yml` files. [Catalog](/docs/catalog)
- **Updates you run**: No update ever runs automatically. Every release is signed and applied only when you run `moin update`. [Security](/docs/security#updates)

## Later

- Domain expiry warnings, on the same reports.

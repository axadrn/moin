---
title: "Roadmap"
description: "What moin does today and what comes later. No dates."
---

What moin does today, and what comes later. No dates.

## Now

- **One `moin.yml` per app**: How it is built, where it runs, and when it deploys, in Git. `moin init` asks for everything. Add `moin.staging.yml` for another environment. [Deploy](/docs/deploy)
- **Zero-downtime deploys over SSH**: Start the new Docker container beside the old one, switch Traefik once healthy, drain open requests, and stop the old one. Build with Railpack, a `Dockerfile`, or `compose.yml`, or run an image from your CI. A failed deploy keeps the last good version live. [Deploy](/docs/deploy)
- **Deploy from your computer or CI**: Run `moin app deploy` over SSH or Tailscale SSH, or let your CI build and push an image and deploy it. [Deploy from CI](/docs/deploy#deploy-from-ci)
- **Backups tested every day**: Post-quantum encrypted (`age` `ML-KEM-768` + `X25519`) backups of SQLite, Postgres, MySQL, MariaDB, MongoDB, and ClickHouse to your own S3 bucket, restored daily to prove they work. Plus opt-in encrypted app files and volumes (`files: true` in `moin.yml`) and hourly encrypted backups of each server's audit log and backup history. [Backups](/docs/backups)
- **Live metrics and audit log**: `moin stats` for live CPU, load, memory, and disk, and `moin history` for who changed what on every server. [CLI](/docs/cli)
- **Terminal UI, local web UI, and `--json`**: 4-tab TUI (`moin`), , and `--json` on every reading command for scripts and AI coding agents, with declarative settings displayed read-only from `moin.yml`. [CLI](/docs/cli#the-terminal-ui)
- **Security and transparency**: Add any 64-bit Linux VPS over SSH (`moin server add`), close public SSH behind Tailscale, enable the nftables firewall and optional Cloudflare Tunnel (`moin server secure`), run `traefik:v3.8.3` with no Docker socket, manage named team SSH keys (`moin key`), and inspect every native command in [What moin runs](/docs/what-moin-runs). [Security](/docs/security)
- **Catalog**: 51 open-source apps like Umami, n8n, Nextcloud, and Vaultwarden. `moin init --catalog <name>` writes plain `compose.yml` and `moin.yml` files. [Catalog](/docs/catalog)
- **Updates you run**: No update ever runs automatically. Every release is signed and applied only when you run `moin update`. [Security](/docs/security#updates)

## Later

- Domain expiry warnings, on the same reports.

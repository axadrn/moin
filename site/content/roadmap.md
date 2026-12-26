---
title: "Roadmap"
description: "What moin does today and what comes later. No dates."
---

What moin does today, and what comes later. No dates.

## Now

- **Zero-downtime deploys** over SSH, with your key. Start the new container beside the old one, switch traffic once healthy, drain and stop the old one. Deploy from your folder, a registry or local image, or the catalog. A failed deploy keeps the last good one live. [Deploy](/docs/deploy)
- **Git deploys and branch previews**: `moin follow` deploys each push (including monorepo subfolders with `--path`) or CI image tag. `moin preview` gives every branch its own HTTPS URL and cleans it up when the branch is deleted. [Deploy from CI](/docs/deploy#deploy-from-ci)
- **Create servers from your terminal**: `moin server create` spins up a fresh server on Hetzner, DigitalOcean, Vultr, Linode, Scaleway, or UpCloud and installs moin. Your token stays on your laptop and moin never deletes servers. [Quickstart](/docs/getting-started)
- **Backups** of SQLite, Postgres, MySQL, MariaDB, MongoDB, and ClickHouse into your own bucket or moin cloud, post-quantum encrypted and restored every day to prove they work. Plus opt-in encrypted **app files and volumes** (`moin backup files on`) and encrypted backups of the server's own audit log and backup history. [Backups](/docs/backups)
- **moin cloud**: 1-minute external domain checks with **24h, 7d, 30d, and 90d uptime**, **public status pages** (`moin cloud status`), **cron heartbeats** (`moin cloud heartbeat`), server offline alerts, and un-deletable off-site backups. [moin cloud](/docs/cloud)
- **Live metrics and audit log**: `moin top` for live CPU, load, memory, and disk, and `moin history` for who changed what on every server. [CLI](/docs/cli)
- **Terminal UI, local web UI, and `--json`**: 5-tab TUI (`moin`), local `127.0.0.1` web UI (`moin web`), and `--json` on every reading command for scripts and AI agents. [CLI](/docs/cli#the-terminal-ui)
- **Security**: public SSH closes after the first deploy, only Tailscale from then on. Cloudflare Tunnel and a firewall with `moin server secure`. Named team SSH keys with `moin key`. [Security](/docs/security)
- **The catalog**: open source apps like Umami, n8n, and Vaultwarden, with backups like any app. [Catalog](/docs/catalog)
- **Updates you run**: no update ever runs by itself. Each release is signed. [Security](/docs/security#updates)

## Later

- Domain expiry warnings, on the same reports.

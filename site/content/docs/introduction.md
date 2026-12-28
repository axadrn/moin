---
title: "Introduction"
nav: "Introduction"
description: "Deploy Docker, Docker Compose, and Railpack apps to any Linux VPS over SSH, with declarative moin.yml, daily restore-tested S3 backups, and zero admin ports."
group: "Docs"
order: 0
---

moin is a single open-source Go binary that deploys and operates apps on any 64-bit Linux VPS (Hetzner, DigitalOcean, Vultr, Linode, Scaleway, OVHcloud, Netcup) over SSH.

It is a transparent glass-box wrapper over standard Linux tools: `SSH`, `Docker`, `Docker Compose`, `Railpack`, `Traefik`, `Let's Encrypt`, `nftables`, `Tailscale`, `S3`, and post-quantum `age`. There is no web dashboard holding your SSH keys, no agent listening on a public port, and no vendor lock-in. See every native command moin executes in [What moin runs](/docs/what-moin-runs).

## How moin works

- **One binary, two places.** On your computer: the CLI (`--json`), a 5-tab TUI (`moin`), and a local `127.0.0.1` web UI (`moin web`). On your server: deploy execution plus `moin-daemon` for scheduled backups, daily restore tests, firewall self-healing, and outbound reports.
- **SSH is the only command channel.** Every change travels one way from your computer to your server over SSH. `moin cloud` never has SSH access and cannot command your server.
- **Declarative `moin.yml`.** Run `moin init` to create `moin.yml` in your git repository. Domains, private Docker networks, backup schedules, opt-in file backups, and CI auto-deploys sync from `moin.yml` on every `moin app deploy`.
- **Restore-tested backups.** moin detects PostgreSQL, SQLite, MySQL, MariaDB, MongoDB, and ClickHouse databases (plus optional [app files](/docs/backups#app-files)), encrypts every backup with post-quantum `age` before upload to S3 (Cloudflare R2, AWS S3, Backblaze B2, Hetzner Object Storage), and restores one into a throwaway container every day to prove it works.
- **Optional `moin cloud`.** Connect [moin cloud](/docs/cloud) for two things: external server-offline and 1-minute domain-down alerts, and 14-day locked, un-deletable Cloudflare R2 off-site database backups.

## Reading map

- [Quickstart](/docs/getting-started): fresh Ubuntu or Debian Linux VPS to a live HTTPS app with backups in two minutes.
- [What moin runs](/docs/what-moin-runs): exact native `ssh`, `docker`, `nft`, `tailscale`, and file operations behind every command.
- [Deploy](/docs/deploy): `moin.yml` reference, `compose.yml` / `Dockerfile` / `Railpack` examples, zero-downtime swaps, env vars, domains, and rollbacks.
- [Backups](/docs/backups): deterministic database detection, S3 buckets, Object Lock, `age` encryption, daily restore tests, and full server recovery.
- [Security](/docs/security): Tailscale SSH, Cloudflare Tunnel, `nftables`, Traefik isolation, and secrets.
- [Catalog](/docs/catalog): 8 curated developer apps (`Umami`, `Plausible`, `GlitchTip`, `Uptime Kuma`, `listmonk`, `n8n`, `Ghost`, `Infisical`) scaffolded as plain `compose.yml` + `moin.yml`.
- [moin cloud](/docs/cloud): external uptime alerts and 14-day locked off-site R2 backups.
- [CLI, TUI & Web UI](/docs/interfaces) and [CLI Reference](/docs/cli): terminal, interactive TUI, local web UI, and `--json` for scripts and AI agents.

---
title: "Roadmap"
description: "What moin does today. What comes next. What comes later. No dates."
group: "Reference"
order: 6
---

moin is in beta. It runs real sites today. There are no dates.

## Now

- **Deploy** over SSH, with your key. From your folder, an image from your registry or your computer, or the catalog. A failed deploy brings the last good one back. [Deploy](/docs/deploy)
- **Backups** of every SQLite, Postgres, MySQL, MariaDB, MongoDB and ClickHouse database into your own bucket. Every day one backup is restored and read. Restore, and undo a restore. [Backups](/docs/backups)
- **moin cloud** watches your servers from outside. It knows your apps by itself, and alerts when a server goes silent or a domain is down. [moin cloud](/docs/cloud)
- **Updates you run**: no update ever runs by itself. Each release is signed. [Security](/docs/security#updates)
- **The team**: the SSH keys on the server. [The team](/docs/security#the-team)
- **The catalog**: open source apps like Umami, n8n and Vaultwarden, with backups like any app. [Catalog](/docs/catalog)
- **A terminal UI**: `moin` on a terminal shows every server and app, live, with logs and backups. [CLI](/docs/cli#the-terminal-ui)
- **`--json`** on every reading command, for scripts and AI agents. [CLI](/docs/cli)
- **`moin follow`**: the server watches a branch and deploys each new commit. CI needs no key to your server. [Deploy from CI](/docs/deploy#deploy-from-ci)
- **Encrypted backups**: each backup encrypted on the server before it leaves, for the server's key and for yours. [Encryption](/docs/backups#encryption)
- **Security**: public SSH closes after the first deploy, only Tailscale from then on. Cloudflare Tunnel and a firewall with `moin server secure`. [Security](/docs/security)
- **A backup your server can't delete**, at moin cloud. [moin cloud](/docs/cloud#a-backup-your-server-cant-delete)

## Later

- TLS and domain expiry warnings, on the same reports.
- A public status page.
- Heartbeats for your own cron jobs.

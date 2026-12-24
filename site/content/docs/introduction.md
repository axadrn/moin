---
title: "Introduction"
nav: "Introduction"
description: "One Go binary to deploy apps to your own server over SSH, with encrypted daily-tested backups and an optional headless cloud API."
group: "Docs"
order: 0
---

moin is one open source Go binary that deploys your apps to your own Linux server over SSH. There is no web dashboard holding SSH keys to your servers, no agent listening on an admin port, and no lock-in.

Everything on your laptop — the CLI, the 5-tab terminal UI, and the local `127.0.0.1` web UI — drives your servers over SSH with your own key. On your server, `moin` builds and runs plain Docker Compose apps, encrypts every database backup, and restores one every day to prove it works.

## How moin works

- **One binary, two places.** On your laptop it is the CLI, TUI, and local web UI. On your server it runs deploys and a small daemon for backups, restore checks, and reports.
- **Commands go one way.** Your computer connects to your server over SSH. Nothing external can command your server.
- **Proven backups.** SQLite, Postgres, MySQL, MariaDB, MongoDB, and ClickHouse are detected automatically, encrypted with post-quantum age, uploaded to your bucket, and test-restored every day.
- **Optional headless cloud.** Connect `api.moin.run` when you want 1-minute uptime checks, silence alerts, and append-only off-site backups that a compromised server cannot delete.

## Reading map

- [Quickstart](/docs/getting-started): go from a fresh server to a live HTTPS app in two minutes.
- [CLI, TUI & Web UI](/docs/interfaces): choose between the CLI, the 5-tab TUI, and the local `127.0.0.1` web UI.
- [Deploy](/docs/deploy): six ways to deploy, custom domains, env vars, rollbacks, logs, and Compose export.
- [Backups](/docs/backups): scheduled encrypted backups, daily restore checks, and full server recovery.
- [Security](/docs/security): closing public SSH with Tailscale, Cloudflare Tunnel, nftables, and secret storage.
- [CLI Reference](/docs/cli): every command, flag, and `--json` output for scripts and AI agents.

## More sections

- **New to servers?** Read [Basics](/docs/basics) for plain-English server fundamentals with zero jargon.
- **Deploying a framework?** Follow [Guides](/docs/guides) for step-by-step walkthroughs on your own server.
- **Want ready-to-run open source apps?** See the [Catalog](/docs/catalog) to deploy Umami, n8n, Grafana, Vaultwarden, and more in one command.

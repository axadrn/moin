---
title: "FAQ"
nav: "FAQ"
description: "Direct technical answers about moin, Linux VPS requirements, security, declarative moin.yml deploys, S3 backups, moin cloud, and licensing."
group: "Docs"
order: 14
---

## moin

### What is moin?

A single open-source Go binary that deploys Docker, Docker Compose, and Railpack apps to any Linux VPS over SSH, encrypts database and file backups to S3, and restores a backup into a throwaway container every day to prove recovery works.

### Does moin support my stack?

If it runs in Docker, it runs on moin. With `build: railpack` you need no Dockerfile for Node.js, Bun, Deno, Python, PHP, Go, Ruby, Java, Rust, .NET, Elixir, or a static site. For everything else, bring a `Dockerfile`, a `compose.yml`, or a finished image. See [Which build](/docs/deploy#which-build).

### Can I have staging, dev, and test?

Yes. Add a `moin.staging.yml` next to `moin.yml`. It is the same code with its own domain, database, and secrets. See [Environments](/docs/deploy#environments).

### My coding agent can write Docker Compose and Caddy. Why use moin?

Writing a `compose.yml` or a `pg_dump` cron script takes seconds. Operating it reliably without silent failure is the hard part. moin handles the sharp operational edges deterministically every time:

- **Per-app locking:** serializes deploys and restores so concurrent runs never corrupt state.
- **Zero-downtime swaps with rollback:** unhealthy containers are removed automatically while the previous container keeps serving traffic.
- **Restore-tested backups:** detects PostgreSQL, SQLite, MySQL, MariaDB, MongoDB, and ClickHouse automatically, encrypts with post-quantum `age`, and restores into a fresh container daily.
- **Self-healing `nftables` firewall:** blocks unsolicited inbound ports (including published Docker ports) and reconciles every minute.
- **Agent and human friendly:** declarative `moin.yml` in git, `--json` on every read, plus a 5-tab TUI and local `127.0.0.1` web UI.

Install the agent skill from [/skill.md](/skill.md) or see [Agents](/docs/teams#agents).

### How is moin different from Dokploy, Coolify, or Kamal?

Dokploy and Coolify run server-side web dashboards that hold SSH keys to your fleet. Kamal deploys over SSH without built-in database backups or daily restore verification. moin runs zero admin ports on your VPS, isolates `traefik:v3.8.3` without Docker socket access, declaratively syncs `moin.yml`, encrypts and restore-tests S3 backups daily, and optionally alerts from outside when a server goes offline. See [Security](/docs/security) and [/compare](/compare).

### Is there a dashboard?

No web dashboard runs on your Linux VPS or on `moin.run`. Everything runs on your computer over SSH via the CLI (`--json`), 5-tab TUI (`moin`), and local `127.0.0.1` web UI (`moin web`). See [CLI, TUI & Web UI](/docs/interfaces).

### Is moin open source?

Yes, licensed under Apache-2.0 at [github.com/axadrn/moin](https://github.com/axadrn/moin).

### Is there a desktop widget?

Yes, for Omarchy Linux at [github.com/axadrn/omarchy-moin](https://github.com/axadrn/omarchy-moin).

### Can I contribute?

Open an issue first (typos and broken links do not need one). A merged pull request earns a [year of moin cloud free](https://github.com/axadrn/moin/discussions/178). See [CONTRIBUTING.md](https://github.com/axadrn/moin/blob/main/CONTRIBUTING.md).

### Why the name?

moin (`/mɔɪn/`) is Hamburg for hello, at any hour. Hamburg is a container port; moin ships containers to your servers.

## Servers

### Do I need Docker on my computer?

No. `moin server add` installs Docker 28+ on your Linux VPS automatically, and your server builds the app.

### Which Linux VPS providers work?

Any 64-bit Linux VPS (x86_64 or arm64, Ubuntu or Debian recommended) reachable over SSH as `root` or a user with passwordless `sudo`, including Hetzner, DigitalOcean, Vultr, Linode, Scaleway, OVHcloud, and Netcup.

### Does moin build on third-party servers?

No. Your code goes from your computer or your Git host to your server, and the server builds it. Or your own CI builds the image and your server pulls it. See [Image from your CI](/docs/deploy#image-from-your-ci).

### Do I need a domain to start?

No. Without custom domains in `moin.yml`, apps get `https://<app>.<ip>.sslip.io` automatically (behind NAT, such as AWS/GCP/Azure, configure a custom domain in `moin.yml`).

### Where is my app data stored?

On your VPS under `/var/lib/moin/apps/<app>/volumes` (bind mounts) and `/var/lib/docker/volumes/` (named Docker volumes). Encrypted backups live in your S3 bucket (Cloudflare R2, AWS S3, Backblaze B2, Hetzner Object Storage), `moin cloud`, or both.

### Do env or password changes restart my app?

No. `moin env set` and `moin password set` save immediately and show a pending-changes indicator until you run `moin app restart`. Changes in `moin.yml` (`domains`, `networks`, `backups`, `files`, `follow`) apply directly on `moin app deploy`. See [Pending changes](/docs/apps#pending-changes).

### Does my server auto-update?

Never. Upgrade on your schedule with `moin update`. See [Updates](/docs/security#updates).

## Backups

### Can a compromised server delete my backups?

Only if your S3 bucket lacks Object Lock. [Lock your bucket](/docs/backups#lock-your-bucket) in Compliance mode or enable [moin cloud backups](/docs/cloud#a-backup-your-server-cant-delete), which are append-only in 14-day locked Cloudflare R2 storage.

### Does moin back up uploaded files and volumes?

By default, moin backs up detected databases (PostgreSQL, SQLite, MySQL, MariaDB, MongoDB, ClickHouse). To also back up non-database app files and Docker volumes to your S3 bucket, set `files: true` in `moin.yml` and run `moin app deploy`. See [App files](/docs/backups#app-files).

## Teams

### Can my team deploy?

Yes. Add individual SSH keys with `moin key add anna.pub --name anna --server prod-1`, or deploy via protected Git branches by adding `follow:` to `moin.yml`. See [Teams & Agents](/docs/teams).

### Can an AI coding agent use moin?

Yes. Agents drive the CLI directly with declarative `moin.yml`, `--json`, `--yes`, and `CI=1`. Install the skill from [/skill.md](/skill.md) or see [Agents](/docs/teams#agents).

## moin cloud

### Do I need an account?

No. Every self-hosted feature (deploys, `moin.yml`, S3 backups, daily restore tests, `nftables`/Tailscale hardening, server alerts) works with zero account. Only optional [moin cloud](/docs/cloud) uses an account.

### What does moin cloud add?

Exactly two things: (1) external server-offline and 1-minute domain-down alerts (with 90-day uptime history), and (2) 14-day locked, un-deletable Cloudflare R2 off-site database backups. See [Without moin cloud](/docs/cloud#without-moin-cloud).

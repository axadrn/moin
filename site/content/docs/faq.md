---
title: "FAQ"
nav: "FAQ"
description: "Short answers about moin, requirements, security, backups, moin cloud, and the license."
group: "Docs"
order: 12
---

## moin

### What is moin?

Deploy anything, lose nothing. One binary deploys your app over SSH, encrypts backups, and restores one every day to prove it works.

### My coding agent can write Docker Compose and Caddy. Why use moin?

Writing config is easy. Keeping it safe is hard. An agent can write a `pg_dump` cron in 20 seconds, but it does not prove every morning that the backup restores into a real database.

moin does the risky steps the same safe way every time:

- **One change at a time:** per-app locks so two deploys never collide.
- **Safe deploys:** if a new version fails its check, the old one stays live.
- **Locked backups:** encrypted before upload, tested every day, and impossible for your server to delete when you lock your bucket or use moin cloud.
- **Self-healing firewall:** keeps closed ports closed every minute.
- **Built for agents and humans:** `--json` on every read, plus a TUI and local `127.0.0.1` web UI when you want to look yourself.

Install the agent skill from [/skill.md](/skill.md) or see [Agents](/docs/teams#agents).

### How is moin different from Dokploy, Coolify, or Kamal?

Dokploy and Coolify run dashboards holding SSH keys to your servers. Kamal runs over SSH for multi-server deploys without built-in backups. moin keeps zero admin ports, isolates Traefik without the Docker socket, encrypts and restore-checks backups every day, and alerts you when a server goes silent. See [Security](/docs/security) and [/compare](/compare).

### Is there a dashboard?

No web dashboard runs on your server or on `moin.run`. You get the CLI (`--json`), the 5-tab TUI (`moin`), and the local `127.0.0.1` web UI (`moin web`) on your laptop. See [CLI, TUI & Web UI](/docs/interfaces).

### Is moin open source?

Yes, Apache-2.0 at [github.com/axadrn/moin](https://github.com/axadrn/moin).

### Is there a desktop widget?

Yes, for Omarchy Linux at [github.com/axadrn/omarchy-moin](https://github.com/axadrn/omarchy-moin).

### Can I contribute?

Open an issue first (typos and broken links do not need one). A merged PR earns a [year of moin cloud free](https://github.com/axadrn/moin/discussions/178). See [CONTRIBUTING.md](https://github.com/axadrn/moin/blob/main/CONTRIBUTING.md).

### Why the name?

moin (`/mɔɪn/`) is Hamburg for hello, at any hour. Hamburg is a container port; moin ships your containers to your servers.

## Servers

### Do I need Docker?

Not on your computer. moin installs Docker 28+ on your server automatically. You only need local Docker to push a local image with `--image my-app:dev`.

### Which servers work?

Any 64-bit Linux server (Intel or ARM) reachable over SSH as root or a user with passwordless sudo.

### Does moin build on its own servers?

No. Your source goes straight to your server over SSH and builds there.

### Do I need a domain?

Not to start. Apps get `https://<app>.<ip>.sslip.io` automatically (except behind NAT, where you add your own domain).

### Where is my data?

On your server under `/var/lib/moin/apps/<app>/volumes` and Docker named volumes. Backups live in your S3 bucket, moin cloud, or both.

### Do env, domain, or password changes restart my app?

No. They save immediately and show a pending-changes count until you run `moin app restart`. See [Pending changes](/docs/deploy#pending-changes).

### Does my server update by itself?

Never. Run `moin update` when you decide. See [Updates](/docs/security#updates).

## Backups

### Can a hacked server delete my backups?

Only if your bucket is unlocked. [Lock your bucket](/docs/backups#lock-your-bucket) or enable [moin cloud backups](/docs/cloud#a-backup-your-server-cant-delete), which are append-only with a 14-day lock.

### Does moin back up my files?

By default, moin backs up databases only (SQLite, Postgres, MySQL, MariaDB, MongoDB, ClickHouse). Turn on encrypted backups for app files and volumes with `moin backup files on --app my-app --server my-server`, saved to your S3 bucket. See [App files](/docs/backups#app-files).

## Teams

### Can my team deploy?

Yes. Add SSH keys with `moin key add anna.pub --name anna --server my-server`, or deploy via protected Git branches with `moin follow`. See [Teams & Agents](/docs/teams).

### Can an AI agent use it?

Yes, straight through the CLI with `--json`, `--yes`, and `CI=1`. Install the agent skill from [/skill.md](/skill.md) or see [Agents](/docs/teams#agents).

## moin cloud

### Do I need an account?

No. Only optional [moin cloud](/docs/cloud) monitoring and off-site backups use an account.

### Who tells me when my server dies?

moin cloud (`cloud.moin.run`) sends server offline alerts and 1-minute domain uptime checks. Without it, point any uptime monitor at your domains. See [Without moin cloud](/docs/cloud#without-moin-cloud).

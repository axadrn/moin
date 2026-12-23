---
title: "FAQ"
description: "Short answers about moin, requirements, security, backups, moin cloud, and the license."
group: "Reference"
order: 5
---

## What is moin?

Deploy anything, lose nothing. One binary deploys your app over SSH, encrypts backups, and restores one every day to prove it works.

## Is there a dashboard?

No web dashboard on your server and no SaaS dashboard on moin.run. You get the CLI (`--json` for scripts and agents), the 5-tab TUI (moin), and the local 127.0.0.1 web UI (moin web) on your laptop. [CLI](/docs/cli)

## Do I need an account?

No. Only the optional headless moin cloud API (api.moin.run) uses an account. [moin cloud](/docs/cloud)

## Who tells me when my server dies?

moin cloud (api.moin.run) sends silence alerts and 1-minute domain uptime checks. Without it, point any uptime monitor at your domains—everything on your server stays free and open source. [Without moin cloud](/docs/cloud#without-moin-cloud)

## Do I need Docker?

Not on your computer—moin installs Docker 28+ on your server automatically. You only need local Docker to push a local image with `--image my-app:dev`.

## Which servers work?

Any 64-bit Linux server (Intel or ARM) reachable over SSH as root or a user with passwordless sudo.

## Does moin build on its own servers?

No. Your source goes straight to your server over SSH and builds there.

## Do I need a domain?

Not to start. Apps get `https://<app>.<ip>.sslip.io` automatically (except behind NAT, where you add your own domain).

## Where is my data?

On your server under `/var/lib/moin/apps/<app>/volumes` and Docker named volumes. Backups live in your S3 bucket and/or moin cloud.

## Can a hacked server delete my backups?

Only if your bucket is unlocked. [Lock your bucket](/docs/backups#lock-your-bucket) or enable [moin cloud backups](/docs/cloud#a-backup-your-server-cant-delete) (append-only, 14-day lock).

## Does moin back up my files?

No—databases only: SQLite, Postgres, MySQL, MariaDB, MongoDB, and ClickHouse. [Backups](/docs/backups)

## Does changing an env var restart my app?

No. `moin env set` and `moin env rm` save changes without restarting automatically, and prompt you to run `moin app restart` when you are ready. [Env vars](/docs/deploy#env-vars)

## Can my team deploy?

Yes. Add SSH keys with `moin key add anna.pub --name anna --server my-server`, or let people deploy via protected Git branches with `moin follow`. [The team](/docs/security#the-team)

## Can an AI agent use it?

Yes, straight through the CLI with `--json`, `--yes`, and `CI=1`. [AI agents](/docs/cli#ai-agents)

## How is moin different from Dokploy, Coolify, or Kamal?

Dokploy and Coolify run dashboards holding SSH keys to your servers. Kamal runs over SSH for multi-server deploys without built-in backups. moin keeps zero admin ports, isolates Traefik without the Docker socket, encrypts and restore-checks backups every day, and offers headless silence alerts. [Security table](/docs/security) · [Full sourced comparison](/compare)

## Does my server update by itself?

Never. Run `moin update` when you decide. [Updates](/docs/security#updates)

## Is moin open source?

Yes—Apache-2.0 at [github.com/axadrn/moin](https://github.com/axadrn/moin).

## Is there a desktop widget?

Yes, for Omarchy Linux: [github.com/axadrn/omarchy-moin](https://github.com/axadrn/omarchy-moin).

## Can I contribute?

Open an issue first (typos/broken links don't need one). A merged PR earns a [year of moin cloud free](https://github.com/axadrn/moin/discussions/178). See [CONTRIBUTING.md](https://github.com/axadrn/moin/blob/main/CONTRIBUTING.md).

## Why the name?

**moin** /mɔɪn/ is Hamburg for hello, at any hour. Hamburg is a container port; moin ships your containers to your servers.

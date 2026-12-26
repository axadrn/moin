---
title: "Introduction"
nav: "Introduction"
description: "Put your app on your own server over SSH, with locked backups tested every day and optional alerts."
group: "Docs"
order: 0
---

moin puts your app on your own server. You type one command and your app is live. It is free and open source.

You run moin on your laptop over SSH. There is no web dashboard holding your keys, no control panel on your server, and no lock-in.

## How moin works

- **One program, two places.** On your computer: commands in your terminal, an interactive terminal screen, and a local web page on `127.0.0.1`. On your server: deploys plus a small background program (`moin daemon`) for backups, daily restore checks, and reports.
- **Only you give commands.** Commands go one way over SSH. moin cloud can't command your server.
- **Backups that work.** moin backs up your databases (SQLite, Postgres, MySQL, MariaDB, MongoDB, ClickHouse) and optional [app files](/docs/backups#app-files), locks every copy, and restore-tests one every day.
- **moin cloud is optional.** Add [moin cloud](/docs/cloud) for 1-minute uptime checks, server offline alerts, public status pages, cron heartbeats, and un-deletable off-site backups.

## Reading map

- [Quickstart](/docs/getting-started): fresh server to live HTTPS app in two minutes.
- [CLI, TUI & Web UI](/docs/interfaces): terminal commands, interactive terminal screen, and local `127.0.0.1` web page.
- [Deploy](/docs/deploy): six ways to deploy, domains, env vars, rollbacks, logs, and Compose export.
- [Backups](/docs/backups): databases, app files, daily restore tests, and full server recovery.
- [Security](/docs/security): Tailscale SSH, Cloudflare Tunnel, nftables, and secrets.
- [CLI Reference](/docs/cli): every command, flag, and `--json` for scripts and AI agents.

## More

- **New to servers?** Read [Basics](/docs/basics) for plain-English server fundamentals.
- **Deploying a framework?** Follow [Guides](/docs/guides) for step-by-step walkthroughs.
- **Ready-to-run apps?** Browse the [Catalog](/docs/catalog) for Umami, n8n, Grafana, Vaultwarden, and more.

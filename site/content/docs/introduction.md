---
title: "Introduction"
nav: "Introduction"
description: "moin deploys your apps to your own Linux server over SSH, with HTTPS, databases, and backups that are test-restored every day."
group: "Docs"
order: 0
---

moin puts your apps on your own Linux server. You run one command on your computer, moin does the rest over SSH.

| You get | How |
| --- | --- |
| [Deploys & Rollbacks](/docs/deploy) | Your git commit goes live without downtime. If it breaks, the old version stays up. |
| [Backups & Restores](/docs/backups) | Databases are found automatically, encrypted, sent to your S3 bucket, and test-restored every day. |
| [Domains & HTTPS](/docs/apps#domains) | Write the domain in `moin.yml`. Traefik gets the Let's Encrypt certificate. |
| [Firewall & Private SSH](/docs/security#close-ssh) | `moin server secure` closes public SSH. You get in over Tailscale. |
| [Alerts & Checks](/docs/cloud#alerts) | Telegram, Slack, Discord, email, or a webhook when something breaks. |

## How it works

```text
┌───────────────┐        ┌─────────────────┐        ┌────────────────┐
│ Your computer │  SSH   │ Your server     │  age   │ Your S3 bucket │
│ moin CLI      │───────▶│ Docker, Traefik │───────▶│ encrypted      │
│ your SSH key  │        │ moin-daemon     │        │ backups        │
└───────────────┘        └─────────────────┘        └────────────────┘
```

- **Your server takes commands from your SSH key only.** There is no web dashboard on it and no open admin port.
- **One file in your repo describes the app.** `moin.yml` says how it is built, where it runs, and when it deploys. It is in Git, so your server matches your commit.
- **Any stack works.** Node.js, Python, PHP, Go, your own `Dockerfile`, or a whole `compose.yml`. If it runs in Docker, it runs on moin.
- **`moin-daemon` runs on the server.** It makes the backups, tests them, and sends alerts.
- **[moin cloud](/docs/cloud) is optional.** It tells you when the whole server is down and keeps a locked copy of your backups. It cannot log in to your server.

## Why Docker

moin runs every app in a Docker container, for two reasons:

- **Every app works the same way.** Go, Node.js, PHP, or a finished image: build, start, health check, and rollback are always the same steps.
- **You can leave.** Run `moin app compose`. It prints a normal Compose file for `docker compose up`. A Railpack app also needs its image from the server.

You do not need Docker on your computer. moin builds on the server.

## Next

Start with the [Quickstart](/docs/getting-started). To see every command moin runs on your server, read [What moin runs](/docs/what-moin-runs).

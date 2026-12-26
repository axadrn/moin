---
title: "Ports and the firewall"
nav: "Ports & firewall"
description: "A port is a door of your server. Bots knock within minutes. Which doors a fresh server has open. Why Docker walks past ufw. What moin closes."
group: "Basics"
order: 7
---

Your server has one IP address and many numbered doors called ports. Programs listen on ports so visitors can reach them.

```text
203.0.113.7
├── 22    SSH, for you
├── 80    the web, plain
├── 443   the web, with HTTPS
└── 5432  Postgres, if it listens there
```

## Fresh server

A fresh VPS opens port 22 for SSH and usually has no firewall yet. Any program that listens on the public address (including a database) is reachable from the entire internet.

## Why close ports

Bots scan every IP on the internet all day, hitting a new server within minutes to try SSH logins, databases, and admin pages. Every open door is a risk from a bug or weak setting. Open only what visitors need (80 and 443 for the web) and shut the rest.

## The firewall

A firewall lets allowed traffic in and drops everything else. On Ubuntu, people often use `ufw`:

```bash
ufw default deny incoming
ufw allow 22
ufw allow 80
ufw allow 443
ufw enable
```

That looks safe, but it has one major hole.

### Docker skips ufw

Any port published in `compose.yml` skips `ufw`:

```yaml
services:
  db:
    image: postgres:17
    ports:
      - "5432:5432"
```

Docker writes its own firewall rules before `ufw` sees container traffic, so port 5432 is open to the internet even when `ufw` says it is closed. Never publish database ports; services in the same compose file already reach each other by name (`db:5432`).

## What moin does

moin sets up Linux's built-in firewall (`nftables`) so it guards both the server and published container ports, and Docker cannot walk past it. You do not need `ufw` beside it.

- **After your first deploy:** moin asks to move SSH onto Tailscale so public port 22 closes. [Tailscale](/docs/basics/tailscale)
- **With `moin server secure --server my-server`:** every other public port closes (including published ports like `5432`), while your tailnet still reaches them.
- **With a Cloudflare Tunnel:** ports 80 and 443 close too, leaving zero open doors for public web, SSH, or other TCP connections. [Cloudflare Tunnel](/docs/basics/cloudflare-tunnel)

Tailscale keeps `41641/udp` open for direct connections. moin does not touch your provider's cloud firewall; if you use one, allow 80 and 443 while serving web traffic directly.

## Locked out?

Any moin firewall change that could lock you out rolls back after 2 minutes unless a new SSH check succeeds. Your provider's web console also always works:

```bash
/usr/local/bin/moin daemon unlock
```

That reopens port 22. [The way back in](/docs/security#the-way-back-in)

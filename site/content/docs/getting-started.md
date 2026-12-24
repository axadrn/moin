---
title: "Quickstart"
nav: "Quickstart"
description: "From a fresh server to a live app in two minutes. Two commands: moin server add, then moin app deploy."
group: "Docs"
order: 1
---

moin deploys your app to your own server over SSH. It finds every database, encrypts backups, and restores one every day to prove it works.

You need a 64-bit Linux server (Intel or ARM) with SSH and your app in a git repository. There is no account to create and no Docker to install on your computer.

If servers are new to you, start with [From zero to live](/docs/basics/from-zero-to-live).

## 1. Install moin

```bash
curl -fsSL https://moin.run/cli.sh | sh
```

The installer downloads the newest release and verifies its signature before writing it to `/usr/local/bin` (or `~/.local/bin`). It needs `ssh-keygen` from OpenSSH 8.1 or newer. See [Updates](/docs/security#updates).

## 2. Add your server

```bash
moin server add root@203.0.113.7
```

This installs Docker and moin, starts `moin-daemon`, and asks for a short server name stored on the server. You can pass `user@host`, an IP, a tailnet name, or a host from `~/.ssh/config`. In scripts, add `--name my-server --yes`.

```text
✓ my-server runs moin now. Deploy an app from its folder: moin app deploy --app <app> --server my-server
```

## 3. Deploy

From your app's git folder, run:

```bash
cd my-app
moin app deploy --app my-app --server my-server
```

moin sends the last commit over SSH and builds it on the server using `compose.yml`, a `Dockerfile`, or [Railpack](https://railpack.com). It starts the app behind the [proxy](/docs/basics/proxy) and prints a live HTTPS address using `sslip.io`.

```text
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
```

On a server behind NAT (such as AWS EC2, Google Cloud, or Azure), add your own domain right away with `moin domain add my-app.example.com --app my-app --server my-server`.

## 4. Close public SSH

Install [Tailscale](https://tailscale.com/download) on your computer and sign in first. After the first deploy, moin asks to move SSH onto your tailnet:

```text
? Close public SSH, only Tailscale from now on? [y/N]
```

Press `y` and moin joins the server to your tailnet, confirms a fresh SSH connection over Tailscale, and closes public port 22. If you cannot reconnect within two minutes, port 22 reopens automatically. See [SSH only over Tailscale](/docs/security#ssh-only-over-tailscale).

## 5. Back it up

```bash
moin backup set --server my-server --bucket backups
```

moin asks for your S3-compatible endpoint, access key, and secret key without echoing them into shell history. It verifies the bucket, checks whether it is [locked](/docs/backups#lock-your-bucket), and shows your post-quantum backup key once so you can save it in your password manager.

Every database (SQLite, Postgres, MySQL, MariaDB, MongoDB, and ClickHouse) now backs up every hour and restores once a day to prove it works. See [Backups](/docs/backups).

## 6. Watch it

A dead server cannot send alerts. Connect the optional headless moin cloud API (`api.moin.run`) for 1-minute domain uptime checks, silence alerts, and append-only backups:

```bash
moin cloud connect --server my-server
```

If you prefer not to use it, point any uptime monitor at your domains. See [moin cloud](/docs/cloud).

## 7. Add your domain

```bash
moin domain add my-app.example.com --app my-app --server my-server
```

Point an A record at your server's IP address. Let's Encrypt issues and renews the certificate automatically. See [Domains](/docs/deploy#domains).

## Choose your interface

The single `moin` binary gives you a CLI, a 5-tab terminal UI, and a local web UI on `127.0.0.1`. All three drive your servers the exact same way over SSH. See [CLI, TUI & Web UI](/docs/interfaces).

## If something breaks

If `ssh root@203.0.113.7` fails, fix SSH first because moin uses the same connection. Non-root users need passwordless sudo.

When a build or start fails, the previous deploy stays live and moin prints the logs. If setup stops halfway, simply run `moin server add root@203.0.113.7` again.

If the signature check fails, verify `ssh -V` reports OpenSSH 8.1 or newer. If you ever get locked out after closing SSH, open your provider's web console and run `/usr/local/bin/moin daemon unlock`. See [The way back in](/docs/security#the-way-back-in).

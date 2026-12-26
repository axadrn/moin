---
title: "Quickstart"
nav: "Quickstart"
description: "Put your first app online in two minutes. Two commands: moin server add, then moin app deploy."
group: "Docs"
order: 1
---

Put your first app online. You need a 64-bit Linux server (Intel or ARM) over SSH and an app in git. No account, and no Docker on your computer.

New to servers? Start with [From zero to live](/docs/basics/from-zero-to-live).

```text
┌──────────────┐   ┌───────────────┐   ┌────────────────┐
│ 1. Install   │──▶│ 2. Add server │──▶│ 3. Deploy      │
│    moin CLI  │   │    over SSH   │   │    & back up   │
└──────────────┘   └───────────────┘   └────────────────┘
```

## 1. Install

```bash
curl -fsSL https://moin.run/cli.sh | sh
```

Verifies the signed release with `ssh-keygen` (OpenSSH 8.1+) and installs to `/usr/local/bin` (or `~/.local/bin`). See [Updates](/docs/security#updates).

## 2. Add a server

Add an existing server over SSH (pass `user@host`, an IP, a tailnet name, or a `~/.ssh/config` host; add `--name my-server --yes` in scripts):

```bash
moin server add root@203.0.113.7
```

Or create a fresh Ubuntu server at Hetzner, DigitalOcean, Vultr, Linode, Scaleway, or UpCloud right from your CLI, TUI, or `moin web` (**Create server**):

```bash
moin server create
moin server create --provider hetzner --name my-server --place fsn1 --size cx23
```

In a terminal or `moin web`, moin asks for your API token, shows every location and server size (CPU, memory, and price) from your provider, adds your SSH key, waits for the server to boot, and sets it up automatically. Your API token stays on your computer, is never saved to disk, and moin never deletes servers.

## 3. Deploy

From your app's git folder:

```bash
cd my-app
moin app deploy --app my-app --server my-server
```

moin sends your last commit over SSH, builds with `compose.yml`, a `Dockerfile`, or [Railpack](https://railpack.com), and prints a live HTTPS link (`https://my-app.<ip>.sslip.io`). Behind NAT (AWS, GCP, Azure), add your own domain in step 7.

## 4. Close SSH

Install [Tailscale](https://tailscale.com/download) and sign in on your computer first. After your first deploy, press `y` when moin asks to move SSH onto Tailscale (or run `moin server secure --server my-server`).

moin verifies Tailscale SSH before closing port 22, and reopens it automatically after two minutes if confirmation fails. See [SSH only over Tailscale](/docs/security#ssh-only-over-tailscale).

## 5. Back up

```bash
moin backup set --server my-server --bucket backups
```

moin asks for your bucket details without saving them in shell history, checks whether the bucket is [locked](/docs/backups#lock-your-bucket), and shows your backup key once (save it in your password manager). Databases back up every hour and are restore-tested every day. See [Backups](/docs/backups).

## 6. Watch it

Connect [moin cloud](/docs/cloud) for server offline alerts, 1-minute domain uptime checks, and backups your server can't delete:

```bash
moin cloud connect --server my-server
```

Without moin cloud, point any uptime monitor at your domains.

## 7. Add a domain

```bash
moin domain add my-app.example.com --app my-app --server my-server
moin app restart --app my-app --server my-server
```

Point an A record at your server's IP, then restart the app. Let's Encrypt gets and renews HTTPS automatically. See [Domains](/docs/deploy#domains) and [CLI, TUI & Web UI](/docs/interfaces).

## If it breaks

- **Can't connect?** Test `ssh root@203.0.113.7` first (non-root users need passwordless sudo).
- **Build failed?** Your old version stays live and moin prints the logs.
- **Setup stopped?** Run `moin server add root@203.0.113.7` again.
- **Signature check failed?** Check `ssh -V` is OpenSSH 8.1+.
- **Locked out?** Run `/usr/local/bin/moin daemon unlock` in your provider's web console. See [The way back in](/docs/security#the-way-back-in).

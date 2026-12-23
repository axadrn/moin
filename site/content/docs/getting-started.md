---
title: "Get started"
description: "From a fresh server to a live app in two minutes. Two commands: moin server add, then moin app deploy."
group: "Start"
order: 1
---

moin deploys your app to your own server over SSH. It finds every database, encrypts backups, and restores one every day to prove it works.

You need a 64-bit Linux server (Intel or ARM) with SSH and your app in a git repository. No account. No Docker on your computer.

New to servers? Read [Basics](/docs/basics/servers) or [From zero to live](/docs/basics/from-zero-to-live).

## 1. Install moin

```bash
curl -fsSL https://moin.run/cli.sh | sh
```

It downloads the newest release and checks its signature before installing into `/usr/local/bin` (or `~/.local/bin`). It needs `ssh-keygen` from OpenSSH 8.1 or newer. [Updates](/docs/security#updates)

## 2. Add your server

```bash
moin server add root@203.0.113.7
```

It installs Docker and `moin`, starts `moin-daemon`, and asks for a short server name (stored on the server). Use `user@host`, an IP, a tailnet name, or a `~/.ssh/config` host; in scripts pass `--name my-server --yes`.

```text
✓ my-server runs moin now. Deploy an app from its folder: moin app deploy --app <app> --server my-server
```

## 3. Deploy

From your app's git folder:

```bash
cd my-app
moin app deploy --app my-app --server my-server
```

moin sends the last commit over SSH, builds it on the server (`compose.yml`, `Dockerfile`, or [Railpack](https://railpack.com)), starts it behind the [proxy](/docs/basics/proxy), and prints an HTTPS address (`*.sslip.io`, no DNS needed).

```text
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
```

On a server behind NAT (AWS EC2, Google Cloud, Azure), add your own domain right away: `moin domain add my-app.example.com --app my-app --server my-server`. [Your own domain](/docs/basics/dns#your-own-domain)

## 4. Close public SSH

Install [Tailscale](https://tailscale.com/download) on your computer and log in first. After the first deploy, moin asks:

```text
? Close public SSH, only Tailscale from now on? [y/N]
```

Press `y`. moin joins the server to your tailnet, verifies a new SSH session over Tailscale, and closes public port 22. If you can't get back in within 2 minutes, port 22 reopens automatically. [SSH only over Tailscale](/docs/security#ssh-only-over-tailscale)

## 5. Back it up

```bash
moin backup set --server my-server --bucket backups
```

moin asks for your S3-compatible endpoint, access key, and secret key (never in shell history). It verifies the bucket, checks whether it is [locked](/docs/backups#lock-your-bucket), and shows your post-quantum backup key once—save it in your password manager and paste it back to confirm.

Every database (SQLite, Postgres, MySQL, MariaDB, MongoDB, ClickHouse) now backs up hourly and restores once a day to prove it works. [Backups](/docs/backups)

## 6. Watch it

A dead server can't send alerts. Connect the optional headless `moin cloud` API (`api.moin.run`) for 1-minute domain uptime checks, silence alerts, and append-only backups:

```bash
moin cloud connect --server my-server
```

Without it, point any uptime monitor at your domains. [moin cloud](/docs/cloud)

## 7. Add your domain

```bash
moin domain add my-app.example.com --app my-app --server my-server
```

Point an `A` record at your server's IP. Let's Encrypt issues the certificate automatically. [Domains](/docs/deploy#domains)

## CLI, TUI & Web UI

One `moin` binary gives you three interfaces on your computer. All three run the exact same commands over SSH:

- **CLI**: `moin app deploy`, `moin backup`, and `--json` for scripts and AI agents. [CLI reference](/docs/cli)
- **TUI**: `moin` alone opens a live 5-tab terminal UI (`Apps`, `Servers`, `Backups`, `Catalog`, `Cloud`) with `ctrl+k` command palette. [The terminal UI](/docs/cli#the-terminal-ui)
- **Web UI**: `moin web` opens the matching 5-tab UI only on `127.0.0.1` with a live CLI command preview, copy-only Type-to-Confirm dialogs, `Tailscale` / `Cloudflare Tunnel` / `moin cloud` indicators, and backup `Where` (`bucket`, `moin cloud`, or `both`). [The local web UI](/docs/cli#the-local-web-ui)

On Omarchy Linux, you can also keep an eye on your servers from the desktop bar widget: [github.com/axadrn/omarchy-moin](https://github.com/axadrn/omarchy-moin).

## If something breaks

- **`ssh root@203.0.113.7` fails.** Fix SSH first; moin uses the same path.
- **Not root.** moin runs `sudo` automatically (requires passwordless `sudo`).
- **Build or start fails.** The previous deploy keeps running and moin prints the logs.
- **Setup stops halfway.** Re-run `moin server add root@203.0.113.7`.
- **Signature check fails.** Check `ssh -V` (needs OpenSSH 8.1+).
- **Locked out after closing SSH.** In your provider's web console, run `/usr/local/bin/moin daemon unlock`. [The way back in](/docs/security#the-way-back-in)

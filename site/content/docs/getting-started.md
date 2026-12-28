---
title: "Quickstart"
nav: "Quickstart"
description: "Provision a fresh Ubuntu or Debian Linux VPS with moin server add, create moin.yml with moin init, deploy with zero downtime, lock down SSH, and enable S3 backups."
group: "Docs"
order: 1
---

Go from a fresh 64-bit Ubuntu or Debian Linux VPS (Hetzner, DigitalOcean, Vultr, Linode, Scaleway, OVHcloud, Netcup) to a live HTTPS app with daily restore-tested backups. You need SSH access as `root` (or a user with passwordless `sudo`) and an app in git. No account and no local Docker required.

```text
┌────────────────┐   ┌────────────────┐   ┌────────────────┐   ┌────────────────┐
│ 1. server add  │──▶│ 2. moin init   │──▶│ 3. app deploy  │──▶│ 4. secure +    │
│    over SSH    │   │    (moin.yml)  │   │    HTTPS live  │   │    S3 backups  │
└────────────────┘   └────────────────┘   └────────────────┘   └────────────────┘
```

## 1. Install the CLI

```bash
curl -fsSL https://moin.run/cli.sh | sh
```

The installer verifies the Ed25519 signature and SHA-256 checksum using `ssh-keygen` (OpenSSH 8.1+) and installs `moin` to `/usr/local/bin` (or `~/.local/bin`). See [Updates](/docs/security#updates).

## 2. Add your Linux VPS

Spin up a fresh 64-bit Ubuntu or Debian VPS at Hetzner, DigitalOcean, Vultr, Linode, Scaleway, OVHcloud, or Netcup with your SSH key, then register it:

```bash
moin server add root@203.0.113.7
```

Pass `user@host`, an IP address, a Tailscale hostname, or a `~/.ssh/config` alias (add `--name my-server --yes` in scripts). moin installs Docker 28+ if missing, uploads the verified `/usr/local/bin/moin` binary, writes `/etc/moin/config.yml`, and enables `moin-daemon.service`.

## 3. Create `moin.yml`

Inside your app's git repository, generate `moin.yml` and commit it:

```bash
cd my-app
moin init
git add moin.yml && git commit -m "add moin.yml"
```

`moin init` asks for your app name, target server, optional custom domains, and backup schedule (`hourly`, `15m`, `daily`, or `off`), then writes a clean `moin.yml`:

```yaml
app: my-app
server: my-server
domains:
  - my-app.example.com
backups: hourly
```

Want to deploy one of the 8 built-in developer tools instead? Run `moin init --catalog umami` to scaffold a standard `compose.yml` and `moin.yml`. See [Catalog](/docs/catalog).

## 4. Deploy

```bash
moin app deploy
```

moin verifies `moin.yml` is committed, streams `git archive HEAD` over SSH, syncs your domains, networks, backup schedule, and `follow` rules from `moin.yml`, builds using `compose.yml`, a `Dockerfile`, or `Railpack`, starts `traefik:v3.8.3`, and prints your live HTTPS URL.

- **With a domain in `moin.yml`:** point an `A` (and `AAAA`) DNS record at your server's IP. Traefik requests and renews Let's Encrypt TLS certificates automatically.
- **Without a domain:** moin serves an instant HTTPS link at `https://my-app.<ip>.sslip.io` (behind NAT such as AWS, GCP, or Azure, add a real domain in `moin.yml`).

If your app needs secrets, set them write-only over SSH and restart:

```bash
moin env set DATABASE_URL --app my-app --server my-server
moin app restart --app my-app --server my-server
```

## 5. Lock down SSH and firewall

Install [Tailscale](https://tailscale.com/download) and sign in on your computer first, then lock down the VPS:

```bash
moin server secure --server my-server
```

moin moves SSH onto your Tailscale tailnet, loads an `nftables` firewall that blocks all other inbound ports (including published Docker ports), and optionally connects a Cloudflare Tunnel so ports 80 and 443 close too. A 2-minute systemd guard timer reopens port 22 automatically if Tailscale SSH confirmation fails. See [SSH only over Tailscale](/docs/security#ssh-only-over-tailscale).

## 6. Enable S3 backups

Connect any S3-compatible bucket (Cloudflare R2, AWS S3, Backblaze B2, Hetzner Object Storage, or MinIO):

```bash
moin backup set --server my-server --bucket backups
```

moin prompts for endpoint, access key, and secret key without storing them in shell history, verifies whether Object Lock is active ([Lock your bucket](/docs/backups#lock-your-bucket)), and displays your post-quantum `age` backup key once (save it in your password manager). Detected PostgreSQL, SQLite, MySQL, MariaDB, MongoDB, and ClickHouse databases back up on your `moin.yml` schedule and are restore-tested in a throwaway container every day. See [Backups](/docs/backups).

## 7. Optional: connect moin cloud

A dead server cannot tell you it died. Connect [moin cloud](/docs/cloud) for external server-offline alerts, 1-minute domain-down alerts, and 14-day locked Cloudflare R2 off-site database backups:

```bash
moin cloud connect --server my-server
```

## Troubleshooting

- **SSH fails:** test `ssh root@203.0.113.7` first (non-root users need passwordless `sudo`).
- **Build or healthcheck fails:** the previous container stays live and moin prints the failing logs (`moin app history v2 --app my-app --server my-server`).
- **Setup interrupted:** rerun `moin server add root@203.0.113.7`.
- **Signature check failed:** confirm `ssh -V` is OpenSSH 8.1 or newer.
- **Locked out of SSH:** open your VPS provider's web console as root and run `/usr/local/bin/moin daemon unlock`. See [The way back in](/docs/security#the-way-back-in).

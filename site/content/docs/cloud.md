---
title: "moin cloud"
nav: "moin cloud"
description: "Optional companion service that does two things: external server-offline and 1-minute domain-down alerts, plus 14-day locked un-deletable Cloudflare R2 off-site database backups. 30 days free, then $49/year or $7/month."
group: "Docs"
order: 8
---

A dead server cannot tell you it is dead, and a compromised server can delete unlocked backups. `moin cloud` solves those exact two problems from outside your server:

1. **External server-offline and 1-minute domain-down alerts:** detects when your server stops reporting (3 missed 1-minute reports) or any app domain goes down (3 failed 1-minute HTTP checks, with 90-day uptime history).
2. **14-day locked, un-deletable Cloudflare R2 off-site backups:** keeps append-only, post-quantum `age`-encrypted copies of your databases in locked Cloudflare R2 storage that even root on your server cannot overwrite or delete.

There is no web dashboard. You open the browser only to sign in or manage billing; everything else runs in the CLI, TUI, and `moin web`.

```text
┌─────────────┐                  ┌────────────┐   ┌───────────────────────────┐
│ Your server ├─ 1m reports ────▶│            ├──▶│ External alerts           │
│ (outbound   │  + encrypted DB  │ moin cloud │   │ server offline,           │
│  HTTPS)     │    backups       │ (no SSH)   │   │ 1-min domain down         │
└─────────────┘                  │            │   └───────────────────────────┘
                                 │            │   ┌───────────────────────────┐
                                 │            ├──▶│ Locked R2 off-site backup │
                                 │            │   │ 14-day lock, append-only  │
                                 └────────────┘   └───────────────────────────┘
```

## Start

```bash
moin cloud connect --server prod-1
```

On first sign-in, your browser opens to approve a one-time code via GitHub or email. Your server receives a one-way reporting token and begins sending 1-minute status reports over HTTPS.

```bash
moin cloud                              # connected servers, 30d uptime, plan (--json for 24h/7d/30d/90d)
moin cloud billing                      # open Stripe Checkout or Billing Portal (--no-open, --json)
moin cloud disconnect --server prod-1   # stop reporting and cloud backups (--yes in scripts)
moin cloud logout                       # sign this computer out (servers keep reporting)
```

## Alerts

Each incident alerts once when it starts and once when it clears.

```text
┌───────────────────────────┐
│ Your server (while alive) ├────┐
│ crash, disk >= 90%,       │    │      ┌─────────────────┐
│ failed backup or check    │    ├─────▶│ Your channels   │
└───────────────────────────┘    │      │ Telegram, Slack │
                                 │      │ Discord, email, │
┌───────────────────────────┐    │      │ webhooks        │
│ moin cloud (from outside) ├────┘      └─────────────────┘
│ server offline (3m),      │
│ domain down (1m checks)   │
└───────────────────────────┘
```

| Source | Alerts on |
| --- | --- |
| Server daemon (while alive) | Failed backup or restore check, S3 bucket error, crashing container, disk >= 90%, invalid `/etc/moin/config.yml`, Tailscale down or key expiring, TLS cert expiring within 14 days, failed `follow:` deploy, `moin cloud` unreachable |
| `moin cloud` (from outside) | Server offline (3 missed 1-minute reports), domain down (3 failed 1-minute checks; HTTP `401` counts as up) |

Add alert channels per server; each 1-minute report delivers channel routing to `moin cloud` in memory only (never stored on disk):

```bash
moin alert add telegram --server prod-1
moin alert add email --server prod-1 --to ada@example.com --smtp smtp.example.com:587 --user alerts@example.com
```

Slack, Discord, and HMAC-signed webhooks also work. Webhooks require public `https://` with no redirects; SMTP requires STARTTLS or TLS. See [alert in the CLI Reference](/docs/cli#alert).

### Webhooks

Every webhook receives a signed JSON `POST` (`X-Moin-Signature: sha256=<hex>`):

```json
{
  "event": "disk",
  "server": "prod-1",
  "app": "",
  "title": "the disk is 93% full",
  "text": "Backups and deploys stop when it is full.",
  "ok": false
}
```

Events: `silent`, `down`, `disk`, `crash`, `backup`, `bucket`, `check`, `check-late`, `cloud-backup`, `deploy`, `config`, `security`, `tailnet`, `certificate`, `cloud`, `test`. Recovery sets `"ok": true` (server-originated recoveries also prefix `title` with `over:`).

```go
func signed(r *http.Request, secret string) ([]byte, bool) {
	body, _ := io.ReadAll(r.Body)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return body, hmac.Equal([]byte(r.Header.Get("X-Moin-Signature")), []byte("sha256="+hex.EncodeToString(mac.Sum(nil))))
}
```

Return any `2xx` status. Signing secrets are shown once and saved root-only in `/etc/moin/config.yml`.

## Cloud backups

### A backup your server can't delete

On a trial or paid plan, scheduled **database** backups upload to locked Cloudflare R2 in `moin cloud` (alongside your own S3 bucket, or as your sole destination if you have no bucket). App files (`files: true`) go to your own S3 bucket only.

Every backup is encrypted on your server with post-quantum `age` (ChaCha20-Poly1305 + ML-KEM-768 + X25519) before upload, so `moin cloud` cannot read your data. Your server can upload once and can never list, overwrite, or delete backups. Backups stay locked for 14 days in Cloudflare R2, and the newest backup per database is always kept.

```bash
moin backup --app shop --server prod-1
moin backup restore --app shop --server prod-1 --to <backup>
```

Restoring from `moin cloud` requires your private `age` backup key (`--key-file` in scripts) and works on a replacement server with `--from <old-server>`.

### How uploads and restores work

After a local database dump finishes, `moin-daemon` requests a single-use 15-minute presigned HTTPS `PUT` URL bound to the exact byte length, uploads the encrypted object straight to Cloudflare R2 (with redirects disabled), and confirms completion. During `moin backup restore`, your CLI requests a 5-minute presigned `GET` URL and passes it over SSH so backup bytes stream directly from R2 to your server without touching your computer or `moin cloud`'s app server.

Limits: up to 1 backup per hour per database (without your own bucket, `backups: 15m` also runs hourly), 5 GB storage during the 30-day trial, 50 GB on the paid plan. When the trial or plan ends, uploads stop, and `moin backup` says so.

## Pricing

Free for 30 days from your first server's first report (no credit card required, 5 GB off-site backups). Then **$7/month** or **$49/year** covering all your servers and apps with 50 GB fair-use Cloudflare R2 backups, billed through Stripe (`moin cloud billing`).

Share a deploy, report a confirmed bug, or merge a pull request to earn a [year of moin cloud free](https://github.com/axadrn/moin/discussions/178). If your subscription lapses, your apps and S3 backups keep running untouched; external alerts and new cloud uploads pause, and existing cloud backups remain downloadable for 30 days before deletion.

## Privacy

`moin cloud` stores only operational metadata from daemon reports (server names, `moin` version, app names, deploy state, domains, backup timestamps/sizes, daily restore results, and uptime checks). It never receives app data, env vars, database contents, passwords, SSH keys, or backup keys, and alert channel credentials remain in memory only.

`moin cloud` holds no SSH keys and can never command your server. If `cloud.moin.run` is unreachable, your servers keep running, alert locally after 5 failed reports, and suppress false server-offline alerts.

### Sessions

Your email address identifies your workspace (GitHub and email sign-in share the same workspace). Sessions last one year in `~/.config/moin/cloud.json`, stored server-side only as SHA-256 hashes. `moin cloud logout` signs out your computer without stopping server reports.

## Without moin cloud

moin is completely free and open source without `moin cloud`: SSH deploys, `moin.yml`, S3 backups (Cloudflare R2, AWS S3, Backblaze B2, Hetzner Object Storage), daily restore checks, `nftables` + Tailscale hardening, and server-side alerts all work without an account.

| Capability | Without `moin cloud` | With `moin cloud` |
| --- | --- | --- |
| External server-offline alert | Bring your own monitor | Built in (after 3 missed 1-min reports) |
| 1-min domain checks + 90-day uptime | Bring your own monitor | Built in (24h, 7d, 30d, 90d) |
| Un-deletable off-site DB backup | [Lock your own S3 bucket](/docs/backups#lock-your-bucket) | Built in (14-day locked Cloudflare R2) |
| DB backups without an S3 bucket | No | Yes (50 GB fair-use R2) |
| Email alerts without your own SMTP | No | Yes |

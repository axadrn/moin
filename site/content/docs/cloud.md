---
title: "moin cloud"
nav: "moin cloud"
description: "1-minute uptime checks, 90-day uptime history, public status pages, missed job alerts, server offline alerts, and locked off-site backups even root can't delete. 30 days free, then $49/year or $7/month."
group: "Docs"
order: 7
---

A dead server can't tell you it's dead. moin cloud watches from outside, alerts you when a server or domain goes down, and keeps locked off-site backups your server can't delete.

There is no web dashboard. You only open the browser to sign in; everything else lives in the CLI, TUI, and `moin web`.

```text
┌─────────────┐            ┌────────┐   ┌─────────────────┐
│ Your server ├─ reports ─▶│        ├──▶│ Alerts          │
│ (every 1m)  │  & backups │  moin  │   │ silent, down,   │
└─────────────┘            │ cloud  │   │ late cron job   │
                           │        │   └─────────────────┘
                           │        │   ┌─────────────────┐
                           │  (no   ├──▶│ status.moin.run │
                           │  SSH)  │   │ public uptime   │
┌─────────────┐            │        │   └─────────────────┘
│ Cron jobs   ├── ping ───▶│        │   ┌─────────────────┐
│ (heartbeat) │            │        ├──▶│ Locked backups  │
└─────────────┘            │        │   │ locked 14 days  │
                           └────────┘   └─────────────────┘
```

## Start

```bash
moin cloud connect --server my-server
```

On first sign-in, your browser opens to approve a one-time code with GitHub or an email link. Your server gets its token and reports every minute.

```bash
moin cloud                                # servers, 30d uptime, plan, trial days (--json for 24h/7d/30d/90d)
moin cloud billing                        # open Stripe Checkout or Billing Portal (--no-open, --json)
moin cloud disconnect --server my-server  # stop reporting (--yes in scripts)
moin cloud logout                         # sign this computer out (servers keep reporting)
```

## Public status pages

Plain HTML and CSS pages (no JavaScript) at `https://status.moin.run/<slug>` showing live state, 24h/7d/30d/90d uptime, and up to 20 recent incidents from the last 90 days.

```bash
moin cloud status add my-app --title "My App" --domains app.example.com,api.example.com
moin cloud status
moin cloud status rm my-app
```

Visitors see only the domains you pick (never server names, app names, or your email). Slugs use lowercase letters, digits, and dashes (up to 20 pages, 50 domains each, 30-second cache). Unpublish anytime with `--off` (`--on` to publish again).

## Cron heartbeats

A broken job can't tell you it broke. Have it ping a secret URL when it finishes, and get alerted if it's late:

```bash
moin cloud heartbeat add nightly-job --every 1d --grace 15m
moin cloud heartbeat
moin cloud heartbeat rm nightly-job
```

```bash
0 3 * * * /usr/local/bin/nightly-job && curl -fsS https://cloud.moin.run/hb/<token>
```

Set `--every` (`1m` to `31d`) and `--grace` (default `5m`, up to `24h`; up to 100 heartbeats). The ping URL is shown once (stored only as a SHA-256 hash) and accepts `GET` or `POST`. Missing `interval + grace` alerts every channel (`event: "heartbeat"`), and recovery sends how long it was overdue.

## Alerts

Each problem alerts once when it starts and once when it clears.

```text
┌───────────────────────────┐
│ Your server (while alive) ├────┐
│ crash, disk full,         │    │      ┌─────────────────┐
│ failed backup or check    │    ├─────▶│ Your alerts     │
└───────────────────────────┘    │      │ Telegram, Slack │
                                 │      │ Discord, email, │
┌───────────────────────────┐    │      │ webhooks        │
│ moin cloud (from outside) ├────┘      └─────────────────┘
│ server silent, site down, │
│ missed cron job           │
└───────────────────────────┘
```

| Source | Alerts on |
| --- | --- |
| Server daemon (while alive) | Failed backup or restore check, bucket error, crashing app, disk ≥ 90%, config mistake, Tailscale down/expiring, cert expiring within 14 days, failed `moin follow`, `moin cloud` unreachable |
| moin cloud (from outside) | Server silent (3 missed reports), domain down (3 failed 1-min checks; 401 counts as up), missed cron heartbeat |

Add channels per server; every report carries them to moin cloud over HTTPS (in memory only):

```bash
moin alert add telegram --server my-server
moin alert add email --server my-server --to ada@example.com --smtp smtp.example.com:587 --user alerts@example.com
```

Slack, Discord, and signed webhooks work too. Webhooks require public `https://` with no redirects; SMTP requires STARTTLS/TLS. See [alert in the CLI Reference](/docs/cli#alert).

### Webhooks

Every webhook receives a signed JSON POST (`X-Moin-Signature: sha256=<hex>`):

```json
{
  "event": "disk",
  "server": "my-server",
  "app": "",
  "title": "the disk is 93% full",
  "text": "Backups and deploys stop when it is full.",
  "ok": false
}
```

Events: `silent`, `down`, `heartbeat`, `disk`, `crash`, `backup`, `bucket`, `check`, `check-late`, `cloud-backup`, `deploy`, `config`, `security`, `tailnet`, `certificate`, `cloud`, `test`. Recovery sets `"ok": true`. Recovery alerts sent by your server also prefix `title` with `over:`.

```go
func signed(r *http.Request, secret string) ([]byte, bool) {
	body, _ := io.ReadAll(r.Body)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return body, hmac.Equal([]byte(r.Header.Get("X-Moin-Signature")), []byte("sha256="+hex.EncodeToString(mac.Sum(nil))))
}
```

Return any 2xx status. Signing secrets are shown once and stored in `/etc/moin/config.yml`.

## Cloud backups

### A backup your server can't delete

On a trial or paid plan, scheduled **database** backups also go to moin cloud (or only there if you have no bucket). App files and volumes go to your own S3 bucket only.

Every backup is locked on your server with post-quantum `age` (ML-KEM-768 + X25519) before upload, so we can't read it. Your server can upload once, never read, overwrite, or delete. Backups stay 14 days in a locked Cloudflare R2 bucket, and the newest backup per database always stays.

```bash
moin backup --app my-app --server my-server
moin backup restore --app my-app --server my-server --to <backup>
```

Restoring from moin cloud asks for your backup key (`--key-file` in scripts) and works on a fresh server with `--from <old-server>`.

### How the upload works

Your server gets a single-use 15-minute PUT link locked to that exact file size, uploads the encrypted backup directly, and confirms completion. On restore, your CLI fetches a 5-minute GET link and passes it with your key over SSH so data never touches your laptop or moin cloud's app server.

Limits: 1 backup per hour per database, 5 GB during trial, 50 GB paid.

## Pricing

Free for 30 days from your first server's first report (no card, 5 GB backups). Then **$7/month** or **$49/year** for all your servers and apps with 50 GB fair-use backups, billed through Stripe (`moin cloud billing`).

Share your deploy, report a confirmed bug, or merge a PR for a [free year](https://github.com/axadrn/moin/discussions/178). If your plan ends, your apps keep running; alerts and new cloud backups stop, and old backups stay 30 days before deletion.

## Privacy

moin cloud stores only metadata from daemon reports (server names, version, apps, deploy state, domains, backup times/sizes, restore checks, uptime). It never sees app data, env vars, databases, passwords, SSH keys, or backup keys, and alert channels stay in memory only.

moin cloud has no SSH key and can never command your server. If `cloud.moin.run` goes down, your servers keep running, alert after 5 failed reports, and never send false server offline alerts.

### Sessions

Your email is your account (GitHub and email sign-in share one workspace). Sessions last one year in `~/.config/moin/cloud.json`, stored server-side only as SHA-256 hashes. `moin cloud logout` signs out your laptop without stopping server reports.

## Without moin cloud

moin is free and open source without moin cloud: deploys, S3 backups, daily restore tests, and server-side alerts all work without an account.

| Capability | Without moin cloud | With moin cloud |
| --- | --- | --- |
| Alert when your server dies | No (bring an uptime monitor) | Yes (after 3 missed reports) |
| 1-min domain checks + 90-day uptime | No | Yes (24h, 7d, 30d, 90d) |
| Public status pages | No | Yes (`status.moin.run/<slug>`) |
| Cron heartbeats | No | Yes (`cloud.moin.run/hb/<token>`) |
| Un-deletable backup | [Lock your bucket](/docs/backups#lock-your-bucket) | Built in (14-day lock) |
| Backups without an S3 bucket | No | Yes |
| Alert emails without your own SMTP | No | Yes |

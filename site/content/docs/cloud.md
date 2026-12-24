---
title: "moin cloud"
nav: "moin cloud"
description: "1-minute uptime checks, silence alerts when a server dies, and encrypted off-site backups even root cannot erase. 30 days free, then $49/year or $7/month."
group: "Docs"
order: 7
---

A dead server cannot tell you it is dead. moin cloud watches your servers and domains from outside, alerts you within minutes if anything goes down, and keeps encrypted off-site backups your server cannot delete.

Your server sends a short HTTPS report every minute. moin cloud visits your domains every minute from outside, sends alerts when a server goes silent or a domain fails, and stores encrypted backups your server cannot delete.

There is no SaaS web dashboard. You view everything in the TUI, `moin web`, or `moin cloud --json`.

## Without moin cloud

Everything on your server is free and open source: deploys, hourly backups, daily restore checks, and alerts while the server is alive.

| Capability | Without moin cloud | With moin cloud |
| --- | --- | --- |
| Alert when your server dies | No (use UptimeRobot, etc.) | Yes (after 3 missed reports) |
| 1-min external domain uptime checks | No | Yes (`status_code` + `checked_at`) |
| Un-deletable backup | [Lock your bucket](/docs/backups#lock-your-bucket) | Yes, built in (14-day lock) |
| Off-site backups without an S3 bucket | No | Yes |
| Alert emails without your own SMTP | No | Yes |

## Start

```bash
moin cloud connect --server my-server
```

On first login, your browser opens to approve a one-time code (`api.moin.run/cli?code=...`) using GitHub or an email link. Your server then receives its token and begins reporting every minute.

```bash
moin cloud                                # status, connected servers, plan, trial days left
moin cloud billing                        # open Stripe Checkout or Billing Portal (--no-open, --json)
moin cloud disconnect --server my-server  # stop reporting (--yes in scripts)
moin cloud logout                         # sign this computer out (servers keep reporting)
```

In the TUI and `moin web`, the Cloud tab shows connected servers, outages, domain check `status_code` and `checked_at` timestamps, and billing status.

## What it knows

moin cloud stores only what daemons report—never app data, env vars, databases, SSH keys, or backup keys.

That covers server names, moin version (flagging outdated servers), last report time, apps, live deploy and state, domains, backup timestamps and sizes, the last 10 restore checks, and domain uptime results. Alert channels are held only in memory and never written to disk or the database.

## Alerts

Each problem alerts once when it starts and once when it clears.

| Source | Alerts on |
| --- | --- |
| Server daemon (while alive) | Failed backup, failed or late restore check, bucket error, crashing app, disk ≥ 90%, config mistake, Tailscale down or key expiring, cert expiring within 14 days, failed `moin follow` deploy, `moin cloud` unreachable |
| moin cloud (from outside) | Server silent (3 missed reports), domain down (3 failed 1-min visits: 5xx, timeout, refused, bad TLS; 401 counts as up) |

Add alert channels once per server; every report carries them to moin cloud over HTTPS:

```bash
moin alert add telegram --server my-server --token <bot-token> --chat-id <chat-id>
moin alert add email --server my-server --to ada@example.com --smtp smtp.example.com:587 --user alerts@example.com
```

Slack, Discord, and signed webhooks work too. moin cloud posts only to public `https://` webhooks and STARTTLS/TLS SMTP servers, following no redirects. See [alert in the CLI Reference](/docs/cli#alert).

## Webhooks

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

Events include `silent`, `down`, `disk`, `crash`, `backup`, `bucket`, `check`, `check-late`, `cloud-backup`, `deploy`, `config`, `tailnet`, `certificate`, `cloud`, and `test`. Recovery sets `"ok": true` and prefixes `title` with `over:`.

```go
func signed(r *http.Request, secret string) ([]byte, bool) {
	body, _ := io.ReadAll(r.Body)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return body, hmac.Equal([]byte(r.Header.Get("X-Moin-Signature")), []byte("sha256="+hex.EncodeToString(mac.Sum(nil))))
}
```

Return any 2xx status. Signing secrets are shown once and stored in `/etc/moin/config.yml`.

## Sessions

Your email is your account, and GitHub and email sign-in share the same workspace. CLI sessions last one year and live in `~/.config/moin/cloud.json`; tokens are stored only as SHA-256 hashes on `api.moin.run`.

`moin cloud logout` ends this computer's session. Sessions only talk to `api.moin.run` and never touch your servers or SSH.

## Trial, pricing & free year

You get 30 days free from your first server's first report, with no card required and 5 GB of backup storage. After that, it is $7/month or $49/year per workspace for unlimited servers and apps and 50 GB of fair-use backups. Stripe is the seller of record and handles taxes and invoices.

Run `moin cloud billing` (or click Billing in `moin web` or the TUI) to open Stripe Checkout or the Billing Portal. You can also earn a free year during beta by sharing a real deploy on X, reporting a confirmed bug, or merging a PR. See [details](https://github.com/axadrn/moin/discussions/178).

After a trial or subscription ends, servers keep running. Alerts and new cloud backups pause, and existing backups stay 30 days before deletion.

## What it can't do

moin cloud can never deploy, restart, stop, or SSH into your server. It has no key. If `api.moin.run` goes down, your apps and bucket backups keep running.

## A backup your server can't delete

With a trial or paid plan, every scheduled backup also goes to moin cloud—or exclusively there if you have no bucket.

Each copy is encrypted on your server with age (ML-KEM-768 + X25519) so moin cloud cannot read it, and verified by the daily restore check before upload. Your server can PUT once and can never read, list, overwrite, or delete a backup. Copies stay 14 days in a locked Cloudflare R2 bucket, and the newest backup per database always stays.

```bash
moin backup --app my-app --server my-server
moin backup restore --app my-app --server my-server --to <backup>
```

The `WHERE` column shows bucket or moin cloud, and the overview summarizes bucket, moin cloud, or both. Restoring from moin cloud asks for your backup key (`--key-file` in scripts) and works on a fresh server with `--from <old-server>`.

### How the upload works

The daemon requests a single-use 15-minute PUT URL locked to exact size and a new key, uploads the encrypted backup, and confirms completion. On restore, your CLI fetches a 5-minute GET URL and passes it with your key over SSH so data never touches your laptop or moin cloud's app server.

Limits are 1 backup per hour per database, with 5 GB during trial and 50 GB paid.

## If it breaks

If `api.moin.run` is down, servers keep running and alert after 5 failed reports. Downtime never triggers false silence alerts.

To self-host moin cloud from `cloud/`, point the CLI and server daemon at your own instance:

```bash
MOIN_CLOUD_URL=http://localhost:8090 moin cloud connect --server my-server
```

The default URL is `https://api.moin.run`.

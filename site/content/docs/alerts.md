---
title: "Alerts"
nav: "Alerts"
description: "Server-side alerts to Telegram, Slack, Discord, email, and signed JSON webhooks when backups, deploys, disks, or certificates need you."
group: "Docs"
order: 8
---

`moin-daemon` watches your server and your apps and sends an alert when something breaks. Each incident alerts once when it starts and once when it clears. Alert channel credentials stay in memory only and are never written to disk.

| Alerts on |
| --- |
| Failed backup or restore check, S3 bucket error, crashing container, disk >= 90%, invalid `/etc/moin/config.yml`, Tailscale down or key expiring, TLS cert expiring within 14 days, failed deploy, or an unreachable alert channel |

## Channels

Add alert channels per server:

```bash
moin alert add telegram --server prod-1
moin alert add email --server prod-1 --to ada@example.com --smtp smtp.example.com:587 --user alerts@example.com
```

Telegram, Slack, Discord, email, and HMAC-signed webhooks work. Webhooks require public `https://` with no redirects; SMTP requires STARTTLS or TLS. `moin alert add` sends a test alert first and saves only if delivery succeeds. See [alert in the CLI Reference](/docs/cli#alert).

## Webhooks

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

Events: `disk`, `crash`, `backup`, `bucket`, `check`, `check-late`, `deploy`, `config`, `security`, `tailnet`, `certificate`, `test`. Recovery sets `"ok": true` (server-originated recoveries also prefix `title` with `over:`).

```go
func signed(r *http.Request, secret string) ([]byte, bool) {
	body, _ := io.ReadAll(r.Body)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return body, hmac.Equal([]byte(r.Header.Get("X-Moin-Signature")), []byte("sha256="+hex.EncodeToString(mac.Sum(nil))))
}
```

Return any `2xx` status. Signing secrets are shown once and saved root-only in `/etc/moin/config.yml`.

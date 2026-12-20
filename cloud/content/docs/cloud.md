---
title: "moin cloud"
description: "moin cloud notices when your server dies, and keeps a backup your server can't delete. 30 days free. Then $7 a month or $49 a year."
group: "Servers and data"
order: 4
---

A dead server can't tell you it's dead. Someone else has to notice. That is moin cloud. Your apps stay on your server. Your server sends moin cloud a short report every minute. When the reports stop, or a domain is down from outside, you get an alert and a mail. moin cloud also visits your domains from outside, like a visitor.

## Without moin cloud

Everything that runs on your own server is free and open source: deploys, backups restored every day, alerts while the server lives, email alerts through your own mail server. What a server can't do alone: tell you it is dead. Without moin cloud, point any uptime monitor, like UptimeRobot, at your domains.

| | Without moin cloud | moin cloud |
| --- | --- | --- |
| You hear when your server dies | no | yes |
| Uptime checks every minute, instead of UptimeRobot | no | yes |
| What happened, on your phone | no | yes |
| A backup a hacked server can't delete | [lock your bucket](/docs/backups#lock-your-bucket) | yes, built in |
| Off-site backups without a bucket to set up | no | yes |
| Email alerts without your own mail server | no | yes |

## Start

Connect a server, on your computer:

```bash
moin cloud connect --server my-server
```

The first time, it opens the browser. Sign in with GitHub or a link we send to your mail. No password. The page shows a code. Allow it when it is the one in your terminal.

```text
→ Sign in to moin cloud in the browser, and allow the code K7QF-92MD: https://moin.run/cli?code=K7QF-92MD
✓ Signed in to moin cloud
✓ my-server reports to moin cloud every minute
  See it with `moin cloud`
```

Then my-server gets a token. From then on my-server reports to moin cloud. Connect every server the same way.

moin cloud knows a server by its token, and shows the name it reports. A report with another name than its token's is refused.

The sign-in needs a terminal. In a script or from an agent, a computer that is not signed in stops right away and says so. Sign in once on a terminal, then scripts work too.

Alerts are set once, on the server: `moin alert add telegram --server my-server`. Each report carries them, so moin cloud alerts there too, and sends a mail. [Alerts](#alerts)

```bash
moin cloud                                # which servers report to moin cloud, your plan, trial days left, billing
moin cloud disconnect --server my-server  # my-server no longer reports
moin cloud logout                         # this computer signs out, the servers keep reporting
```

```text
SERVER       CLOUD
production   moin cloud
staging      none: nobody notices when it is gone

moin cloud  ada@example.com  Trial, 12 days left
```

A server without moin cloud is yellow in `moin` too. Without a plan to pay, the trial days left and the billing link show here.

`moin cloud disconnect` asks first, because moin cloud will then say the server is silent. In a script, add `--yes`.

The same is on [moin.run/cloud](/cloud) in the browser. It only shows. Nothing on it changes a server.

## What it knows

Whatever the daemons report. Nothing to set up.

- your servers, and the version of moin on each: outdated when a newer release is out
- their apps, and the deploy that runs
- the domains of each app
- the backups, and the last 10 restore checks
- what the server sees wrong itself: a disk almost full, an app that keeps crashing, a restore check that is late
- an app you stopped with `moin app stop`: grey, not a problem

It shows it all on [moin.run/cloud](/cloud): what is fine, what needs you, the outages. Nothing there changes a server.

A server that runs a moin older than v1.0.0-beta.51 only counts as alive. moin cloud reads no apps from its reports and shows one need: `moin update`. Its silence still alerts.

## Alerts

Two kinds of alerts, from two places. Each problem alerts once when it starts, and once when it is over.

| Who alerts | What |
| --- | --- |
| the daemon, on your server, while it lives | a backup that fails, a backup that did not restore, a restore check that is late, a bucket that takes no backups, an app that keeps crashing, a disk that is 90% full, a mistake in the config, Tailscale that does not run or a key that expires soon, a certificate the proxy did not renew two weeks before it runs out, a deploy of a followed branch that fails, moin cloud not reachable |
| moin cloud, from outside | a server that stopped reporting, a domain that is down from outside |

moin cloud's alerts read like this:

```text
my-server stopped reporting
my-server reports again
my-app.example.com is down
my-app.example.com is up again
```

- **Silent**: three reports in a row are missing. With a report every minute, that is three minutes.
- **Down**: three visits in a row fail, one a minute. A visit fails on a 5xx, a timeout, a refused connection or a bad certificate. Any other answer is up: a redirect too, and the 401 of an app with a [password](/docs/deploy#password).
- A domain of a silent server does not alert on its own. The silence says more.

A failed visit says why, and ends with a code: the step it failed at. The alert, the page and every outage show it:

```text
my-app.example.com is down
No good answer from outside since Dec 9, 2026, 10:04 UTC: connected, no answer within 10s (answer).
```

| Code | The visit | Example |
| --- | --- | --- |
| `dns` | found no address for the domain | `DNS has no address for my-app.example.com` |
| `private` | found a private address, and does not go there | `the domain points at a private address` |
| `connect` | got no connection | `connection refused` |
| `tls` | got no HTTPS: no handshake, or a certificate that is not valid | `the HTTPS certificate is not valid` |
| `answer` | was connected, and got no answer | `connected, no answer within 10s` |
| `status` | got a 5xx | `HTTP 502` |

Alerts go to Telegram, Slack, Discord, a webhook or an email. Set them once per server, and they go everywhere:

```bash
moin alert add telegram --server my-server --token <bot token> --chat-id <chat id>
moin alert add email --server my-server --to ada@example.com --smtp smtp.example.com:587 --user alerts@example.com
```

Leave out `--token` and `--chat-id`, and moin asks for the token and does not show it. Then send your bot a message, or add it to your group or channel. moin finds the chat. A bot with a webhook needs `--chat-id`.

An email goes through your own SMTP server. moin asks for the password and does not show it. In a script, pipe it in. The SMTP server must offer STARTTLS, most do on port 587, or speak TLS from the start, as on port 465. Without TLS nothing is sent, so the password never travels in the clear. Is the user not an address? Add `--from alerts@example.com`.

- The daemon on my-server alerts there while it lives.
- Each report carries them to moin cloud. So moin cloud alerts there too, when my-server goes silent or a domain is down. It also sends a mail to your account.
- A report only goes over HTTPS. So the tokens never travel in the clear.
- moin cloud sends a server's alerts only to public addresses: a webhook over `https://`, an email through a public SMTP server. It follows no redirect. So a hacked server can't make it reach its own network.

[CLI](/docs/cli#alert)

## Webhooks

A webhook gets each alert as a JSON `POST`:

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

`event` says what it is about. It stays the same when the problem is over: then `ok` is `true` and the title starts with `over:`.

| Event | What |
| --- | --- |
| `silent` | the server stopped reporting, or reports again. From moin cloud |
| `down` | a domain is down from outside, or up again. From moin cloud |
| `disk` | the disk is 90% full |
| `crash` | an app keeps crashing |
| `backup` | the backup of a database fails |
| `bucket` | the bucket takes no backups |
| `check` | a backup did not restore |
| `check-late` | the restore check is late |
| `cloud-backup` | moin cloud took no backup for a day |
| `deploy` | a deploy of a followed branch or image failed |
| `config` | the config has a mistake |
| `tailnet` | Tailscale does not run, or its key expires soon |
| `certificate` | a domain's certificate runs out within two weeks and was not renewed |
| `cloud` | moin cloud is not reachable |
| `test` | `moin alert add` |

A new webhook comes with a signing secret, shown once. Every post carries `X-Moin-Signature: sha256=` and the hex HMAC-SHA256 of the body. Check it before you trust a post:

```go
func signed(r *http.Request, secret string) ([]byte, bool) {
	body, _ := io.ReadAll(r.Body)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return body, hmac.Equal([]byte(r.Header.Get("X-Moin-Signature")), []byte("sha256="+hex.EncodeToString(mac.Sum(nil))))
}
```

Answer with any `2xx`. moin follows no redirects. Lost the secret? `moin alert rm` the webhook and add it again. The secret is `secret:` in the server's [config](/docs/config), so moin cloud signs with it too.

## The pages

Open [moin.run/cloud](/cloud) and sign in.

The overview shows what needs you first, one line per server, then each server, the alerts and the backups. A server's page shows what needs you there, each thing with its detail or the command that settles it, then its apps, their domains as seen from outside, and its databases. Alerts shows every outage and the last 10 restore checks of each database.

The pages load themselves again every minute. They run no script and load nothing from elsewhere.

A server that runs an older moin says `outdated, newest v1.2.4` next to its version. Its page names `moin update`. It is not something that needs you. moin cloud knows the newest release from its changelog. [New versions](/docs/cli#new-versions)

What needs you: a silent server, what a server sees wrong itself, an app that stopped, a domain that is down, a backup that fails. An app you stopped with `moin app stop` is grey, not red, and its domains are not visited. `moin app start` or a deploy brings it back.

## Your account

Your mail is your account. One mail, one workspace, every server in it. GitHub and the mail link land in the same workspace when the mail is the same.

### Sessions

Each browser and each computer that signs in has a session. A browser stays signed in for 30 days, a computer for a year. Settings, on [moin.run/cloud](/cloud), lists them: browser or CLI, when it signed in, when it was last used.

- **Sign out** ends one. Lost a computer? Sign its CLI out there.
- **Sign out everywhere** ends every session, this browser too.
- `moin cloud logout` signs this computer out: moin cloud ends its session, and the CLI deletes it from `~/.config/moin/cloud.json`.

A session only signs in to moin cloud. None reaches a server: your servers keep reporting, and SSH stays as it is.

### Delete your account

Delete it under Settings, on [moin.run/cloud](/cloud): type your mail to confirm. That cancels your subscription first. Then the workspace, the tokens of its servers and every session are gone. Its backups go as soon as their 14-day lock lets them. Your servers keep running, and your own bucket keeps its backups.

## Trial

The first report of your first server starts 30 days free. No card. You get a mail five days before the end, and one at the end.

After the trial your servers still report, and the page still shows them. But no alert goes out and no new backup goes in until you subscribe. The backups stay 30 days after the trial ends, then they go.

## Price

$7 a month, or $49 a year, for the whole workspace. Every server, every app. The launch price stays yours. Your apps never leave your server.

- Subscribe on [moin.run/cloud](/cloud). The checkout is Stripe's.
- For businesses only.
- Stripe sells it to you, as the seller of record, and handles the tax. The invoice comes from Stripe.
- `moin cloud` and the page link Billing: your invoices, your card, cancel.
- Cancel there any time. Alerts stay on until the paid time ends. Then you get a mail, and alerts are off.

Early backers sign in with the mail they paid with. Their discount is applied at the checkout by itself.

## What it can't do

moin cloud receives reports and backups. It sends nothing back that your server acts on, but one address to upload a backup to. Your server goes there only over https, to a public address.

- It can't deploy, restart or stop anything.
- It can't log in to your server. It has no key.
- If moin cloud is down, nothing changes on your server. Your apps run, your backups run.

It sees what a report holds: names of servers and apps, domains, versions, times. And the size of each backup. Never your data, never your env.

## A backup your server can't delete

Your server holds the key to your own bucket. That key can delete backups, because old backups have to go. So someone who takes over your server can delete your backups too.

So moin cloud keeps a backup, during the trial and with a subscription:

- Each scheduled backup of every database goes to moin cloud. With your own bucket it goes there too, and moin cloud holds the second backup. Without one, moin cloud holds the only backup. [Backups to moin cloud](/docs/backups#backups-to-moin-cloud)
- Encrypted on your server, for the server's key and [your backup key](/docs/backups#your-backup-key). moin cloud can't read it. Make your key with `moin backup set --server my-server --new-key`: a restore needs it.
- Proven before it leaves: the first backup of each day is restored and read on your server. A backup that does not restore is not uploaded.
- Your server can add backups. It can never read, list, delete or overwrite one.
- Each backup stays 14 days, then goes. The newest backup of a database always stays.

```bash
moin backup --app my-app --server my-server  # the backups of my-app, in your bucket and in moin cloud
moin backup restore --app my-app --server my-server --to <backup>  # put my-app back to one
```

`moin backup --app my-app --server my-server` shows every backup in one table. WHERE says where it is: `bucket` or `moin cloud`. `moin backup restore` names the backup with `--to`. A backup in moin cloud asks for your backup key, or reads it with `--key-file`. In a script, pass `--yes`.

It works for a server that is gone, too. Set up a new one, deploy my-app there, then `moin backup restore --app my-app --server new --from my-server --to <backup>`. The old server's key is gone with it, so your backup key opens the backup. Like every restore, it keeps the data from before as an undo: `moin backup restore --app my-app --server new --to undo-…`.

### How it works

1. Your server asks moin cloud for one address to upload one backup to. The address works for 15 minutes, for exactly that many bytes, and only where nothing lies yet.
2. Your server uploads the backup there, and says it is done. moin cloud checks the backup is there.
3. For a restore, your computer gets an address to download one backup, for 5 minutes. It hands that address and your key to the server over SSH. The server downloads and opens it. The data never passes your computer or moin cloud's servers.

The backups lie in a Cloudflare R2 bucket with a 14-day lock. Inside it nobody deletes or overwrites a backup, not even moin cloud. Whoever owns that Cloudflare account could change the lock. That is us.

### Limits

- 5 GB of backups per workspace during the trial. 50 GB with a subscription or the free year, fair use. When it is full, no new backup goes in, and you get a mail. No old backup is deleted for it.
- One backup an hour per database.
- When a trial or a subscription ends, no new backup goes in. The backups stay 30 days, then they go.

## If it is hacked

Someone who takes over moin cloud sees your server and app names, your domains, and when backups ran. As reports come in, they see your alert channels too. So they can post to them, send mail as your SMTP user, and sign a webhook post. moin cloud keeps the channels in memory only, never on disk. A stolen database or backup holds none. Give moin channels of its own: a bot, a webhook, an SMTP user that can only send. After a hack, make a new bot token, webhook or SMTP password, and `moin alert add` it. They can silence its alerts. They can't reach any server: the daemon acts on nothing moin cloud answers, but the upload address of a backup, and that only gets an encrypted backup. Your servers keep running either way.

## If it breaks

- **moin cloud is down.** Your servers keep running and keep their backups. After five reports moin cloud did not take, each daemon alerts: `moin cloud is not reachable`.
- **A server is silent.** moin cloud alerts once. When the server reports again, it says it is back.
- **moin cloud was down for a while.** That time does not count as silence. It starts counting again when it starts.

## Another moin cloud

moin cloud is open source, in `cloud/` of the repo. To point the CLI at another one, like one on your computer, set `MOIN_CLOUD_URL`:

```bash
MOIN_CLOUD_URL=http://localhost:8090 moin cloud connect --server my-server
```

Without it the CLI talks to https://moin.run. A server reports only to https://moin.run. For another moin cloud, the server needs `MOIN_CLOUD_URL` too, for its daemon and for SSH.

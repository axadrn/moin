---
title: "Watcher"
description: "A dead server can't tell you it's dead. A watcher on another machine notices and alerts you. Set one up in four commands."
group: "Servers and data"
order: 3
---

A dead server can't tell you it's dead. Someone else has to notice. That is the watcher.

Your server sends it a short report every minute. When the reports stop, the watcher alerts you. It also visits your domains from outside, like a visitor.

## Alone or with a watcher

Your server watches itself while it lives. A watcher tells you when it doesn't.

Every setup: deploys, backups restored every day, alerts while your server lives, email alerts through your own mail server.

| | No watcher | Self-hosted | moin cloud |
| --- | --- | --- | --- |
| You hear when your server dies | no | yes | yes |
| Uptime checks every minute, instead of UptimeRobot | no | yes | yes |
| What happened, on your phone | no | yes | yes |
| A copy a hacked server can't delete | [lock your bucket](/docs/backups#lock-your-bucket) | [lock your bucket](/docs/backups#lock-your-bucket) | yes, built in |
| Off-site copies without a bucket to set up | no | no | yes |
| Email alerts without your own mail server | no | no | yes |
| Nothing to run, update or watch | yes | no | yes |

Your own watcher is free and open source: run it on a small second server. moin cloud runs one for you, from $7 a month: `moin watcher connect --server my-server` and it is on.

## What it knows

Whatever the daemons report. Nothing to set up.

- your servers, and the version of moin on each: outdated when a newer release is out
- their apps, and the release that runs
- the domains of each app
- the backups, and the last 10 restore checks
- what the server sees wrong itself: a disk almost full, an app that keeps crashing, a restore check that is late
- an app you stopped with `moin stop`: grey, not a problem
- the knocks of the day: connection attempts the firewall dropped

It has a few small pages that show it all: what is fine, what needs you, the outages. The same pages as moin cloud. Nothing on them changes a server.

## Alerts

Two kinds of alerts, from two places. Each problem alerts once when it starts, and once when it is over.

| Who alerts | What |
| --- | --- |
| the daemon, on your server, while it lives | a backup that fails, a copy that did not restore, a restore check that is late, a bucket that takes no backups, an app that keeps crashing, a disk that is 90% full, a mistake in the config, Tailscale that does not run or a key that expires soon, a deploy of a followed branch that fails, no watcher reachable |
| the watcher, from outside | a server that stopped reporting, a domain that is down from outside |

The watcher's alerts read like this:

```text
my-server stopped reporting
my-server reports again
my-app.example.com is down
my-app.example.com is up again
```

- **Silent**: three reports in a row are missing. With a report every minute, that is three minutes.
- **Down**: three visits in a row fail, one a minute. A visit fails on a 5xx, a timeout, a refused connection or a bad certificate. Any other answer is up: a redirect too, and the 401 of an app with a [password](/docs/deploy#password).
- A domain of a silent server does not alert on its own. The silence says more.

Alerts go to Telegram, Slack, Discord, a webhook or an email. Set them once per server, and they go everywhere:

```bash
moin alerts add telegram --server my-server --token <bot token> --chat-id <chat id>
moin alerts add email --server my-server --to ada@example.com --smtp smtp.example.com:587 --user alerts@example.com
```

Leave out `--token`, and moin asks for it and does not show it.

An email goes through your own SMTP server. moin asks for the password and does not show it. In a script, pipe it in. The SMTP server must offer STARTTLS, most do on port 587, or speak TLS from the start, as on port 465. Without TLS nothing is sent, so the password never travels in the clear. Is the user not an address? Add `--from alerts@example.com`.

- The daemon on my-server alerts there while it lives.
- Each report carries them to my-server's watchers. So a watcher alerts there too, when my-server goes silent or a domain is down.
- Your own watcher and moin cloud do the same. moin cloud also sends a mail to your account.
- A report only goes over HTTPS, or inside your tailnet. So the tokens never travel in the clear.
- A watcher sends a server's alerts only to public addresses: a webhook over `https://`, an email through a public SMTP server. It follows no redirect. So a hacked server can't make it knock on its own network.
- A webhook or an SMTP server inside your tailnet? Put it in the watcher's own [config](#its-config). What you wrote there goes anywhere.

[CLI](/docs/cli#the-team-and-alerts)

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
| `silent` | the server stopped reporting, or reports again. From the watcher |
| `down` | a domain is down from outside, or up again. From the watcher |
| `disk` | the disk is 90% full |
| `crash` | an app keeps crashing |
| `backup` | the backup of a database fails |
| `bucket` | the bucket takes no backups |
| `check` | a copy did not restore |
| `check-late` | the restore check is late |
| `cloud-copy` | moin cloud took no copy for a day |
| `deploy` | a deploy of a followed branch or image failed |
| `config` | the config has a mistake |
| `tailnet` | Tailscale does not run, or its key expires soon |
| `watchers` | no watcher is reachable |
| `test` | `moin alerts add` or `moin alerts test` |

A new webhook comes with a signing secret, shown once. Every post carries `X-Moin-Signature: sha256=` and the hex HMAC-SHA256 of the body. Check it before you trust a post:

```go
func signed(r *http.Request, secret string) ([]byte, bool) {
	body, _ := io.ReadAll(r.Body)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return body, hmac.Equal([]byte(r.Header.Get("X-Moin-Signature")), []byte("sha256="+hex.EncodeToString(mac.Sum(nil))))
}
```

Answer with any `2xx`. moin follows no redirects. Lost the secret? `moin alerts rm` the webhook and add it again. The secret is `secret:` in the server's [config](/docs/config), so the watchers sign with it too.

## Where it runs

Never on the server it watches. When that server dies, the watcher dies with it, and nobody tells you.

- **A small second server.** The cheapest one your provider has is enough.
- **Two servers that watch each other.** Best at two different providers.
- **moin cloud.** We run one for you: `moin watcher connect --server my-server`. [moin cloud](/docs/cloud)

One watcher watches all your servers. A server can also report to two watchers, for safety.

## Set one up

Four steps. The first three on the watcher's machine, the last on your laptop.

**1. Install moin** on the watcher's machine, as on your laptop:

```bash
curl -fsSL https://moin.run/cli.sh | sh
```

**2. Make a token** for the server it watches. Name the server as you deploy to it, like `my-server`. `--url` is where your servers reach this watcher. Leave it out, and moin asks.

```bash
moin watcher token --server my-server --url https://watcher.example.com
```

The first time, there is no config yet. It prints one, and the line for your laptop:

```text
1. Save this as /etc/moin/watcher.yml, then run: chmod 600 /etc/moin/watcher.yml

password: <a new password to sign in>
servers:
  my-server: <a new token>

2. On your laptop, point my-server at this watcher:

  moin watcher connect https://watcher.example.com <a new token> --server my-server

3. Alerts go where you send them, on your laptop:

  moin alerts add telegram --server my-server
```

Do what it says: save the file, then `chmod 600`. The alerts come from my-server itself: `moin alerts add … --server my-server`.

**3. Start the watcher:**

```bash
moin watcher run
```

It listens on port 8080 and runs until you stop it. Keep it running as a service, like any program. With systemd, save this as `/etc/systemd/system/moin-watcher.service`:

```ini
[Unit]
Description=moin watcher
After=network-online.target

[Service]
ExecStart=/usr/local/bin/moin watcher run
Restart=always

[Install]
WantedBy=multi-user.target
```

Then `systemctl enable --now moin-watcher`.

**4. On your laptop**, paste the line from step 2:

```bash
moin watcher connect https://watcher.example.com <token> --server my-server
```

```text
✓ my-server reports to https://watcher.example.com every minute
```

The server sends its first report right then. When the watcher does not take it, because of a wrong token, an `http://` address on the internet or a watcher that is away, you see why and nothing is saved.

That's it. `moin servers` shows it in the column `WATCHERS`, and `moin watcher` too:

```text
SERVER      WATCHERS
my-server   https://watcher.example.com
```

## One more server

On the watcher, make a token for it:

```bash
moin watcher token --server staging --url https://watcher.example.com
```

The config is there now, so it prints one line for it:

```text
1. Put this line under servers: in /etc/moin/watcher.yml, then restart the watcher:

  staging: <a new token>

2. On your laptop, point staging at this watcher:

  moin watcher connect https://watcher.example.com <a new token> --server staging

3. Alerts go where you send them, on your laptop:

  moin alerts add telegram --server staging
```

The watcher reads its config when it starts. So restart it after a change: `systemctl restart moin-watcher`.

## Change a token

A token leaked? Make a new one. Four steps.

1. On the watcher, delete the server's line in `/etc/moin/watcher.yml`.
2. Make a new token: `moin watcher token --server my-server`.
3. Put its line in the config. Restart the watcher: `systemctl restart moin-watcher`.
4. On your laptop: `moin watcher connect <url> <new token> --server my-server`.

The old token stops working with the restart.

## Its config

`/etc/moin/watcher.yml`, three keys:

```yaml
# The password you sign in with. At least 16 characters.
password: <a long password>

# Each server it watches, and the token that server reports with.
# moin watcher token makes one. At least 16 characters, each its own.
servers:
  production: <token>
  staging: <token>

# Optional: the watcher's own alerts. They get every alert too.
# For a server that set no alerts, or runs an older moin, they are all there is.
alerts:
  - kind: telegram
    token: <bot token>
    chat_id: <chat id>
  - kind: discord        # slack, discord or webhook: each takes a url
    url: https://discord.com/api/webhooks/<your hook>
  - kind: webhook
    url: https://hooks.example.com/moin
    secret: <a long random string>   # optional: signs every post
  - kind: email
    to: ada@example.com
    smtp: smtp.example.com:587
    user: alerts@example.com
    password: <the password of that user>
```

- Only its owner may read it: `chmod 600`. Else the watcher does not start.
- A key it does not know is an error.
- A server's name here is the server's own name, `name:` in its [config](/docs/config). `moin servers add` sets it.
- The watcher knows a server by its token. After `moin servers rename`, the server reports with its new name, and the watcher follows: it writes the new name here itself. Only that name changes in the file. A name another server has here is refused, and that server shows silent.

`moin watcher run` takes three flags:

| Flag | Default | What |
| --- | --- | --- |
| `--listen` | `:8080` | the address it listens on |
| `--config` | `/etc/moin/watcher.yml` | its config |
| `--dir` | `/var/lib/moin/watcher` | where it keeps what it knows |

`moin watcher token` takes `--config` too.

## Its address

The watcher is the only part of moin that listens. Your servers and you use the same address. Two ways:

- **In your tailnet.** Put the watcher in the same tailnet. It needs no public port. The address is `http://<watcher's tailnet name>:8080`. Tailscale encrypts the traffic.
- **On the internet, with HTTPS.** Put your own reverse proxy in front of port 8080. Caddy, nginx or Traefik. Your choice. The address is then `https://watcher.example.com`. With Caddy, this is the whole config:

```text
watcher.example.com {
	reverse_proxy localhost:8080
}
```

Each server reports with its own token. A report with a token the watcher does not know gets `401`. A report is all it takes in: the answer is a status code, and the daemon acts on nothing in it.

One exception, for moin cloud: after a copy, the daemon asks each watcher whether it takes the copy. Your own watcher answers `404`, so nothing happens. moin cloud, for a paying workspace, answers with one address to upload that copy to. The daemon uses it only over https, only to a public address, for one PUT, and follows no redirect. [moin cloud](/docs/cloud#a-copy-your-server-cant-delete)

## The pages

Open the watcher's address. Type the password from its config. That's it.

You stay signed in for 30 days. A new password in the config signs everyone out. Sign out is at the top of every page. Over HTTPS the sign-in only travels over HTTPS. Behind a proxy, the proxy says so with `X-Forwarded-Proto: https`. Caddy does that by itself.

The pages are the same as in moin cloud. The overview shows what needs you first, one line per server, then each server, the alerts and the backups. A server's page shows what needs you there, each thing with its detail or the command that settles it, then its apps, their domains as seen from outside, its databases and its knocks. Alerts shows every outage and the last 10 restore checks of each database.

The pages load themselves again every minute. They run no script and load nothing from elsewhere.

A server that runs an older moin says `outdated, newest v1.2.4` next to its version. Its page names `moin update`, then `moin update --server <server>`. It is not something that needs you. A watcher you run asks GitHub for the newest release once an hour. `MOIN_NO_UPDATE_CHECK=1` turns it off. [New versions](/docs/cli#new-versions)

What needs you: a silent server, what a server sees wrong itself, an app that stopped, a domain that is down, a backup that fails. An app you stopped with `moin stop` is grey, not red, and its domains are not visited. `moin start` or a deploy brings it back.

## See and change where a server reports

```bash
moin watcher                                                                 # each server's watchers
moin watcher connect https://watcher.example.com <token> --server my-server
moin watcher disconnect https://watcher.example.com --server my-server
moin watcher connect --server my-server                                      # moin cloud
moin watcher disconnect --server my-server                                   # moin cloud
```

Without an address, it is moin cloud. The first time, the browser signs your laptop in. `moin watcher` shows your plan of moin cloud too, under the table:

```text
SERVER       WATCHERS
production   moin cloud
staging      none: nobody notices when it is gone

moin cloud  ada@example.com  Trial, 12 days left
```

A server with no watcher is yellow in `moin` too. Without a plan to pay, the trial days left and the billing link show here.

`moin watcher disconnect` asks first, because that watcher will then say the server is silent. In a script, add `--yes`.

## If it is hacked

Someone who takes over a running watcher sees your server and app names, your domains, and when backups ran. As reports come in, they see your alert channels too. So they can post to them, send mail as your SMTP user, and sign a webhook post. A watcher keeps the channels in memory only, never on disk. A stolen database or backup holds none. Give moin channels of its own: a bot, a webhook, an SMTP user that can only send. After a hack, make a new bot token, webhook or SMTP password, and `moin alerts add` it. They can silence its alerts. They can't reach any server: the daemon acts on nothing a watcher answers, but the upload address of a copy, and that only gets an encrypted copy. Run two watchers, and one hacked watcher can't silence you.

## If it breaks

- **The watcher is down.** Your servers keep running and keep their backups. After five reports no watcher took, each daemon alerts: `no watcher is reachable`. With two watchers, the other one still alerts.
- **A server is silent.** The watcher alerts once. When the server reports again, it says it is back.
- **The watcher was off for a while.** That time does not count as silence. It starts counting again when it starts.

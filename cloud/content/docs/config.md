---
title: "Server config"
description: "/etc/moin/config.yml key by key. The server's name. Its watchers. Alerts. Bucket. Backup key. Backup schedule. Mounts. Server access. What is closed."
group: "Reference"
order: 2
---

Each server has one config file: `/etc/moin/config.yml`. It says what the server is called, where it reports, where alerts go, where the copies go, how often, and what is closed.

You rarely write it by hand. The commands write it for you:

| Command | Writes |
| --- | --- |
| `moin servers add`, `moin servers rename` | `name`, `former_names` |
| `moin watcher connect`, `moin watcher disconnect` | `watchers`: moin cloud is one |
| `moin alerts add`, `moin alerts rm` | `alerts` |
| `moin backups set --bucket` | `bucket` |
| `moin backups set --new-key`, `moin backups confirm` | `backup_key` |
| `moin backups set --app … --every` | `backups` |
| `moin secure`, `moin unlock` | `security` |

`mounts` and `server_access` you set by hand: `ssh my-server`, then edit the file as root.

## Every key

```yaml
# /etc/moin/config.yml. Root only: it holds the bucket's keys.

# The server's name. Its copies live under it in the bucket, and
# watchers show it. `moin servers add` writes the name
# you gave it, `moin servers rename` a new one. Lowercase letters,
# digits and dashes, at most 63.
name: my-server

# Names it had before a rename, written only by moin. Their folders in
# the bucket keep the copies from before, until they expire. Then moin
# takes the name out.
former_names: [shop-server]

# The watchers this server reports to, every minute.
# `moin watcher connect <url> <token> --server my-server` adds one.
watchers:
  - url: https://watcher.example.com
    token: <the token from moin watcher token --server my-server>

# Where the server's own alerts go.
# `moin alerts add` adds one, after a test alert went out.
alerts:
  - kind: telegram
    token: <bot token>
    chat_id: <chat id>
  - kind: slack          # slack, discord or webhook: each takes a url
    url: https://hooks.slack.com/services/<your hook>
  - kind: webhook
    url: https://hooks.example.com/moin
    secret: <made by moin alerts add>   # signs every post
  - kind: email          # through your SMTP server, with STARTTLS
    to: ada@example.com
    smtp: smtp.example.com:587
    user: alerts@example.com
    password: <the password of that user>

# Where the copies go: any S3-compatible bucket.
# `moin backups set --server my-server --bucket backups` writes it, after a test file went in.
bucket:
  endpoint: https://s3.example.com   # leave it out for AWS S3
  region: auto                       # default us-east-1
  bucket: backups                    # needed
  path: moin                         # a folder in the bucket, optional
  access_key: <access key>           # needed
  secret_key: <secret key>           # needed
  locked: true                       # the server writes it at each check

# The public half of your backup key: every copy is encrypted for it.
# `moin backups set --server my-server --new-key` writes it, `moin backups confirm --server my-server`
# sets confirmed once your key opened a copy.
backup_key:
  public: age1pq1…
  confirmed: true

# How often each app's databases are copied, and how long a copy is kept.
# `moin backups set --app my-app --server my-server --every 15m --keep 30d` writes it.
backups:
  apps:
    my-app:
      every: 15m   # default 1h, at least 5m
      keep: 30d    # default 7d, at least 1d

# Folders of the server an app may mount, besides its own.
mounts:
  - /mnt/media

# Allow compose settings that reach beyond the app, like a privileged
# container or the Docker socket. Off by default.
server_access: false

# What is closed. `moin secure --server my-server` writes it, `moin unlock` opens
# port 22 again. Don't change it by hand.
security:
  ssh_on_tailscale: true    # public port 22 is closed
  firewall: true            # every other port is closed too
  tunnel_token: <token>     # the web comes through a Cloudflare Tunnel
```

## The rules

- **Every key is optional.** A server without the file has no watcher, no alert and no bucket. Its name is then its hostname.
- **A key moin does not know is an error.** So a typo never goes unnoticed. The daemon alerts `the config has a mistake`, and the last good config keeps working until it is fixed. Commands say it too.
- **A change counts within a minute.** The daemon reads the file every minute. No restart.
- **A command keeps your comments.** When `moin backups set` or another command changes the file, the comments you wrote stay.
- **Root only.** It holds the bucket's secret key, the alert tokens and passwords, the watcher tokens, and the Cloudflare Tunnel token. `moin backups --server my-server` shows the bucket, never the secret.

## backups

A time is a number and a unit: `m` minutes, `h` hours, `d` days. Like `15m`, `1h`, `7d`.

- `apps`: the schedule of each app, under its name. An app that is not there copies every hour and keeps each copy 7 days.
- `every`: how often a copy is taken. Default `1h`. Less than `5m` is an error.
- `keep`: how long a copy stays in the bucket, counted from the newest copy. Default `7d`. Less than `1d` is an error. The three newest copies always stay, and so does the copy the last check restored.
- A server has no schedule of its own. An `every` or `keep` right under `backups`, from before each app had its own, counts no more. While it is there, `moin` and the watcher show a `!` line for each app that does not set those values itself, with the command that does: `moin backups set --app my-app --server my-server --every 1d --keep 30d`.

`moin backups set --app my-app --server my-server --every 15m --keep 30d` sets an app's schedule. [How often](/docs/backups#how-often)

The undo a restore leaves behind is kept just as long as the copies.

## bucket

- `endpoint`: the S3 address of your provider, like `https://<account>.r2.cloudflarestorage.com`. Leave it out for AWS S3.
- `region`: the bucket's region. Default `us-east-1`. Cloudflare R2 takes `auto`.
- `bucket`, `access_key`, `secret_key`: needed, all three.
- `path`: a folder in the bucket. Then copies go to `<path>/<server>/<app>/<database>/copies/`.
- `locked`: the bucket refused to delete a fresh file at the last check. The server writes it, at `moin backups set --bucket` and `moin backups --server my-server`. [Lock your bucket](/docs/backups#lock-your-bucket)

## backup_key

- `public`: the public half of your backup key, `age1pq1…`, a post-quantum key. Every copy is encrypted for it, and for the server's own key in `/etc/moin/backup.key`. A key of the old kind, `age1…` without `pq1`, still loads, but no copy is encrypted for it. [Keys from before](/docs/backups#keys-from-before)
- `confirmed`: you showed that you have the private half, by opening a copy with it. Until then `moin` shows a `!` line: `my-server: your backup key is not confirmed.`

The private half is never on the server. [Your backup key](/docs/backups#your-backup-key)

## mounts and server_access

An app may mount its own folders, like `./data`, and its own named volumes. Nothing else of the server. A deploy that mounts more is refused, and says what to allow.

- `mounts`: folders of the server an app may mount too, like `/mnt/media`.
- `server_access: true`: allows every compose setting, also those that reach beyond the app, like `privileged` or `/var/run/docker.sock`. Every app on the server gets it. Turn it on only when you trust every app on the server.

## security

What is closed on the server. Without it, nothing is.

- `ssh_on_tailscale`: public port 22 is closed. SSH comes only through your tailnet.
- `firewall`: every other port is closed too, but 80 and 443 for the web.
- `tunnel_token`: the web comes through a Cloudflare Tunnel, and 80 and 443 close too.

Change it with `moin secure --server my-server`, not by hand: it checks first that you can still get in. When you replace the whole file, keep this block. The daemon puts back what it says every minute. While the file has a mistake, it closes nothing. [Security](/docs/security)

## Elsewhere on the server

| Path | What |
| --- | --- |
| `/etc/moin/config.yml` | this file. `MOIN_CONFIG` points moin at another one |
| `/etc/moin/backup.key` | the server's own backup key, next to this file. Root only |
| `/var/lib/moin/` | the apps, their deploys and what the daemon knows |
| `/root/.docker/config.json` | the logins of private registries, from `moin registry set`. Not moin's file: it is Docker's |
| `/usr/local/bin/moin` | the program |
| `moin-daemon` | the systemd service of `moin daemon` |

The watcher has its own file, `/etc/moin/watcher.yml`. [Watcher](/docs/watcher#its-config)

Every file moin keeps on a server, in one tree: [Files on the server](/docs/how-it-works#files-on-the-server)

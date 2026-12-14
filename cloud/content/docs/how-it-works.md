---
title: "How it works"
description: "Two one-way roads. Commands go from you to your server over SSH. Reports go from your server to a watcher. Nothing comes back."
group: "Start"
order: 2
---

moin has two roads, and each goes one way.

- **Commands go in.** From your laptop to your server, over SSH, with your key.
- **Reports go out.** From your server to a watcher, which tells you when something is wrong.

Nothing travels the other way. A watcher can't send your server a command. Nobody can, except someone with SSH to it.

One answer counts: after a copy, moin cloud answers with one address to upload that copy to. The daemon uses it only over https, only to a public address, for one PUT, and follows no redirect. [moin cloud](/docs/cloud#a-copy-your-server-cant-delete)

```text
your laptop
   │ ssh, your key: commands
   ▼
┌──────────────────────────┐   reports only, out   ┌──────────────┐
│ server                   │──────────────────────▶│ watcher      │
│  moin (run over ssh)     │                       │ yours, or    │
│  moin daemon (timers)    │── backups ──▶ bucket  │ moin cloud   │
│                          │── a copy ──▶ moin cloud, when paid   │
│                          │── alerts while alive ─▶ Telegram, …  │
└──────────────────────────┘                       └──────────────┘
```

## The pieces

There is one program, `moin`. The same file runs in three places.

| Where | What it does |
| --- | --- |
| your laptop | `moin deploy --app my-app --server my-server` and every other command. It logs in to the server over SSH and runs `moin` there. |
| the server | `moin daemon` runs the timers: backups, the daily restore check, a report to the watchers every minute, alerts, the branches and images apps follow, the count of knocks, and a daily cleanup of old images. It takes no commands. Its systemd service is `moin-daemon`. |
| another server | `moin watcher run`, if you run your own. [Watcher](/docs/watcher) |

## Who has what

```text
your laptop
  │ ssh, your key: commands
  ▼
server ──── locked copies ─────▶ your bucket, or moin cloud
  │   └──── alerts while alive ─▶ Telegram, Slack, Discord, webhook, email
  │
  │ a report every minute
  ▼
watcher (yours, or moin cloud)
  └──── server silent, domain down ─▶ Telegram, Slack, Discord, webhook, email
```

**Your laptop** has your SSH key and the list of your servers. Signed in to moin cloud, it has a session too.

**Your server** has your apps, their data and their env vars. It has the bucket key, the alert channels and the watcher tokens. It has its own backup key, and the public half of yours. It takes commands over SSH, and from nobody else.

**Your bucket** gets locked copies. It can't open one: only the server's key and yours can.

**A watcher** gets a report every minute: the names of servers, apps and databases, domains, backup times, problems, knocks. And the alert channels, so it can alert you when the server can't. It keeps the channels in memory only. It visits your domains from outside.

- It never gets your app data, env vars, databases or backup key.
- It never sends anything to a server.

**moin cloud** is a watcher, plus your account, billing and locked copies. It gets your mail and your Stripe IDs too. It never gets your SSH key or your backup key, and never reaches a server.

### Every table

A watcher keeps three tables. The same in your own watcher's `watcher.db` and in moin cloud:

- `reports`: the last report of each server, without its alert channels. When it came. Whether the server is silent.
- `domains`: each domain it visits. Up or down, since when, and why.
- `outages`: each time a server went silent or a domain was down. From, to, and why.

moin cloud adds its own:

- `users`: who signs in. A mail.
- `sessions`: each browser and CLI signed in. Only a fingerprint of its token.
- `logins`: sign-in links and CLI codes that wait. Only fingerprints.
- `workspaces`: what a user owns. One each.
- `subscriptions`: the trial and the Stripe subscription of a workspace.
- `servers`: the servers that may report. Only a fingerprint of each token.
- `copies`: the locked copies it keeps. Server, app, database, time and size.
- `counts`: deploys and knocks per day, for the landing page. No customer in it.

## Commands go in

`moin deploy --app my-app --server my-server` is `ssh` to `my-server`, then the work on the server. There is no service in between.

- Who can command your server: whoever can SSH to it as root. Nobody else.
- moin opens no port for itself. After the first deploy, public SSH closes too, and SSH comes only over Tailscale. [Security](/docs/security)
- moin runs as root on the server. For a user who is not root, it runs `sudo` by itself.
- Your laptop keeps a list of your servers, in `~/.config/moin/servers`: each server's name, and how this laptop reaches it with `ssh`, like `root@203.0.113.7`. The name itself lives on the server. `moin` alone shows them. On a new laptop, `moin servers add root@203.0.113.7` puts one back, with its name.

## Reports go out

Every minute the daemon tells each watcher what it sees: the apps, their domains, the backups, the last restore check and the knocks of the day. The watcher answers with a status code, and the daemon acts on nothing in it.

- The daemon alerts what it sees while it lives: a backup that failed, a check that failed, an app that crashes, a full disk.
- A watcher alerts what a dead server can't: that it went silent, or that a domain is down from outside.

## The way back

There is one way back, and you take it yourself: a restore. Your CLI asks the server to fetch a copy from the bucket and put it back. From moin cloud, your CLI gets a download address and hands it to the server over SSH, with your backup key. [Backups](/docs/backups#restore)

## When a server dies

Safe:

- your code, in git
- your backups, in your bucket or moin cloud
- its last report and its outages, on the watcher

Gone:

- the logs
- the env vars. Keep a copy in your password manager.

To come back: a new server, `moin deploy`, `moin backups restore`. [When the server is gone](/docs/backups#when-the-server-is-gone)

## What a deploy does

1. Your laptop sends the committed source of the folder over SSH, as a tar file.
2. The server builds it. With a `Dockerfile` or a `compose.yml`, from those. Without, moin builds it with [Railpack](https://railpack.com).
3. It starts the new deploy and waits until it runs.
4. The [proxy](/docs/basics/proxy) points your domains at it, with HTTPS from Let's Encrypt.
5. If the new deploy does not come up, the one before runs again.

No registry, no build on your laptop, no CI needed. Want a registry anyway? `moin deploy --app my-app --server my-server --image ghcr.io/you/my-app:1.4` makes the server pull the image, and `moin registry set` logs it in to a private one. [Deploy](/docs/deploy#deploy-an-image-from-your-registry)

## Files on the server

moin keeps its files in the four standard places of Linux, like k3s and Docker do. The program in `/usr/local/bin`. The services that start at boot in `/etc/systemd/system`. The settings in `/etc/moin`. The data in `/var/lib/moin`.

Settings and data live apart. So removing moin can keep your settings, and your apps keep their data. [Remove moin](/docs/cli#remove-moin-from-a-server)

Each app has its own network. Apps can't reach each other inside the server, unless you put them on a network with `moin networks add`. [Several apps on one server](/docs/deploy#several-apps-on-one-server) The proxy joins the network of each app with a domain, and brings the web in. It never joins a network you made. [The proxy](/docs/security#the-proxy)

The proxy sees only two folders: `traefik` and `routes`.

Your team is the keys in `/root/.ssh/authorized_keys`. `moin keys add` and `moin keys rm` change it. [Teams](/docs/teams)

The files marked secret hold keys or passwords. Only root can read them. [Where your secrets live](/docs/security#where-your-secrets-live) The config key by key: [Server config](/docs/config). Copies and undos: [Backups](/docs/backups#undo-a-restore).

```text
/usr/local/bin/moin                       the program: the CLI, the daemon and the watcher in one
/etc/systemd/system/                      the services that start at boot
├── moin-daemon.service                   runs the daemon
├── moin-firewall.service                 loads the firewall at boot (only once moin closes a port)
└── moin-watcher.service                  runs your own watcher (only if you set one up)
/etc/moin/                                the settings
├── config.yml                            the server's config, and what is closed. secret: bucket key, tokens
├── backup.key                            secret: the server's own backup key
├── firewall.nft                          the firewall's rules, for boot (only once moin closes a port)
└── watcher.yml                           your own watcher's config. secret: password, tokens (only on a watcher)
/var/lib/moin/                            the data
├── state.db                              what moin remembers, in SQLite: the alerts that are open now, the last copy and check of each database, every restore check, the knocks the firewall counted, each restore (written down before it starts)
├── locks/                                one change of an app at a time
│   ├── my-app.lock                       held while a deploy or command changes my-app
│   └── my-app.restore                    held while my-app restores or makes a copy
├── bin/railpack-<version>                Railpack, fetched the first time an app needs it
├── traefik/                              the proxy's own folder, the only one it writes
│   └── acme.json                         the HTTPS certificates. secret: their private keys
├── routes/                               the proxy reads it, read-only
│   └── my-app.yml                        my-app's domains and password hash, written by moin
├── watcher/watcher.db                    your own watcher's memory, in SQLite: each server's last report, the domains, the outages (only on a watcher)
└── apps/
    ├── .tmp/                             uploads, copies and clones on their way, removed when done
    └── my-app/
        ├── app.json                      what moin knows about it: live deploy, stopped, project, volumes, images, domains, the hash of its password, the branch or image it follows
        ├── app.env                       secret: the app's env vars
        ├── deploy.key                    secret: the read-only deploy key (only for a branch it follows)
        ├── known_hosts                   the git host's key, from the first fetch (only for a branch it follows)
        ├── undos/<service>/              a database before a restore: MySQL, MongoDB, ClickHouse, Redis
        ├── volumes/                      the folders your compose file mounts, like ./data
        │   └── …/<db>.moin-before-<id>   a SQLite database before a restore, next to it
        └── releases/<n>/                 one folder per deploy
            ├── src/                      your source, as sent or cloned
            ├── .env                      the .env of your source, if it has one
            ├── base.json                 your compose file, as moin read it
            ├── compose.json              the compose file that runs
            ├── release.json              where the deploy came from and how it ended, what moin found, what the cleanup keeps
            ├── deploy.log                the deploy's log
            └── railpack-*.json           Railpack's plan and findings (only built with Railpack)

# Not moin's folders, but moin writes here too:
/root/.ssh/authorized_keys                your team: one line per SSH key that may log in as root. SSH's file
/root/.docker/config.json                 secret: registry logins from moin registry set. Docker's file
/var/lib/docker/volumes/                  the named volumes of your apps. Docker's own folder
```

Each app runs as plain Docker Compose. Nothing in it needs moin to run.

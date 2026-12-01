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

## What a deploy does

1. Your laptop sends the committed source of the folder over SSH, as a tar file.
2. The server builds it. With a `Dockerfile` or a `compose.yml`, from those. Without, moin builds it with [Railpack](https://railpack.com).
3. It starts the new deploy and waits until it runs.
4. It points your domains at it, with HTTPS from Let's Encrypt.
5. If the new deploy does not come up, the one before runs again.

No registry, no build on your laptop, no CI needed. Want a registry anyway? `moin deploy --app my-app --server my-server --image ghcr.io/you/my-app:1.4` makes the server pull the image, and `moin registry set` logs it in to a private one. [Deploy](/docs/deploy#deploy-an-image-from-your-registry)

## Files on the server

moin keeps its files in the four standard places of Linux, like k3s and Docker do. The program in `/usr/local/bin`. The services that start at boot in `/etc/systemd/system`. The settings in `/etc/moin`. The data in `/var/lib/moin`.

Settings and data live apart. So removing moin can keep your settings, and your apps keep their data. [Remove moin](/docs/cli#remove-moin-from-a-server)

The proxy sees only two folders: `traefik` and `routes`. [The proxy](/docs/security#the-proxy)

The files marked secret hold keys or passwords. Only root can read them. [Where your secrets live](/docs/security#where-your-secrets-live) The config key by key: [Server config](/docs/config). Copies and undos: [Backups](/docs/backups#undo-a-restore).

```text
/usr/local/bin/moin                       the program: the CLI, the daemon and the watcher in one
/etc/systemd/system/                      the services that start at boot
├── moin-daemon.service                   runs the daemon
├── moin-firewall.service                 loads the firewall at boot (only once moin closes a port)
└── moin-watcher.service                  runs your own watcher (only if you set one up)
/etc/moin/                                the settings
├── config.yml                            the server's config. secret: bucket key, alert and watcher tokens
├── backup.key                            secret: the server's own backup key
├── firewall.nft                          the firewall's rules (only once moin closes a port)
└── watcher.yml                           your own watcher's config. secret: password, tokens (only on a watcher)
/var/lib/moin/                            the data
├── server.json                           what is closed: SSH, firewall, tunnel. secret: the tunnel token
├── alerts.json                           the alerts that are open now
├── backups.json                          the last copy and check of each database
├── knocks.db                             the knocks the firewall counted
├── restores/<id>.json                    each restore, written down before it starts
├── locks/                                one change of an app at a time
│   ├── my-app.lock                       held while a deploy or command changes my-app
│   └── my-app.restore                    held while my-app restores or makes a copy
├── bin/railpack-<version>                Railpack, fetched the first time an app needs it
├── traefik/                              the proxy's own folder, the only one it writes
│   └── acme.json                         the HTTPS certificates. secret: their private keys
├── routes/                               the proxy reads it, read-only
│   └── my-app.yml                        my-app's domains and password hash, written by moin
├── follow/my-app/                        (only for an app that follows a branch or an image)
│   ├── follow.json                       what it follows: the repo and branch, or the image
│   ├── key                               secret: the read-only deploy key (only for a branch)
│   ├── key.pub                           its public half, for your git host (only for a branch)
│   ├── known_hosts                       the git host's key, from the first fetch (only for a branch)
│   └── deploy-…/                         a fresh clone (only while deploying a branch)
├── watcher/state.json                    your own watcher's state. secret: alert channels (only on a watcher)
└── apps/
    ├── .tmp/                             uploads and copies on their way, removed when done
    └── my-app/
        ├── app.env                       secret: the app's env vars
        ├── current                       the number of the live deploy
        ├── deploying                     the deploy that runs now (only while deploying)
        ├── stopped                       there while the app is stopped with moin stop
        ├── project                       the Compose project it runs as
        ├── volumes.json                  the fixed names of its named volumes
        ├── domains                       its domains, and the service each one reaches
        ├── htpasswd                      the hash of its password (only with a password)
        ├── images                        every image its deploys named, for the cleanup
        ├── before-sql.json               which copy was taken before the last moin sql --write
        ├── undos/<service>/              a database before a restore: MySQL, MongoDB, ClickHouse, Redis
        ├── volumes/                      the folders your compose file mounts, like ./data
        │   └── …/<db>.moin-before-<id>   a SQLite database before a restore, next to it
        └── releases/<n>/                 one folder per deploy
            ├── src/                      your source, as sent or cloned
            ├── .env                      the .env of your source, if it has one
            ├── base.json                 your compose file, as moin read it
            ├── compose.json              the compose file that runs
            ├── detected.json             what moin found: kind, service, port, domains
            ├── deploy.json               where the deploy came from, when, and how it ended
            ├── deploy.log                the deploy's log
            ├── kind                      build, apply or failed: what the cleanup keeps
            └── railpack-*.json           Railpack's plan and findings (only built with Railpack)

# Not moin's folders, but moin writes here too:
/root/.ssh/authorized_keys                the SSH keys moin keys add lets in
/root/.docker/config.json                 secret: registry logins from moin registry set. Docker's file
/var/lib/docker/volumes/                  the named volumes of your apps. Docker's own folder
```

Each app runs as plain Docker Compose. Nothing in it needs moin to run.

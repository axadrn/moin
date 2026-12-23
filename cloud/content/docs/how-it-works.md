---
title: "How it works"
description: "Two one-way roads. Commands go from you to your server over SSH. Reports go from your server to moin cloud. Nothing comes back."
group: "Start"
order: 2
---

moin has two roads, and each goes one way.

- **Commands go in.** From your computer to your server, over SSH, with your key.
- **Reports go out.** From your server to moin cloud, which tells you when something is wrong.

Nothing travels the other way. moin cloud can't send your server a command. Nobody can, except someone with SSH to it.

One answer counts: after a backup, moin cloud answers with one address to upload that backup to. The daemon uses it only over https, only to a public address, for one PUT, and follows no redirect. [moin cloud](/docs/cloud#a-backup-your-server-cant-delete)

```text
your computer
   │ ssh, your key: commands
   ▼
┌──────────────────────────┐   reports only, out   ┌──────────────┐
│ server                   │──────────────────────▶│ moin cloud   │
│  moin (run over ssh)     │                       │              │
│  moin daemon (timers)    │── backups ──▶ bucket  │              │
│                          │── a backup ──▶ moin cloud, when paid │
│                          │── alerts while alive ─▶ Telegram, …  │
└──────────────────────────┘                       └──────────────┘
```

## The pieces

There is one program, `moin`. The same file runs in two places.

| Where | What it does |
| --- | --- |
| your computer | `moin app deploy --app my-app --server my-server`, the terminal UI (`moin`), `moin web` and every other command. Both the terminal UI and `moin web` share `internal/state` and present the same five views (`Apps`, `Servers`, `Backups`, `Catalog`, `Cloud`). All run on your computer and command the server over SSH. |
| the server | `moin daemon` runs the timers: backups, the daily restore check, a report to moin cloud every minute, alerts, the branches and images apps follow, and a daily cleanup of old images. It takes no commands. Its systemd service is `moin-daemon`. |

## Who has what

```text
your computer
  │ ssh, your key: commands
  ▼
server ──── locked backups ────▶ your bucket, or moin cloud
  │   └──── alerts while alive ─▶ Telegram, Slack, Discord, webhook, email
  │
  │ a report every minute
  ▼
moin cloud
  └──── server silent, domain down ─▶ Telegram, Slack, Discord, webhook, email
```

**Your computer** has your SSH key and the list of your servers. Signed in to moin cloud, it has a session too.

**Your server** has your apps, their data and their env vars. It has the bucket key, the alert channels and its token for moin cloud. It has its own backup key, and the public half of yours. It takes commands over SSH, and from nobody else.

**Your bucket** gets locked backups. It can't open one: only the server's key and yours can.

**moin cloud** gets a report every minute: the names of servers, apps and databases, domains, backup times and problems. And the alert channels, so it can alert you when the server can't. It keeps the channels in memory only. It visits your domains from outside. It also keeps your account, billing and locked backups, with your mail and your Stripe IDs.

- It never gets your app data, env vars, databases, SSH key or backup key.
- It never reaches a server or sends anything to one.

### Every table

moin cloud keeps three tables:

- `reports`: the last report of each server, without its alert channels. When it came. Whether the server is silent.
- `domains`: each domain it visits. Up or down, since when, and why.
- `outages`: each time a server went silent or a domain was down. From, to, and why.

It also keeps:

- `users`: who signs in. A mail.
- `sessions`: each browser and CLI signed in. Only a fingerprint of its token.
- `logins`: sign-in links and CLI codes that wait. Only fingerprints.
- `workspaces`: what a user owns. One each.
- `subscriptions`: the trial and the Stripe subscription of a workspace.
- `servers`: the servers that may report. Only a fingerprint of each token.
- `backups`: the locked backups it keeps. Server, app, database, time and size.
- `counts`: deploys per day, for the landing page. No customer in it.

## Commands go in

`moin app deploy --app my-app --server my-server` is `ssh` to `my-server`, then the work on the server. There is no service in between.

- Who can command your server: whoever can SSH to it as root. Nobody else.
- moin opens no port for itself. After the first deploy, public SSH closes too, and SSH comes only over Tailscale. [Security](/docs/security)
- moin runs as root on the server. For a user who is not root, it runs `sudo` by itself.
- Your computer keeps a list of your servers, in `~/.config/moin/servers`: each server's name, and how this computer reaches it with `ssh`, like `root@203.0.113.7`. The name itself lives on the server. `moin` alone shows them. On a new computer, `moin server add root@203.0.113.7` puts one back, with its name.

## Reports go out

Every minute the daemon tells moin cloud what it sees: the apps, their domains, the backups and the last restore check. moin cloud answers with a status code, and the daemon acts on nothing in it.

- The daemon alerts what it sees while it lives: a backup that failed, a check that failed, an app that crashes, a full disk.
- moin cloud alerts what a dead server can't: that it went silent, or that a domain is down from outside.

## The way back

There is one way back, and you take it yourself: a restore. Your CLI asks the server to fetch a backup from the bucket and put it back. From moin cloud, your CLI gets a download address and hands it to the server over SSH, with your backup key. [Backups](/docs/backups#restore)

## When a server dies

Safe:

- your code, in git
- your backups, in your bucket or moin cloud
- its last report and its outages, on moin cloud

Gone:

- the logs
- the env vars. Keep a copy in your password manager.

To come back: a new server, `moin app deploy`, `moin backup restore`. [When the server is gone](/docs/backups#when-the-server-is-gone)

## What a deploy does

1. Your computer sends the committed source of the folder over SSH, as a tar file.
2. The server builds it. With a `Dockerfile` or a `compose.yml`, from those. Without, moin builds it with [Railpack](https://railpack.com).
3. It starts the new deploy and waits until it runs.
4. The [proxy](/docs/basics/proxy) points your domains at it, with HTTPS from Let's Encrypt.
5. If the new deploy does not come up, the one before runs again.

No registry, no build on your computer, no CI needed. Want a registry anyway? `moin app deploy --app my-app --server my-server --image ghcr.io/you/my-app:1.4` makes the server pull the image, and `moin registry add` logs it in to a private one. [Deploy](/docs/deploy#deploy-an-image-from-your-registry)

## Files on the server

moin keeps its files in the four standard places of Linux, like k3s and Docker do. The program in `/usr/local/bin`. The services that start at boot in `/etc/systemd/system`. The settings in `/etc/moin`. The data in `/var/lib/moin`.

Settings and data live apart. So removing moin can keep your settings, and your apps keep their data. [Remove moin](/docs/cli#remove-moin-from-a-server)

Each app has its own network. Apps can't reach each other inside the server, unless you put them on a network with `moin network add`. [Several apps on one server](/docs/deploy#several-apps-on-one-server) The proxy joins the network of each app with a domain, and brings the web in. It never joins a network you made. [The proxy](/docs/security#the-proxy)

The proxy sees only two folders: `traefik` and `routes`.

Your team is the keys in `/root/.ssh/authorized_keys`. `moin key add` and `moin key rm` change it. [Teams](/docs/teams)

The files marked secret hold keys or passwords. Only root can read them. [Where your secrets live](/docs/security#where-your-secrets-live) The config key by key: [Server config](/docs/config). Backups and undos: [Backups](/docs/backups#undo-a-restore).

```text
/usr/local/bin/moin                       the program: the CLI and the daemon in one
/etc/systemd/system/                      the services that start at boot
├── moin-daemon.service                   runs the daemon
└── moin-firewall.service                 loads the firewall at boot (only once moin closes a port)
/etc/moin/                                the settings
├── config.yml                            the server's config, and what is closed. secret: bucket key, tokens
├── backup.key                            secret: the server's own backup key
└── firewall.nft                          the firewall's rules, for boot (only once moin closes a port)
/var/lib/moin/                            the data
├── state.db                              what moin remembers, in SQLite: the problems that are open now, the last backup and check of each database, every restore check, each restore (written down before it starts)
├── locks/                                one change of an app at a time
│   ├── my-app.lock                       held while a deploy or command changes my-app
│   └── my-app.restore                    held while my-app restores or makes a backup
├── bin/railpack-<version>                Railpack, fetched the first time an app needs it
├── traefik/                              the proxy's own folder, the only one it writes
│   └── acme.json                         the HTTPS certificates. secret: their private keys
├── routes/                               the proxy reads it, read-only
│   └── my-app.yml                        my-app's domains and password hash, written by moin
└── apps/
    ├── .tmp/                             uploads, backups and clones on their way, removed when done
    └── my-app/
        ├── app.json                      what moin knows about it: live deploy, stopped, images, domains, the hash of its password, the branch or image it follows
        ├── app.env                       secret: the app's env vars
        ├── deploy.key                    secret: the read-only deploy key (only for a branch it follows)
        ├── known_hosts                   the git host's key, from the first fetch (only for a branch it follows)
        ├── undos/<service>/              a database before a restore: MySQL, MongoDB, ClickHouse
        ├── volumes/                      the folders your compose file mounts, like ./data
        │   └── …/<db>.moin-before-<id>   a SQLite database before a restore, next to it
        └── deploys/<n>/                  one folder per deploy
            ├── src/                      your source, as sent or cloned
            ├── .env                      the .env of your source, if it has one
            ├── base.json                 your compose file, as moin read it
            ├── compose.json              the compose file that runs
            ├── deploy.json               where the deploy came from and how it ended, what moin found, what the cleanup keeps
            ├── deploy.log                the deploy's log
            └── railpack-*.json           Railpack's plan and findings (only built with Railpack)

# Not moin's folders, but moin writes here too:
/root/.ssh/authorized_keys                your team: one line per SSH key that may log in as root. SSH's file
/root/.docker/config.json                 secret: registry logins from moin registry add. Docker's file
/var/lib/docker/volumes/                  the named volumes of your apps (<app>_<volume>). Docker's own folder
```

Each app runs as plain Docker Compose. Nothing in it needs moin to run.

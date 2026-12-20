---
title: "Get started"
description: "From a fresh server to a live app in about two minutes. Two commands: moin server add, then moin app deploy."
group: "Start"
order: 1
---

moin puts your app on your own server. It backs up its database, and every day it checks that the backup comes back.

You need two things:

- A Linux server you can reach with `ssh`, as root or with `sudo`. 64-bit, Intel or ARM. Any provider.
- Your app in a git repository on your computer.

That is all. No account. No Docker on your computer.

Never rented a server? Start with the [Basics](/docs/basics/servers), or follow [from zero to live](/docs/basics/from-zero-to-live).

## 1. Install moin

On your Mac or Linux computer:

```bash
curl -fsSL https://moin.run/cli.sh | sh
```

It downloads `moin` from the newest GitHub release, and installs it only when the release's signature checks out. It puts it in `/usr/local/bin`, or in `~/.local/bin` when that is not writable. When that folder is not on your PATH, it prints the one line that adds it. Later, `moin update` updates it.

The check needs `ssh-keygen` from OpenSSH 8.1 or newer. Every Mac has it, and so does almost every Linux. [Updates](/docs/security#updates)

## 2. Add your server

```bash
moin server add root@203.0.113.7
```

`root@203.0.113.7` is how you reach the server with `ssh`: `user@host`, an IP, a tailnet name, or a name from your `~/.ssh/config`. If `ssh root@203.0.113.7` works, this works.

```text
✓ Name for this server, like web-1? my-server
✓ Set up moin on root@203.0.113.7? yes
✓ installing Docker  41s
✓ installing moin v1.2.3  1s
✓ starting the daemon: backups, checks, reports  1s
✓ my-server runs moin now. Deploy an app from its folder: moin app deploy --app <app> --server my-server
```

The name lives on the server. Every command takes it, never the IP. A teammate who adds the same server gets the same name, without typing it. In a script: `--name my-server --yes`.

## 3. Deploy

Go to your app's folder and deploy to your server:

```bash
cd my-app
moin app deploy --app my-app --server my-server
```

```text
my-app · 3f2a9c1 → my-server
✓ sending the source
✓ starting the proxy on ports 80 and 443
✓ detected compose, service web on port 3000
✓ building  9s
✓ starting  12s
✓ database /data/my-app.db (/var/lib/moin/apps/my-app/volumes/data/my-app.db)
✓ waiting for the certificate  8s
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
  SQLite found. No backup yet: moin backup set --server my-server --bucket <name>
  Nobody watches my-server yet. If it dies at 3 a.m., your users tell you first.
  moin cloud connect --server my-server   30 days free. No card.
```

Your app is live, with HTTPS. On a fresh server both steps take about two minutes. Most of it is installing Docker. Each step shows a spinner while it runs, then a tick and how long it took. What Docker and the build print shows dimmed under the step, and stays only when a step fails.

## What happened

1. `moin server add` installed Docker and moin on the server, once, and gave it its name.
2. `moin app deploy` logged in to `my-server` over SSH, with your key.
3. It sent the last commit of the folder, as the app `my-app`. Changes you did not commit stay on your computer.
4. The server built the app and started it, behind the [proxy](/docs/basics/proxy) on ports 80 and 443.
5. It gave the app an address that needs no DNS: `https://my-app.203-0-113-7.sslip.io`. Not on a server behind NAT, like on AWS EC2, Google Cloud or Azure: there, add a domain with `moin domain add my-app.example.com --app my-app --server my-server`. [Your own domain](/docs/basics/dns#your-own-domain)

`--app` names the app, `--server` the server. moin never takes either from your folder. The next deploy is the same command.

## 4. Close public SSH

Install Tailscale on your computer first, and log in: [tailscale.com/download](https://tailscale.com/download). A Tailscale account is enough. The free plan works. Without it, moin does not ask, and says what to install.

Right after the first deploy, moin asks:

```text
? Close public SSH, only Tailscale from now on? [y/N]
```

Press `y`. moin puts the server in your tailnet, your own private network. It makes sure a new SSH session over Tailscale works, and only then closes port 22 to the internet. If you can't get back in within 2 minutes, port 22 opens again by itself.

moin connects to `my-server` at its tailnet address from then on. For `ssh` of your own, it prints the new way in. From then on, nobody on the internet can reach port 22. [Security](/docs/security#ssh-only-over-tailscale)

## 5. See it

```bash
moin
```

On a terminal, this opens the terminal UI: three tabs, Apps, Servers and Backups, live. Pick an app and press Enter for its logs. `ctrl+k` runs any command, `1` `2` `3` switch the tab, `?` shows the keys, `q` quits. Under the tabs moin says what needs you, with the command that settles it. [The terminal UI](/docs/cli#the-terminal-ui)

Before your first server, `moin` shows three steps instead: `moin server add <user@host>`, `cd my-app`, `moin app deploy --app <app> --server <name>`.

## 6. Back it up

moin finds SQLite, Postgres, MySQL, MariaDB, MongoDB and ClickHouse by itself. It needs a place to put the backups: a bucket, at any S3-compatible provider.

```bash
moin backup set --server my-server --bucket backups
```

moin asks for the endpoint, the access key and the secret key. The secret never lands in your shell history. The server tries the bucket first, and keeps it only when that works.

```text
✓ my-server backs up to backups. The first backups come within a minute
  See them with moin backup --server my-server
✓ Locked: a hacked server can't delete your backups.
```

Then moin shows your backup key, once. Every backup is encrypted for it. Put it in your password manager, and paste it back: moin opens a fresh backup with it, to prove it works. When the server is gone, only this key opens its backups.

From then on it backs up every database every hour, and every day it restores the newest backup and reads it. [Backups](/docs/backups)

## 7. Watch it

A dead server can't tell you it's dead. moin cloud notices: `moin cloud connect --server my-server`. Without it, point an uptime monitor, like UptimeRobot, at your domains. [moin cloud](/docs/cloud)

## 8. Add your domain

```bash
moin domain add my-app.example.com --app my-app --server my-server
```

It makes a new deploy of the app, with the domain. Where you bought the domain, add an A record: `my-app.example.com` to your server's IP. HTTPS comes by itself once the DNS points at the server. [Deploy](/docs/deploy#domains)

## If something breaks

- **`ssh root@203.0.113.7` does not work.** Fix that first. moin goes the same way.
- **You log in as a user, not as root.** moin runs `sudo` for you. It needs sudo without a password.
- **The build fails.** moin shows why. The live deploy keeps running.
- **The new deploy does not start.** moin says why, and the deploy before it runs again.
- **Setting up fails halfway.** Run `moin server add root@203.0.113.7` again. What is installed already stays.
- **`cli.sh` says the signature does not check out.** `ssh -V` shows your OpenSSH. Older than 8.1? Update it, then run `cli.sh` again.
- **Locked out after closing SSH.** In your provider's web console, run `/usr/local/bin/moin daemon unlock`. [The way back in](/docs/security#the-way-back-in)

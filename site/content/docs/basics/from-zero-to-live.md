---
title: "From zero to live"
description: "One tutorial. Start to end. Make a key. Rent a server. Deploy your app. Add a domain. Close every port. Back it up. Restore it."
group: "Basics"
order: 1
---

No server yet. This page takes you from nothing to a live app with closed ports and checked backups. Every step links to the topic page behind it.

```text
┌───────────────────────┐       ┌──────────────────────────┐
│ Your code             │──────▶│ moin app deploy          │
│ committed in git      │       │ sent over SSH            │
└───────────────────────┘       └────────────┬─────────────┘
                                             │
                                             ▼
┌───────────────────────┐       ┌──────────────────────────┐
│ Live HTTPS URL        │◀──────│ Build & health check     │
│ auto certificates     │       │ on your server           │
└───────────────────────┘       └──────────────────────────┘
```

## 1. Make a key

On your computer, make an SSH key if you do not have one:

```bash
ssh-keygen -t ed25519 -C "ada@computer"
cat ~/.ssh/id_ed25519.pub
```

Copy the line starting with `ssh-ed25519` for the next step. [SSH and keys](/docs/basics/ssh)

## 2. Rent a server

Create an Ubuntu LTS VPS (2 vCPU, 4 GB RAM, IPv4) at a provider like Hetzner or DigitalOcean. Paste your public key and note its IP (`203.0.113.7`).

Check that you can log in: `ssh root@203.0.113.7`, type `yes` once, then `exit`.

Or skip renting by hand: after installing `moin` below, run `moin server create` to rent a server at Hetzner, DigitalOcean, Vultr, Linode, Scaleway, or UpCloud and set up moin in one command. [What is a server](/docs/basics/servers)

## 3. Add the server

Install `moin` on your computer (verified against its release signature) and add the server:

```bash
curl -fsSL https://moin.run/cli.sh | sh
moin server add root@203.0.113.7
```

```text
✓ Name for this server, like web-1? my-server
✓ Set up moin on root@203.0.113.7? yes
✓ installing Docker  41s
✓ installing moin v1.2.3  1s
✓ starting the daemon: backups, checks, reports  1s
✓ my-server runs moin now. Deploy an app from its folder: moin app deploy --app <app> --server my-server
```

This installs Docker and moin in about two minutes. Every later command uses `my-server`. [Get started](/docs/getting-started)

## 4. Deploy

Install and sign in to Tailscale on your computer first if you want to close public SSH right after deploy.

Your app must be in git with at least one commit:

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
✓ database postgres-db (Postgres, service db)
✓ waiting for the certificate  8s
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
  Postgres found. No backup yet: moin backup set --server my-server --bucket <name>
  Nobody watches my-server yet. If it dies at 3 a.m., your users tell you first.
  moin cloud connect --server my-server   30 days free. No card.
```

`--app` names the app, never the folder. moin detects how to build it:

| Your folder has | moin builds |
| --- | --- |
| `compose.yml` | the compose app as is |
| `Dockerfile` | that Dockerfile |
| `go.mod`, `package.json`, `requirements.txt`, `pyproject.toml`, `Gemfile`, `composer.json`, `index.php` | Go, Node/Bun, Python, Ruby/Rails, or PHP with [Railpack](https://railpack.com) |

Without a compose file, listen on `PORT` (`8080`, or your Dockerfile's `EXPOSE` port) on all addresses, and put SQLite files in `DATA_DIR` (`/data`) so they stay backed up. Set secrets with `moin env set <NAME> --app my-app --server my-server`. [Docker and compose](/docs/basics/docker)

## 5. Close SSH

With Tailscale running on your computer, moin asks right after your first deploy:

```text
? Close public SSH, only Tailscale from now on? [y/N]
```

Press `y`. moin joins the server to your tailnet, tests SSH over it, and then closes port 22. No prompt? Run `moin server secure --server my-server`. [Tailscale](/docs/basics/tailscale)

## 6. Add a domain

```bash
moin domain add my-app.example.com --app my-app --server my-server
moin app restart --app my-app --server my-server
```

Add an A record (`my-app` → `203.0.113.7`) at your DNS provider. HTTPS follows automatically. [Domains and DNS](/docs/basics/dns)

### Close the rest

To close ports 80 and 443 too, run:

```bash
moin server secure --server my-server
```

Paste a Cloudflare Tunnel token and point `my-app.example.com` to `http://moin-traefik:8080` in the tunnel's Public Hostnames. No public web, SSH, or other TCP ports stay open on your server. Press Enter without a token to keep ports 80 and 443 open and close everything else. [Cloudflare Tunnel](/docs/basics/cloudflare-tunnel)

## 7. Back up

Create an S3-compatible bucket at another provider, then point your server at it:

```bash
moin backup set --server my-server --bucket backups
```

Enter the endpoint, access key, and secret key. moin shows your backup key once:

```text
✓ my-server backs up to backups. The first backups come within a minute
  See them with moin backup --server my-server
✓ Locked: a hacked server can't delete your backups.

Your backup key for my-server. It is shown once.
Every backup is encrypted before it leaves the server. When the server is gone, only this key reads the backups. Keep it in your password manager.

  AGE-SECRET-KEY-PQ-1…

✓ Paste your backup key, to confirm that you have it: hidden
✓ Your key opens backups of my-server made with it
```

Save the key in your password manager before pasting it back. [What a backup is](/docs/basics/backups)

List backups and test a restore on a quiet day (`moin backup restore` keeps the previous data as an undo):

```bash
moin backup --app my-app --server my-server
moin backup restore --app my-app --server my-server --to <backup>
```

Checked backups show `✓ checked`. [Backups](/docs/backups#restore)

## 8. Watch

A dead server cannot tell you it is down. Connect it to moin cloud (or point an uptime monitor like UptimeRobot at your domains):

```bash
moin cloud connect --server my-server
```

```text
→ Sign in to moin cloud in the browser, and allow the code K7QF-92MD: https://cloud.moin.run/cli?code=K7QF-92MD
✓ Signed in to moin cloud
✓ my-server reports to moin cloud every minute
  See it with moin cloud
```

Your app is live, locked down, backed up every hour, and checked every day. Every future deploy is one command:

```bash
moin app deploy --app my-app --server my-server
```

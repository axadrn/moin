---
title: "Quickstart"
nav: "Quickstart"
description: "From an empty Linux server to a live app with HTTPS and tested backups."
group: "Docs"
order: 1
---

You need:

- a 64-bit Linux server you can reach over SSH as `root` or with passwordless `sudo`. Ubuntu or Debian is the safe choice.
- an app in a git repository.

You do not need an account, and you do not need Docker on your computer.

## 1. Install the CLI

```bash
curl -fsSL https://moin.run/cli.sh | sh
```

The installer [checks the signature](/docs/security#updates) before it installs anything.

## 2. Add your server

```bash
moin server add root@203.0.113.7
```

moin installs Docker if it is missing and starts `moin-daemon`. It asks for a name: this page uses `my-server`. An alias from `~/.ssh/config` works too.

## 3. Create `moin.yml`

In your app's folder:

```bash
cd my-app
moin init
git add moin.yml && git commit -m "add moin.yml"
```

`moin init` asks one question at a time and writes a file like this:

```yaml
app: my-app
server: my-server
from: railpack           # or a block with dockerfile, image, compose
volumes:
  - ./data:/app/data     # this folder survives every deploy
domains:
  - my-app.example.com
backups: hourly
keep: 7d
files: true
follow: off              # or deploy on every git push
```

Not sure what to pick, or do you need a database? See [Which build](/docs/deploy#which-build).

No app at hand? `mkdir umami && cd umami && moin init --catalog umami` writes the files for a ready one. See [Catalog](/docs/catalog).

Does your app run on Coolify, Dokploy, Kamal, CapRover, or Dokku today? See [Switch to moin](/docs/switch).

With `railpack`, your app must listen on `$PORT`, and your repo must say its language version. If the version is missing, moin shows the lines to add.

## 4. Deploy

If your app needs secrets, set them first. `moin env set` asks for the value without showing it:

```bash
moin env set DATABASE_URL --app my-app --server my-server
```

Then deploy:

```bash
moin app deploy
```

moin sends your last commit to the server, builds it there, and prints the HTTPS address.

- **With a domain:** point its `A` record at your server's IP. The certificate comes by itself.
- **Without a domain:** you get `https://my-app.<ip>.sslip.io`. Behind NAT, like on AWS, GCP, or Azure, use a real domain.

## 5. Turn on backups

Take any S3 bucket: Cloudflare R2, AWS S3, Backblaze B2, Hetzner Object Storage, or MinIO.

```bash
moin backup set --server my-server --bucket my-backups
```

moin asks for the bucket's keys and shows you a backup key once. Save it in your password manager: without it, nobody can read your backups when the server is gone.

From now on moin backs up every database on your schedule and restores one backup a day to prove it works. See [Backups](/docs/backups).

## 6. Close the ports

Install [Tailscale](https://tailscale.com/download) on your computer and sign in. Then:

```bash
moin server secure --server my-server
```

SSH moves into your private Tailscale network and a firewall closes every other port except 80 and 443. If the new way in does not work, port 22 opens again after 2 minutes. See [Close SSH](/docs/security#close-ssh).

## 7. Optional: connect moin cloud

A dead server cannot tell you that it died. [moin cloud](/docs/cloud) checks from outside every minute, and keeps a locked copy of your database backups:

```bash
moin cloud connect --server my-server
```

## Troubleshooting

- **SSH fails:** try `ssh root@203.0.113.7` first.
- **The deploy fails:** the old version stays live. moin prints the log, and `moin app history v2 --app my-app --server my-server` shows it again.
- **Setup interrupted:** rerun `moin server add root@203.0.113.7`.
- **Signature check failed:** you need OpenSSH 8.1 or newer: `ssh -V`.
- **Locked out of SSH:** open your provider's web console and run `/usr/local/bin/moin daemon unlock`. See [The way back in](/docs/security#the-way-back-in).

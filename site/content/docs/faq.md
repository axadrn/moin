---
title: "FAQ"
description: "Short answers. What moin is. What it needs. Where your data is. Who can reach your server. The license."
group: "Reference"
order: 4
---

## What is moin?

Deploy anything. Lose nothing. Like `ssh my-server` and `./deploy.sh`, in one command. One command puts your app on your server. Every backup is restored and checked, every day. Nothing but your SSH key can command your server.

## Is there a dashboard?

No. The CLI is the interface, with `--json` for scripts and AI agents. `moin` alone opens a terminal UI. moin cloud has a few small pages that only show. [CLI](/docs/cli)

## Do I need an account?

No. moin cloud is the one part with an account. [moin cloud](/docs/cloud)

## Who tells me when my server dies?

moin cloud. A dead server can't send an alert itself. Without moin cloud, point any uptime monitor, like UptimeRobot, at your domains. Everything that runs on your own server stays free and open source: deploys, backups, restore checks, and alerts while the server lives, also by email through your own mail server. [moin cloud](/docs/cloud#without-moin-cloud)

## Do I need Docker?

Not on your computer. moin installs Docker on the server. Only an image you built on your computer needs Docker there: `moin app deploy --app my-app --server my-server --image my-app:dev` sends it.

A server that has Docker already needs Docker 28 or newer. `moin server add` and `moin update` say so when it is older, and change nothing.

## Which servers work?

Any 64-bit Linux server, Intel or ARM, you can reach with SSH. As root, or as a user with sudo without a password. Any provider.

## Does moin build on its own servers?

No. Your server builds your app. Your source goes from your computer to it over SSH, and nowhere else.

## Do I need a domain?

Not to start. Every app answers at an address that needs no DNS, like `https://my-app.203-0-113-7.sslip.io`, with HTTPS. Not on a server behind NAT, like on AWS EC2, Google Cloud or Azure: there, add a domain.

## Where is my data?

On your server, under `/var/lib/moin/apps/<app>/volumes`, and in Docker's named volumes. The backups are in your bucket.

## Can a hacked server delete my backups?

Yes, unless your bucket is locked. Your server holds the key to your bucket, and that key can delete. Two ways out:

- Lock your bucket. moin checks it and says `Locked`. [Lock your bucket](/docs/backups#lock-your-bucket)
- Use moin cloud. It keeps a backup your server can't delete, for 14 days. [A backup your server can't delete](/docs/cloud#a-backup-your-server-cant-delete)

## Does moin back up my files?

No. moin backs up databases: SQLite, Postgres, MySQL, MariaDB, MongoDB and ClickHouse. [Backups](/docs/backups)

## Can my team deploy?

Everyone whose SSH key may log in as root can. `moin key add anna.pub --name anna --server my-server`. [The team](/docs/security#the-team)

## Can an AI agent use it?

Yes, through the CLI, like you do. [AI agents](/docs/cli#ai-agents)

## How is moin different from Coolify or Kamal or uncloud?

Coolify and Dokploy are dashboards that hold a key to your server. Kamal and uncloud run over SSH like moin, and do several servers. moin restores and checks your backups every day, and moin cloud notices when a server is gone. [Every fact, with its source](/compare)

## Does my server update by itself?

Never. `moin update` updates it, when you run it. [Updates](/docs/security#updates)

## Is moin open source?

Yes, all of it: Apache-2.0, at [github.com/axadrn/moin](https://github.com/axadrn/moin). Free.

## Can I contribute?

Open an issue: a bug report, an idea, a question. Pull requests are welcome after a yes in an issue. Typos and broken links are fine without one. A merged pull request earns a [year of moin cloud free](https://github.com/axadrn/moin/discussions/178). See [CONTRIBUTING.md](https://github.com/axadrn/moin/blob/main/CONTRIBUTING.md). [Open an issue](https://github.com/axadrn/moin/issues)

## Why the name?

**moin** /mɔɪn/ is Hamburg for hello, at any hour. Hamburg is a container port. Your apps are containers too, and moin ships them to your servers.

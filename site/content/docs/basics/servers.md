---
title: "What is a server"
nav: "Servers"
description: "A server is a computer that never sleeps. A VPS is a slice of a big one that you rent. What to pick. What it costs."
group: "Basics"
order: 2
---

A server is an always-on computer in a data center with a public address. Your computer can sleep while your app keeps running.

## A VPS

A provider splits a big machine into slices. Each slice is a VPS (virtual private server) with its own disk, memory, and IP address.

```text
one big computer in a data center
┌─────────────────────────────────────┐
│ ┌────────┐ ┌────────┐ ┌────────┐    │
│ │ VPS    │ │ VPS    │ │ VPS    │    │
│ │ yours  │ │ someone│ │ someone│    │
│ │ 2 vCPU │ │ else's │ │ else's │    │
│ │ 4 GB   │ │        │ │        │    │
│ └────────┘ └────────┘ └────────┘    │
└─────────────────────────────────────┘
```

You rent it by the hour or month and get `root`, the user who controls everything. Unlike a hosted platform, the machine is yours.

## Providers

Hetzner, DigitalOcean, Vultr, Linode (Akamai), Scaleway, and UpCloud all work with `moin server create` out of the box.

Any other provider works too: moin runs on any 64-bit Ubuntu 24.04 or Linux server (Intel or ARM) you can reach over SSH.

## What to pick

- **Image: Ubuntu LTS**, the newest `.04` release (five years of security updates, like 24.04).
- **Size: 2 vCPU, 4 GB RAM.** Building apps on the server needs memory. You can resize later.
- **Disk: 40 GB or more** for Docker images, logs, and data.
- **Location:** close to your users.
- **IPv4 address:** keep it enabled; the instant address and many visitors need it.
- **SSH key:** paste your public key so you log in without a password. [SSH and keys](/docs/basics/ssh)

Shared vCPU is fine to start; dedicated vCPU is steadier under heavy load.

## Cost

A server of that size costs around 5 to 25 dollars or euros a month, depending on provider and region. Extras like an IPv4 address, whole-disk snapshots, or heavy traffic can add a little.

Provider snapshots copy the whole disk, but they do not replace a tested database backup. [What a backup is](/docs/basics/backups)

## What you get

After a minute, your provider gives you an IP address like `203.0.113.7` plus two ways in:

- **The web console:** a browser screen and keyboard that works even when SSH does not.
- **Root SSH:** `ssh root@203.0.113.7` from your computer.

The server starts empty. Run `moin server add root@203.0.113.7` and moin installs the rest. On Hetzner, DigitalOcean, Vultr, Linode, Scaleway, or UpCloud, you can also run `moin server create` from your terminal. Your API token stays local, your provider bills you directly, and moin never deletes servers.

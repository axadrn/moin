---
title: "Introduction"
nav: "Introduction"
description: "Plain-English server fundamentals with zero jargon: Linux, SSH, Docker, DNS, Proxy, Tailscale, Cloudflare Tunnel, and Backups."
group: "Basics"
order: 0
---

Basics is for anyone running their own server for the first time, or anyone who wants a clear refresher without DevOps jargon. Every page explains one concept in plain English and shows how it fits together when you run apps with moin.

## Start with the walkthrough

If you want to go from nothing to a live app with HTTPS, closed ports, and daily checked backups, start with [From zero to live](/docs/basics/from-zero-to-live). Every step links straight to the topic page that explains what happened.

## Topics covered

- [What is a server](/docs/basics/servers): renting a VPS, picking a size, and what it costs.
- [Linux and the terminal](/docs/basics/linux): the ten commands you need to look around a server.
- [SSH and keys](/docs/basics/ssh): how your computer logs in safely with a key pair.
- [Domains and DNS](/docs/basics/dns): turning a domain name into your server's IP address.
- [Docker and compose](/docs/basics/docker): images, containers, volumes, and `compose.yml` in one page.
- [Ports and the firewall](/docs/basics/ports): why open ports attract bots and what moin locks down.
- [Proxy](/docs/basics/proxy): how Traefik routes domains and handles automatic HTTPS certificates.
- [Tailscale](/docs/basics/tailscale): moving SSH onto your private tailnet so port 22 stays closed.
- [Cloudflare Tunnel](/docs/basics/cloudflare-tunnel): serving web traffic with zero open public ports.
- [What a backup is](/docs/basics/backups): why untested backups fail and how daily restore checks protect your data.

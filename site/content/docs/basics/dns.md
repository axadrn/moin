---
title: "Domains and DNS"
nav: "DNS"
description: "A domain is a name. DNS is the phone book that turns it into your server's address. A, AAAA and CNAME records. The address moin gives you first."
group: "Basics"
order: 5
---

Your server has an IP address like `203.0.113.7`. People type a name like `my-app.example.com`. DNS is the internet's phone book that turns the name into the address.

```text
browser: where is my-app.example.com?
   │
   ▼
DNS: my-app.example.com  A  203.0.113.7
   │
   ▼
browser ──▶ 203.0.113.7, your server
```

## A domain

Rent a domain like `example.com` at any registrar (around 10 to 50 a year). Subdomains under it (`my-app.example.com`, `api.example.com`) are free.

## Records

Add DNS records where you manage your domain:

| Record | Meaning | Example |
| --- | --- | --- |
| `A` | points a name to an IPv4 address | `my-app` → `203.0.113.7` |
| `AAAA` | points a name to an IPv6 address | `my-app` → `2001:db8::7` |
| `CNAME` | points a subdomain to another name | `www` → `my-app.example.com` |

Use `@` for the bare domain (`example.com`). `CNAME` only works on subdomains, not `@`.

## Wait time

Each record has a TTL (time to live) saying how long others remember the answer. New records appear within minutes; edits to old ones can wait up to the old TTL (set it to 5 minutes during setup).

Check what the world sees:

```bash
dig +short my-app.example.com
```

## Instant address

Before setting up DNS, moin gives every app a live HTTPS address via [sslip.io](https://sslip.io):

```text
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
```

`sslip.io` resolves any name containing an IP to that IP. It needs a public IPv4 address and ports 80 and 443. Servers that only have a private IP on the machine itself (like AWS EC2, Google Cloud, or Azure) skip the instant address; add your own domain below.

## Your domain

```bash
moin domain add my-app.example.com --app my-app --server my-server
moin app restart --app my-app --server my-server
```

`moin domain add` saves the domain without restarting so you can batch changes, and `moin app restart` applies them. Add an A record pointing `my-app` to your server's IP, and Let's Encrypt issues the HTTPS certificate automatically. [Domains](/docs/deploy#domains)

Behind a Cloudflare Tunnel, point DNS to Cloudflare and route the domain in the tunnel's Public Hostnames instead. [Cloudflare Tunnel](/docs/basics/cloudflare-tunnel)

## If it fails

- **Server not found:** check `dig +short` for missing or old records and wait out the TTL.
- **Certificate warning:** wait a few minutes after DNS points to your server for Let's Encrypt to finish.
- **Bare domain:** add an A record for `@`, run `moin domain add example.com --app my-app --server my-server`, and restart the app.

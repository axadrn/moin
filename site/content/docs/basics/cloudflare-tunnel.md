---
title: "Cloudflare Tunnel"
description: "Visitors reach your app. Your server has no open web port. How a Cloudflare Tunnel works. What Cloudflare sees. When to use one."
group: "Basics"
order: 10
---

A Cloudflare Tunnel lets visitors reach your app with zero open ports. Your server dials out to Cloudflare, and Cloudflare forwards visitors down that line.

```text
┌─────────┐   ┌────────────┐               ┌───────────────┐
│ Browser │──▶│ Cloudflare │◀── outbound ──┤ Your server   │
│ visitor │   │ HTTPS here │    tunnel     │ ports 80, 443 │
└─────────┘   └────────────┘               │ stay closed   │
                                           └───────────────┘
```

## How it works

1. `cloudflared` runs on your server and opens an outbound connection to Cloudflare.
2. Your domain points to Cloudflare instead of your server.
3. Cloudflare sends requests for `my-app.example.com` down the tunnel and returns the response.

Because your server never accepts public connections, ports 80 and 443 stay closed and bots scanning your IP find nothing.

## With moin

```bash
moin server secure --server my-server
```

Create a tunnel in the Cloudflare dashboard (Networks, Tunnels, Create a tunnel, Cloudflared). Cloudflare shows an install command. Copy the long text after `--token` and paste it when moin asks. In the tunnel's Public Hostnames, point each domain to moin's [proxy](/docs/basics/proxy):

```text
http://moin-traefik:8080
```

moin redirects `http://` to `https://` on the server (you can also enable Always Use HTTPS under SSL/TLS, Edge Certificates in Cloudflare). Once the tunnel connects, no public web, SSH, or other TCP port remains open on your server. [Cloudflare Tunnel and the firewall](/docs/security#cloudflare-tunnel-and-the-firewall)

Turn it off anytime to return to ports 80 and 443:

```bash
moin server secure --server my-server --tunnel off
```

## What Cloudflare sees

- Cloudflare unlocks HTTPS on its side, so it can read every request in plain text (pages, forms, cookies, logins) plus visitor metadata.
- If Cloudflare goes down, your app is unreachable even while your server is healthy.

In return, your server has no open web ports and Cloudflare filters junk traffic first.

## What you need

- A Cloudflare account (free plan works).
- Your domain's DNS hosted at Cloudflare. [Domains and DNS](/docs/basics/dns)
- A custom domain (`*.sslip.io` needs ports 80 and 443 and does not work behind a tunnel).

## When to use

Use a tunnel when you want zero open ports, already use Cloudflare DNS, and are fine with Cloudflare reading your traffic.

Skip it if no third party may see your traffic, you run apps that do not speak web traffic (like game servers or mail servers), or you want the instant `*.sslip.io` address. Without a tunnel, moin keeps only ports 80 and 443 open with direct Let's Encrypt HTTPS.

---
title: "Proxy"
description: "The doorman in front of your apps. One way in for every domain. HTTPS by itself. What moin runs for you, and what you never touch."
group: "Basics"
order: 8
---

Your server receives web traffic on ports 80 and 443, while several apps run inside Docker on their own ports. The proxy (reverse proxy) is the doorman that sends each visitor to the right app by domain name.

```text
my-app.example.com ──┐                     ┌──▶ my-app    :3000
                     ├──▶ 80 / 443 proxy ──┤
blog.example.com ────┘    HTTPS here       └──▶ my-blog   :8080
```

## What it does

- **Routes domains:** one entry point on ports 80 and 443 for every app on the server.
- **Automatic HTTPS:** gets and renews free Let's Encrypt certificates, while apps speak plain HTTP behind it.
- **HTTP to HTTPS:** redirects `http://` visitors to `https://`.
- **Keeps apps private:** only the proxy faces the internet; your apps publish no ports.

## With moin

moin runs one `moin-traefik` container for all apps on the server and starts it on your first deploy. You never configure it by hand.

Each app gets its own Docker network. The proxy joins only apps with a domain and reads only route files written by moin, and it cannot control Docker. [The proxy](/docs/security#the-proxy)

- `moin domain add` and `moin password set` save changes; `moin app restart` applies them.
- `moin update` upgrades the proxy when a release includes one.
- `traefik.` labels in `compose.yml` are ignored; moin controls all routes.
- Inspect the generated proxy config with `moin app compose --app my-app --server my-server`.

If port 80 is already taken (for example by nginx), moin tells you before starting the proxy. [If it breaks](/docs/deploy#if-it-breaks)

## With a tunnel

To avoid keeping ports 80 and 443 open to bots, put a Cloudflare Tunnel in front of the proxy and close both ports:

```bash
moin server secure --server my-server
```

Use a tunnel when you are fine with Cloudflare seeing your traffic. [Cloudflare Tunnel](/docs/basics/cloudflare-tunnel) · [Cloudflare Tunnel and the firewall](/docs/security#cloudflare-tunnel-and-the-firewall)

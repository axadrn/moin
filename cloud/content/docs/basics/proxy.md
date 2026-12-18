---
title: "Proxy"
description: "The doorman in front of your apps. One way in for every domain. HTTPS by itself. Caddy, nginx and Traefik. Why moin runs Traefik. What you never touch."
group: "Basics"
order: 5
---

Your server has two doors for the web: ports 80 and 443. You may run several apps on it. Each has its own domain. Each listens on a port of its own, inside Docker.

So who sends a visitor to the right app? The proxy. It is the doorman.

```text
my-app.example.com ──┐                     ┌──▶ my-app    :3000
                     ├──▶ 80 / 443 proxy ──┤
blog.example.com ────┘    HTTPS here       └──▶ my-blog   :8080
```

Every visitor arrives at the same doors. The proxy reads which domain they asked for. It passes them to that app. And the answer back.

Its full name is reverse proxy. A plain proxy speaks for visitors. A reverse proxy speaks for servers. Everyone just says proxy.

## What it does

- **One way in, many apps.** Every domain comes in on 80 and 443. The proxy knows which app answers which one.
- **HTTPS.** It gets a certificate for each domain from Let's Encrypt. For free. It renews it too. Your app speaks plain HTTP behind it. It never sees a certificate.
- **http to https.** A visitor on `http://` goes to `https://`.
- **A guard.** Your apps need no port open to the internet. Only the proxy does.

## Which ones exist

Three are common. All three are open source. All three are good.

- **nginx.** The oldest and the most used. Fast and small. You write its config by hand. Certificates usually come from a second tool, like certbot.
- **Caddy.** A web server with HTTPS built in. It gets and renews certificates by itself. A short config file.
- **Traefik.** Made for containers. It reads its routes from Docker or from files. HTTPS built in, from Let's Encrypt.

There are more, like HAProxy and Apache. The idea is the same.

## Why moin runs Traefik

moin sets up the proxy for you. Traefik does each job moin needs from it:

- **A file per app.** moin writes the routes of each app to a file of its own. Traefik sees a new file at once. No restart. The other apps keep running.
- **No Docker access.** It reads those files. It writes only its certificates. So the part that faces the internet can't control Docker. [The proxy](/docs/security#the-proxy)
- **Certificates by itself.** A new domain gets its certificate from Let's Encrypt once its DNS points at the server. No step by you.
- **Password and redirects built in.** The [password](/docs/deploy#password) of an app. `www` to the bare domain. http to https. The proxy does them all. Your app does nothing.
- **A door for the tunnel.** Behind a Cloudflare Tunnel, the proxy opens no port. The tunnel reaches it on a door of its own, inside the server.
- **One plain container.** The official image, `traefik`. The file of `moin app compose` runs the same one. So your way out needs nothing of moin.

moin has run Traefik since it first served a domain. It kept it. Caddy could do these jobs too. You don't have to care which.

## What moin does with it

Your first deploy starts it. You see it in the steps:

```text
✓ starting the proxy on ports 80 and 443
```

It is one Docker container, `moin-traefik`. One for all apps of the server.

Each app has its own network. The proxy joins the network of each app with a domain. So apps reach each other through the proxy, like any visitor, or on a network you put them on with `moin network add`. [The proxy](/docs/security#the-proxy)

You never touch it:

- `moin domain add my-app.example.com --app my-app --server my-server` adds a domain. The certificate follows by itself.
- `moin password set --app my-app --server my-server` asks every visitor for a password.
- `moin server update --server my-server` brings a new proxy, when a release has one.
- A `traefik.` label in your `compose.yml` does nothing. The proxy reads only the routes moin writes.

To see it, ask for the compose file of an app with a domain. The proxy is one service in it, with its routes:

```bash
moin app compose --app my-app --server my-server
```

Port 80 already taken, like by an nginx that came with the server? moin says so before it starts the proxy. [If it breaks](/docs/deploy#if-it-breaks)

## Put a tunnel in front

The proxy needs 80 and 443 open to the internet. Bots knock there all day. A door nobody can reach is better.

A Cloudflare Tunnel does that. The proxy gets its visitors through the tunnel. Ports 80 and 443 close.

```bash
moin server secure --server my-server
```

That is our advice, if Cloudflare may see your traffic. [Cloudflare Tunnel](/docs/basics/cloudflare-tunnel) · [Cloudflare Tunnel and the firewall](/docs/security#cloudflare-tunnel-and-the-firewall)

---
title: "Tailscale"
description: "A private network of your own devices. Why SSH should only come over it. Tailnet Lock. The one rule a server needs. Key expiry."
group: "Basics"
order: 9
---

Tailscale creates a private WireGuard network (your tailnet) connecting your computer, phone, and servers. Devices inside see each other by private IP (like `100.64.0.5`) with no open ports; nobody outside sees them.

```text
┌─────────────────┐                    ┌──────────────────┐
│ Public internet │───── blocked ── X  │ SSH (port 22)    │
└─────────────────┘                    │ closed to world  │
                                       └──────────────────┘
┌─────────────────┐   ┌────────────┐   ┌──────────────────┐
│ Your computer   │──▶│ Tailscale  │──▶│ SSH (port 22)    │
│ 100.64.0.2      │   │ private    │   │ open for you     │
└─────────────────┘   │ network    │   │ 100.64.0.5       │
                      └────────────┘   └──────────────────┘
```

## SSH over Tailscale

Public port 22 is constantly scanned by bots. Right after your first deploy, moin offers to move SSH onto your tailnet:

```text
? Close public SSH, only Tailscale from now on? [y/N]
```

Press `y`. moin joins the server to your tailnet, verifies SSH over Tailscale, closes public port 22, and switches to the new IP automatically:

```text
  moin reaches my-server at 100.64.0.5 from now on.
  For ssh of your own: root@100.64.0.5
```

For manual SSH, use `ssh root@100.64.0.5` or update `HostName` in `~/.ssh/config`. [SSH only over Tailscale](/docs/security#ssh-only-over-tailscale)

## What you need

- A Tailscale account (free plan works).
- Tailscale installed and signed in on your computer: [tailscale.com/download](https://tailscale.com/download).

moin installs Tailscale on the server and asks for an auth key (Settings, Keys, Generate auth key) or prints a login link.

## Tailnet Lock

Turn on [Tailnet Lock](https://tailscale.com/kb/1226/tailnet-lock) once so new devices can only join when signed by one of your own devices. Not even Tailscale can add a machine to your tailnet.

## Tags and rules

A fresh tailnet lets your devices talk by default. If you tighten Access controls, tag your servers (`tag:server`) and allow port 22 from your user or computer:

```json
"tagOwners": {"tag:server": ["autogroup:admin"]},
"grants": [{"src": ["ada@example.com"], "dst": ["tag:server"], "ip": ["tcp:22"]}]
```

Assign `tag:server` under Machines, the server's `⋯` menu, Edit ACL tags. If access rules block you, moin prints the exact fix.

## Key expiry

Tailscale device keys expire after a few months, which would cut off SSH. Prevent it in one of two ways:

- **Tag the server:** tagged keys do not expire.
- **Disable key expiry:** Machines, the server's `⋯` menu, Disable key expiry.

Two weeks before a key expires, moin alerts you.

## Locked out?

Open your provider's web console and run:

```bash
/usr/local/bin/moin daemon unlock
```

Port 22 reopens to the internet. [The way back in](/docs/security#the-way-back-in)

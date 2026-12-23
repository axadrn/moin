---
title: "Teams"
description: "Your team is the SSH keys on the server. Add or remove people with moin key. Ship without root using moin follow."
group: "Run"
order: 6
---

Your team is the SSH public keys in `/root/.ssh/authorized_keys`. No moin accounts. No roles.

## Manage keys

Anyone with a key logs in as root and can do everything on that server.

```bash
moin key
moin key add anna.pub --name anna --server my-server
moin key rm anna --server my-server
```

- `moin key` lists every key across every server by name and fingerprint.
- `moin key add` requires a plain public key (`.pub`) and a unique [name](/docs/cli#names) (written as the key comment).
- `moin key rm` removes a key by name or fingerprint, asks first (`--yes` in scripts), and refuses to remove root's last plain key.

Older keys without a comment show as `unknown`—remove by fingerprint and re-add with `--name`.

## Someone leaves

Removing a key blocks future logins, not secrets they already saw. Rotate in this order (`moin key rm` prints this checklist too):

1. `moin key rm anna --server my-server` on every server where `moin key` shows them.
2. Rotate app secrets and run `moin env set <NAME> --app <app> --server my-server`.
3. Rotate your bucket secret key and run `moin backup set --bucket <name> --server my-server`.
4. Generate a new backup key: `moin backup set --new-key --server my-server`.
5. Rotate registry tokens: `moin registry add <registry> <user> --server my-server`.
6. Refresh the `moin cloud` token: `moin cloud connect --server my-server`.
7. Remove them from your Tailscale tailnet.
8. Sign their laptop out of `moin cloud` (`moin cloud logout` on that machine, or revoke its CLI session). [Sessions](/docs/cloud#sessions)

## Ship without root

Give designers or contractors Git push access instead of SSH keys:

```bash
moin follow add --repo git@github.com:you/my-app.git --branch main --app my-app --server my-server
```

Protect `main` with pull request reviews. Every merge deploys within a minute—or follow a CI-pushed image with `--image ghcr.io/you/my-app:main`. [Deploy from CI](/docs/deploy#deploy-from-ci)

## Why no roles

A deploy runs arbitrary code on the server. A "deploy-only" SSH role is security theater, so moin keeps the line sharp: either you hold root SSH, or you push through protected Git branches.

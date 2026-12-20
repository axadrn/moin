---
title: "Teams"
description: "Who may do what. Everyone with a key on the server may do everything. Add and remove people with moin key. Let others deploy with a push to GitHub."
group: "Servers and data"
order: 3
---

Your team is the SSH keys on the server. Whoever has a key there is on the team.

## One key for everything

A key logs in as root. So everyone with a key may do everything on that server: deploy, read env vars, restore, delete.

```bash
moin key
moin key add anna.pub --name anna --server my-server
moin key rm anna --server my-server
```

- `moin key` lists the keys of every server, by name and fingerprint. So you see where a person still is. `--server my-server` shows one.
- `moin key add anna.pub --name anna --server my-server` lets Anna in. Every key needs a name: letters, digits, dots, dashes and underscores. A name is on one key per server. A key that is there already stops.
- `moin key rm anna --server my-server` takes her out. She can't log in from then on. It asks first and names the key, and needs `--yes` in a script. It never takes out root's last plain key.

The name is a label. It is the comment at the end of the key's line in `/root/.ssh/authorized_keys`, on the server. Another name: `moin key rm` the key, then `moin key add` it again.

A key from before keeps the comment at its end, like `anna@computer`, as its name. One without a comment shows as `unknown`. To name it, take it out by its fingerprint, `moin key rm <fingerprint> --server my-server`, then `moin key add anna.pub --name anna --server my-server`.

Two keys with the same name, from before? `moin key rm` takes neither. It prints both keys, with type and fingerprint. Pick the one you mean by its fingerprint: `moin key rm <fingerprint> --server my-server`.

## Someone leaves

`moin key rm` takes the key out. What the person read as root stays read. moin can't take it back. Change what matters:

1. Take the key out, on every server `moin key` shows it on: `moin key rm anna --server my-server`.
2. The env values of the apps, like API keys and passwords: make new ones where they come from, then `moin env set <NAME> --app <app> --server my-server`.
3. The bucket's secret key: make a new one at your provider, then `moin backup set --bucket <name> --server my-server`.
4. Your backup key: `moin backup set --new-key --server my-server`. The server's own key opens its backups too, and root can read it. With a new secret key for the bucket, those backups are out of their reach. [Encryption](/docs/backups#encryption)
5. Registry tokens: make a new one at the registry, then `moin registry add <registry> <user> --server my-server`.
6. The token of moin cloud: `moin cloud connect --server <server>` gives the server a new one.
7. Tailscale: take the person out of your tailnet, in its admin console.
8. moin cloud: sign their computer out, under Settings on [moin.run/cloud](/cloud). [Sessions](/docs/cloud#sessions)

`moin key rm` prints this list too.

## Deploy without a key

Not everyone needs root. A designer or a contractor may only need to ship.

1. Give them push rights on the GitHub repo.
2. Turn on `moin follow` for the app: `moin follow add --repo git@github.com:you/my-app.git --branch main --app my-app --server my-server`.
3. Protect the branch on GitHub. Pull request, review, then merge.

Now a merge to `main` deploys to the server within a minute. The person never gets a key. Whoever can push to that branch can deploy, so protect it. [Deploy from CI](/docs/deploy#deploy-from-ci)

Does your CI build an image? `moin follow add --image ghcr.io/you/my-app:main --app my-app --server my-server` deploys each image it pushes. CI gets no key to the server either. [Deploy after your tests pass](/docs/deploy#deploy-after-your-tests-pass)

## Why no roles per key

A deploy runs code on the server as root. Whoever may deploy may do anything. A role "can deploy, can't read env" would be a lock on an open door.

So moin has no roles. The line is simple: a key is root, or it is not there. The branch protection on GitHub is where you decide who ships.

## What is coming

A log of who did what: which key deployed, rolled back or restored, and when. [Roadmap](/docs/roadmap)

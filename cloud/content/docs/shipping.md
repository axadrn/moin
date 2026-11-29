---
title: "How moin ships"
description: "From a change to your server. Pull requests. Signed releases. Updates you run yourself. How moin.run goes live."
group: "Reference"
order: 4
---

This page is the one place that says how a change gets from the code to your server. When that changes, this page changes in the same pull request.

```text
change → pull request → main → release → GitHub, signed → moin update, when you run it
                                                        → update.sh, when its owner runs it → moin.run
```

## A change

One branch, one small thing. Everyone, maintainers too:

1. A pull request. Nobody pushes to `main`.
2. CI turns green.
3. A maintainer reviews it.
4. A squash merge: one commit on `main`.

Merging ships nothing. The change only lands on `main`. [Contributing](https://github.com/axadrn/moin/blob/main/CONTRIBUTING.md)

## What ships what

| What changed | What ships it | Who gets it |
| --- | --- | --- |
| Only the repository: `AGENTS.md`, tests, workflows | nothing, the merge is enough | nobody |
| The site: docs, blog, landing | a **release**, then its owner rolls it out | moin.run |
| What `moin` does: a feature or a fix | a **release** | everyone who updates |

A release has a version, like `v1.0.0-beta.38`, and its notes in the [changelog](/changelog). The tag `v…` starts it. Only a release goes live, on moin.run too.

## A release

1. The notes go into the changelog, then the tag.
2. The Deploy workflow tests and builds the `moin` binaries and the image of the site.
3. It waits until a maintainer approves the run in GitHub.
4. `SHA256SUMS` lists the binaries, the image of the site by its digest, and the deploy files of moin.run.
5. It signs `SHA256SUMS` with `RELEASE_SIGNING_KEY`, a secret of the GitHub environment `release`, twice: `SHA256SUMS.sig` for `moin update`, `SHA256SUMS.sshsig` for `ssh-keygen` in `cli.sh` and `update.sh`. Only a `v*` tag reaches the key, and only after that approval.
6. It makes the GitHub release as a draft, adds every file, and only then publishes it.

So nobody sees a new version before its signed release is complete.

## Where moin.run runs

moin.run is one Go app. It has one SQLite database. Both live on one server.

Docker Compose starts it. `update.sh` runs Compose, not moin. So moin.run never needs moin to come back.

Its traffic comes in through a Cloudflare Tunnel. No port is open.

The server also runs moin's daemon, as [a server without apps](/docs/security#a-server-without-apps). The daemon keeps the firewall shut. It counts the knocks. It reports them. The knocks on the home page are those.

If moin.run is down, only that number is missing. Nothing else needs moin.run.

## How moin.run goes live

`cloud/deploy/update.sh` is moin.run's own script. If you run moin, you never need it: you update with `moin update <server>`, and a watcher of your own runs with `moin watcher run`.

### What GitHub does

GitHub only tests, builds, signs and publishes. A release carries the files of the site next to the binaries: `compose.yml`, `compose.tunnel.yml`, `litestream.yml`, `env.example`, `update.sh`, and `restore-check.sh` with its `restore-check.service` and `restore-check.timer`. `SHA256SUMS` lists each one, and the release key signs it.

GitHub never touches the server. Nothing goes live when a release comes out.

### What its owner types

One command, from the owner's laptop:

```bash
tailscale ssh root@<server> /opt/moin/update.sh v1.0.0-beta.43
```

Without a version, it takes the newest release. Step by step, `update.sh`:

1. Downloads the files of that release, with `SHA256SUMS` and its signature.
2. Checks the signature with the release keys written into the script. Then each file's checksum. One wrong byte, and it stops. Nothing changed.
3. Takes the image of the site by the digest `SHA256SUMS` names. So it runs exactly the image the release signed.
4. Keeps the files of the running version in `previous/`.
5. On a server without a database, brings it back from its bucket.
6. Checks the settings with the new version, while the old one keeps running.
7. Starts the new version, and waits until it runs healthy.
8. Asks the site at `/healthz` if it answers.
9. Sets up the daily [restore check](#the-daily-restore-check) of the database.

### Why nothing outside holds a key to the server

No outside service holds a key to the server. GitHub has no SSH key, no Tailscale key, and none of the settings. It has no key to the bucket of the database either, not even one that only reads.

A stolen GitHub token can't change moin.run. At most it could publish a release. And the server only starts a release the release key signed, and only when its owner types the command.

### When a rollout fails

If a step before 4 fails, nothing changed. The old version keeps running.

If a step from 5 to 8 fails, `update.sh` puts the files of `previous/` back. It starts the previous version again. It says so, clearly, and ends with an error. The new version is not live.

Step 9 comes after the site is live. If it fails, the new version stays live, and `update.sh` ends with an error.

### A setting changes

The settings are one plain file on the server: `/opt/moin/.env`. No service fills it. `env.example` in each release names every setting, with one line on what it is.

1. Edit `/opt/moin/.env` on the server.
2. Run `update.sh` again.

The preflight of step 6 stops a missing or wrong setting. Then the running site stays.

### The first install

A fresh server needs `update.sh` once, checked the same way. As root on the server:

```bash
mkdir -p /opt/moin && cd /opt/moin
version=v1.0.0-beta.43
url=https://github.com/axadrn/moin/releases/download/$version
curl -fsSLO "$url/update.sh"
curl -fsSLO "$url/SHA256SUMS"
curl -fsSLO "$url/SHA256SUMS.sshsig"
cat > allowed_signers << 'KEYS'
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHZMF3btxHJfEbOLX18SK74qTn0WuUetbX1hHSiEsNyw
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICtglRxa7QWCtSE+7Pvtv0fy2TcTuvoxj3OvBGYlAyoU
KEYS
ssh-keygen -Y verify -f allowed_signers -I moin-release -n moin-release -s SHA256SUMS.sshsig < SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS
rm SHA256SUMS SHA256SUMS.sshsig allowed_signers
chmod 755 update.sh
```

`ssh-keygen` must say `Good "moin-release" signature`, and `sha256sum` `update.sh: OK`. The keys are the same as in `update.sh` and in `internal/build/release.go`.

Then write the settings into `/opt/moin/.env`, with `chmod 600`. Then `./update.sh $version`.

## moin.run's database

Litestream backs up the database. It runs on its own, next to the site. moin plays no part in it.

- Every change goes to its own bucket within seconds.
- A full snapshot goes there once a day.
- A restore can go back seven days.

A fresh server has no database. Before the site starts, `update.sh` asks Litestream to bring it back from the bucket. With a database there, it does nothing.

### The daily restore check

A backup only counts if it comes back. So every day, the server checks its own. moin does the same for your apps.

`restore-check.sh` does it, every morning. A systemd timer starts it. `update.sh` sets the timer up, so it needs no step by hand.

1. Litestream brings the newest copy back from the bucket, into a spare file. Same image, same settings, same bucket.
2. SQLite checks the whole file.
3. The file must have workspaces.
4. The spare file is deleted.

If a step fails, the owner gets one mail, at the address the site sends from. It goes through Cloudflare Email Sending, with the settings the site already has. No new setting.

On Mondays, a check that passed sends one short mail too: all is well, with the last seven results from `restore-check.log`. So silence never hides a broken check. No Monday mail means something is wrong.

The copies in the bucket are not encrypted. So only the server holds a key to the bucket. GitHub holds none, not even one that only reads.

To run the check by hand, from the owner's laptop:

```bash
tailscale ssh root@<server> /opt/moin/restore-check.sh
```

It says what it found. The daily runs are in `journalctl -u restore-check`.

## Updates

Nothing updates by itself. Not the CLI, not a server, not a watcher.

- `moin update` updates the CLI on your laptop, from the GitHub release, after it checked the signature.
- `moin update my-server` puts that same version on the server, over SSH. The server downloads it, checks its signature, and restarts the daemon. Your apps keep running.
- Once a day the CLI says when a new version is out.

What a release needs from you, if anything, is in its notes, under Upgrade. [Updates](/docs/security#updates)

## Your version

```bash
moin version
```

---
title: "How moin ships"
description: "From a change to your server. Pull requests. Signed releases. Updates you run yourself. How moin.run goes live."
group: "Docs"
order: 14
hidden: true
---

This page is the one place that says how a change gets from the code to your server. When that changes, this page changes in the same pull request.

```text
site/ push to main ──▶ .github/workflows/site.yml    ──▶ ghcr.io/axadrn/moin-site:latest
v* tag release     ──▶ .github/workflows/release.yml ──▶ signed binaries + ghcr.io/axadrn/moin (cloud API)
                                                     ──▶ moin update, when you run it
                                                     ──▶ cloud/deploy/update.sh, when its owner runs it
```

## A change

One branch, one small thing. Everyone, maintainers too:

1. A pull request. Nobody pushes to `main`.
2. The `Test` workflow turns green. Its database backup tests against real Docker databases run on a pull request only when it changes backup code, and always before every release.
3. A maintainer reviews it.
4. A squash merge: one commit on `main`.

A pull request:

- The title and commits follow Conventional Commits: `feat:`, `fix:`, `docs:`, `chore:`, `refactor:`, `test:`, with an optional scope like `feat(cli):`. A short first line. Then a sentence or two of why when it helps.
- The description is plain text: `-` lists and backticks. No bold, headings or tables. It becomes the commit on `main`.
- No AI attribution: no `Co-Authored-By` for a tool, no "Generated with" line.
- It closes an issue with `Fixes #N` once in the description. Commits on the branch may mention `#N` without "Fixes".

Merging ships nothing. The change only lands on `main`. External pull requests need a yes in an issue first (typos and broken links are fine without one), and a merged one earns a [year of moin cloud free](https://github.com/axadrn/moin/discussions/178). [Contributing](https://github.com/axadrn/moin/blob/main/CONTRIBUTING.md)

## How we test

We test what protects users: backups and restores against real databases, secrets, security, and docs that match the code. A fixed bug gets one test or lint so it stays fixed.

- Locally: `go build ./... && go vet ./... && go test` on the packages you changed.
- On a pull request: the `Test` workflow (`.github/workflows/test.yml`) runs `verify` with the race detector every time, and runs `databases` (real backups and restores against Docker databases) when the pull request changes backup code.
- Before every release, from your laptop against throwaway Hetzner servers (never inside GitHub Actions):
  - `go-task e2e` (`scripts/e2e/run.sh`, `E2E_STARTERS=0`): CLI, `moin web`, and TUI end-to-end on two throwaway servers, about 11 minutes.
  - `go-task e2e:cloud` (`scripts/e2e/cloud.sh`): the full `moin cloud` user flow (Device Flow, 1-minute uptime checks, cloud-only encrypted backup and restore, outage and recovery, billing, web UI and TUI) on two throwaway servers, about 12 minutes.
  - `go-task e2e:starters` (`scripts/e2e/starters.sh`): every starter guide as written, about 25 minutes.
- A change to the layout every page of the site uses: check it in Chromium and WebKit, at phone and desktop width.

Whole environments run on throwaway servers (`scripts/test-servers.sh`), never on your own machine. Remove what you start.

## What ships what

Three workflows, each with one job:

- `Test` (`.github/workflows/test.yml`): checks every pull request and runs in full before every release.
- `Publish Site` (`.github/workflows/site.yml`): builds `ghcr.io/axadrn/moin-site:latest` (`moin.run`) on pushes to `main` touching `site/`, `catalog/`, or `internal/ui/components/`.
- `Release` (`.github/workflows/release.yml`): runs on a `v*` tag to test, build, wait for approval, sign, and publish binaries and `ghcr.io/axadrn/moin` (`cloud.moin.run`).

| What changed | What ships it | Who gets it |
| --- | --- | --- |
| Only the repository: `AGENTS.md`, tests, workflows | nothing, the merge is enough | nobody |
| The site: `site/`, `catalog/`, `internal/ui/components/` | `Publish Site` (`.github/workflows/site.yml`) on push to `main` | `ghcr.io/axadrn/moin-site:latest` (`moin.run`) |
| `moin` CLI/daemon or `cloud/` API | a signed `v*` tag via `Release` (`.github/workflows/release.yml`) | everyone who runs `moin update` + `cloud.moin.run` |

A release has a version, like `v1.0.0-beta.38`, and its notes in the [changelog](/changelog). The tag `v…` starts the signed release workflow. The public site (`site/`) ships continuously on pushes to `main`.

## A release

Small releases: one finished thing is one tag. `main` is always releasable; unfinished work stays on a branch.

1. `scripts/e2e/run.sh` (and `scripts/e2e/cloud.sh` when `cloud/` changed) passes. The notes go into the changelog, then the tag.
2. The `Release` workflow runs `Test` in full, then builds the `moin` binaries and the image of the `cloud/` API (`ghcr.io/axadrn/moin`).
3. It waits until a maintainer approves the run in GitHub.
4. `SHA256SUMS` lists the binaries and the `cloud/` API image, by its digest. The image holds the deploy files in `/deploy`.
5. It signs `SHA256SUMS` with `RELEASE_SIGNING_KEY`, a secret of the GitHub environment `release`, twice: `SHA256SUMS.sig` for `moin update`, `SHA256SUMS.sshsig` for `ssh-keygen` in `cli.sh` and `update.sh`. Only a `v*` tag reaches the key, and only after that approval.
6. It makes the GitHub release as a draft, adds every file, and only then publishes it.

So nobody sees a new version before its signed release is complete.

The `cloud/` API image is first pushed as `candidate-<commit>`. It gets its version, `stable` and `latest` only once the signed release is complete. So nothing pulls a build nobody approved.

Run by hand on `main` (Actions, Release, Run workflow), the workflow only tests and builds the image `main-<commit>`. Nothing runs it. On another branch it does nothing.

Each job gets only the rights it needs. The job that holds the signing key runs no action but checkout.

### The release notes

- The notes are the GitHub release and the newest section of `site/content/changelog.md`: `## v…`, the date like `November 3, 2026`, then the notes. `/changelog` shows them. A test checks the format.
- First line: `**In short:**` and one sentence. What is new and why to update.
- Sections in this order, empty ones left out: `### New` (what you can do now), `### Changed` (what behaves differently, everything that could surprise), `### Fixed` (what was broken and works now), `### Removed` (what is gone, and what to use instead), `### Upgrade` (always there: the exact command; one line, or a short numbered list when it needs several steps).
- A big turning point may add a short `### Why` under the first line.
- One bullet per thing: `- **Name**: one sentence of what the user gets.` Commands in backticks. A bullet that has an issue ends with `(#N)`. No issue is made just for a note.
- Plain words a developer who has never seen moin's internals knows. What the user sees. Never internals, backstory or commit hashes.

## Where moin cloud (`cloud.moin.run`) and moin.run run

The public site (`site/`) builds automatically on push to `main` via `.github/workflows/site.yml` (`ghcr.io/axadrn/moin-site:latest`).

The headless `moin cloud` API (`cloud/`, `cloud.moin.run`) is one Go app with one SQLite database. Docker Compose starts it. `update.sh` runs Compose, not moin, so it never needs moin to come back.

Its traffic comes in through a Cloudflare Tunnel. No port is open.

No moin runs on it. The provider's firewall keeps every port shut. It lets in only Tailscale, UDP port 41641, and ping. The owner reaches the server with `tailscale ssh`.

## How moin.run goes live

`cloud/deploy/update.sh` is moin.run's own script. If you run moin, you never need it: you update with `moin update`.

### What GitHub does

GitHub only tests, builds, signs and publishes. A release carries only what people who run moin need: the binaries and `SHA256SUMS`, signed.

The deploy files of the `cloud/` API live inside its image, in `/deploy`: `compose.yml`, `compose.tunnel.yml`, `litestream.yml`, `env.example`, `update.sh`, and `restore-check.sh` with its `restore-check.service` and `restore-check.timer`. `SHA256SUMS` names that image by its digest. So the release key signs these files too.

To build the image by hand, from the root of the repo: `docker build --build-arg VERSION=v0.1.0 .` It cross-compiles, so the arm64 image builds at full speed, not emulated.

GitHub never touches the server. Nothing goes live when a release comes out.

### What its owner types

One command, from the owner's computer:

```bash
tailscale ssh root@<server> /opt/moin/update.sh v1.0.0-beta.43
```

Without a version, it takes the newest release. Step by step, `update.sh`:

1. Downloads `SHA256SUMS` of that release, with its signature.
2. Checks the signature with the release keys written into the script. One wrong byte, and it stops. Nothing changed.
3. Pulls the image of the site by the digest `SHA256SUMS` names. Takes the files of the site out of its `/deploy`. So it runs exactly what the release signed.
4. Keeps the files of the running version in `previous/`.
5. On a server without a database, brings it back from its bucket.
6. Checks the env vars with the new version, while the old one keeps running.
7. Starts the new version, and waits until it runs healthy.
8. Asks the site at `/healthz` if it answers.
9. Sets up the daily [restore check](#the-daily-restore-check) of the database.

### Why nothing outside holds a key to the server

No outside service holds a key to the server. GitHub has no SSH key, no Tailscale key, and none of the env vars. It has no key to the bucket of the database either, not even one that only reads.

A stolen GitHub token can't change moin.run. At most it could publish a release. And the server only starts a release the release key signed, and only when its owner types the command.

### When a rollout fails

If a step before 4 fails, nothing changed. The old version keeps running.

If a step from 5 to 8 fails, `update.sh` puts the files of `previous/` back. It starts the previous version again. It says so, clearly, and ends with an error. The new version is not live.

Step 9 comes after the site is live. If it fails, the new version stays live, and `update.sh` ends with an error.

### Go back to an older version

Give `update.sh` the older version. It rolls it out the same way.

### Change the .env

The env vars live in one plain file on the server: `/opt/moin/.env`. No service fills it. `/opt/moin/env.example` names every env var, with no values. [The env vars](#the-env-vars) says what each one is. Each update puts the one of its version there.

1. Edit `/opt/moin/.env` on the server.
2. Run `update.sh` again.

The preflight of step 6 stops a missing or wrong env var. Then the running site stays.

### The env vars

| Env var | What it is |
| --- | --- |
| `DOMAIN` | The site's address, without `https://`. `compose.yml` makes `APP_URL` of it. |
| `COMPOSE_FILE` | `compose.yml:compose.tunnel.yml`, to run the site behind the tunnel. |
| `TUNNEL_TOKEN` | The Cloudflare Tunnel's token, for `cloudflared` in `compose.tunnel.yml`. |
| `EMAIL_FROM` | The sender of every mail. `restore-check.sh` mails its owner here too. |
| `CLOUDFLARE_ACCOUNT_ID` | The Cloudflare account that sends the mail. |
| `CLOUDFLARE_API_TOKEN` | A Cloudflare API token that may send mail. |
| `GITHUB_APP_CLIENT_ID` | The client ID of the GitHub App for sign-in. |
| `GITHUB_APP_CLIENT_SECRET` | Its client secret. |
| `STRIPE_SECRET_KEY` | Stripe's secret API key. |
| `STRIPE_WEBHOOK_SECRET` | The signing secret of Stripe's webhook to the site. |
| `STRIPE_PRODUCT_ID_PRO` | The product of the paid plan. |
| `STRIPE_PRICE_ID_PRO_MONTHLY` | Its monthly price. |
| `STRIPE_PRICE_ID_PRO_YEARLY` | Its yearly price. |
| `BACKUPS_ENDPOINT` | The S3 address of the bucket for the backups servers send to moin cloud. |
| `BACKUPS_BUCKET` | Its name. |
| `BACKUPS_ACCESS_KEY` | A key that may write to it. |
| `BACKUPS_SECRET_KEY` | The secret of that key. |
| `LITESTREAM_ENDPOINT` | The S3 address of the bucket of moin.run's own database. |
| `LITESTREAM_BUCKET` | Its name. |
| `LITESTREAM_ACCESS_KEY_ID` | A key that may read and write only this bucket. |
| `LITESTREAM_SECRET_ACCESS_KEY` | The secret of that key. |
| `UMAMI_WEBSITE_ID` | The website's ID in Umami, the page counter. Optional: off without both Umami vars. |
| `UMAMI_HOST` | The Umami server, such as `umami.example.com`. |

### The first install

A fresh server needs `update.sh` once, out of the image the release signed. As root on the server, with Docker installed. First check the signature:

```bash
mkdir -p /opt/moin && cd /opt/moin
version=v1.0.0-beta.47
url=https://github.com/axadrn/moin/releases/download/$version
curl -fsSLO "$url/SHA256SUMS"
curl -fsSLO "$url/SHA256SUMS.sshsig"
cat > allowed_signers << 'KEYS'
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHZMF3btxHJfEbOLX18SK74qTn0WuUetbX1hHSiEsNyw
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICtglRxa7QWCtSE+7Pvtv0fy2TcTuvoxj3OvBGYlAyoU
KEYS
ssh-keygen -Y verify -f allowed_signers -I moin-release -n moin-release -s SHA256SUMS.sshsig < SHA256SUMS
```

`ssh-keygen` must say `Good "moin-release" signature`. Else stop. The keys are the same as in `update.sh` and in `internal/build/release.go`.

Then take `update.sh` and `env.example` out of the image `SHA256SUMS` names:

```bash
image=ghcr.io/axadrn/moin@sha256:$(awk -v image="ghcr.io/axadrn/moin:$version" '$2 == image { print $1 }' SHA256SUMS)
docker pull "$image"
container=$(docker create "$image")
docker cp "$container:/deploy/update.sh" .
docker cp "$container:/deploy/env.example" .
docker rm "$container"
rm SHA256SUMS SHA256SUMS.sshsig allowed_signers
```

Then write the env vars into `/opt/moin/.env`, with `chmod 600`. `env.example` names them. Then `./update.sh $version`.

## moin.run's database

Litestream backs up the database. It runs on its own, next to the site. moin plays no part in it.

- Every change goes to its own bucket within seconds.
- A full snapshot goes there once a day.
- A restore can go back seven days.

Every update starts Litestream again, so it reads the `litestream.yml` of the new release.

A fresh server has no database. Before the site starts, `update.sh` asks Litestream to bring it back from the bucket. With a database there, it does nothing.

### The daily restore check

A backup only counts if it comes back. So every day, the server checks its own. moin does the same for your apps.

`restore-check.sh` does it, every morning. A systemd timer starts it. `update.sh` sets the timer up, so it needs no step by hand.

1. Litestream brings the newest backup back from the bucket, into a spare file. Same image, same env vars, same bucket.
2. SQLite checks the whole file.
3. The file must have workspaces.
4. The spare file is deleted.

Every check mails its result to the owner, at the address the site sends from: `moin.run backup check: OK` or `moin.run backup check: FAILED`, with a few plain lines. One mail a day. A day without one means something is broken.

The mail goes through Cloudflare Email Sending, with the env vars the site already has. No new env var.

The backups in the bucket are not encrypted. So only the server holds a key to the bucket. GitHub holds none, not even one that only reads.

To run the check by hand, from the owner's computer:

```bash
tailscale ssh root@<server> /opt/moin/restore-check.sh
```

It says what it found. The daily runs are in `journalctl -u restore-check`.

## The share image and the brand files

Both are made by hand and checked in. Make them again from the root of the repo, with Playwright's Chromium (`npx playwright install chromium`).

The share image, `site/assets/img/og.png`, is 1200 x 630. It is a screenshot of `scripts/og/og.html`. That page copies the mark, the wordmark and the harbor of the home page (`homeHarbor`). So change it when they change:

```bash
npx playwright screenshot --viewport-size=1200,630 --color-scheme=light \
  "file://$PWD/scripts/og/og.html" site/assets/img/og.png
```

The files of `/brand` live in `site/assets/brand`: the mark, the wordmark and the lockup, black and white, SVG and PNG. `scripts/brand/build.cjs` makes them from `site/assets/img/mark.svg` and `logo.svg`. Run it when one of those changes. A test fails until you do:

```bash
npm install --no-save --prefix "$HOME/.cache/brand" playwright
NODE_PATH="$HOME/.cache/brand/node_modules" node scripts/brand/build.cjs
```

## Updates

Nothing updates by itself. Not the CLI, not a server.

- `moin update` updates the CLI on your computer, from the GitHub release, after it checked the signature.
- Then it puts that same version on every server. The CLI downloads it, checks its signature, and sends it over SSH. The server checks its hash before it swaps the file, then restarts the daemon. Your apps keep running.
- `moin server update --server my-server` updates only that one server.
- Once an hour at most the CLI asks GitHub, and says when a new version is out. A server that runs an older one is marked outdated.

What a release needs from you, if anything, is in its notes, under Upgrade. [Updates](/docs/security#updates)

## Your version

```bash
moin version
```

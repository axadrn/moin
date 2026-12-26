---
title: "How moin ships"
description: "From a change to your server. Pull requests. Signed releases. Updates you run yourself. How moin.run and cloud.moin.run go live."
group: "Docs"
order: 14
hidden: true
---

This page describes how every change gets from code to your server. Update it in the same PR when anything changes.

```text
┌───────────────────┐   ┌──────────────┐   ┌───────────────┐
│ site/ push main   │──▶│ site.yml     │──▶│ moin-site     │
└───────────────────┘   └──────────────┘   │ (moin.run)    │
                                           └───────────────┘
┌───────────────────┐   ┌──────────────┐   ┌───────────────┐
│ v* tag release    │──▶│ release.yml  │──▶│ signed binary │
└───────────────────┘   └──────┬───────┘   │ (moin update) │
                               │           └───────────────┘
                               │           ┌───────────────┐
                               └──────────▶│ cloud image   │
                                           │ (update.sh)   │
                                           └───────────────┘
```

## Pull requests

One branch, one small change, squash-merged to `main` after `Test` is green and a maintainer reviews it (nobody pushes directly to `main`):

- **Title & commits:** Conventional Commits (`feat:`, `fix:`, `docs:`, `chore:`, `refactor:`, `test:`, optional scope).
- **Description:** plain text (`-` lists and backticks, no bold/headings/tables), no AI attribution (`Co-Authored-By`, "Generated with"), and `Fixes #N` once when closing an issue.
- **External PRs:** open an issue first (typos and broken links don't need one); a merged PR earns a [year of moin cloud free](https://github.com/axadrn/moin/discussions/178). See [CONTRIBUTING.md](https://github.com/axadrn/moin/blob/main/CONTRIBUTING.md).

## Testing

We test what protects users: real DB backups/restores, secrets, security, and docs matching code.

- **Local:** `go build ./... && go vet ./... && go test` on changed packages.
- **CI (`test.yml`):** `verify` with `-race` on every PR; `databases` against real Docker DBs when backup code changes and before every release.
- **Pre-release E2E (from your laptop against throwaway Hetzner servers via `scripts/test-servers.sh`, never in CI; remove what you start):** `go-task e2e` (~11 min), `go-task e2e:cloud` (~12 min), `go-task e2e:starters` (~25 min). Check site layout changes in Chromium and WebKit at phone and desktop widths.

## Workflows

| What changed | Workflow | Ships to |
| --- | --- | --- |
| Repo only (`AGENTS.md`, tests, workflows) | `Test` (`test.yml`) | Nobody |
| Site (`site/`, `catalog/`, `internal/ui/components/`) | `Publish Site` (`site.yml`) on push to `main` | `ghcr.io/axadrn/moin-site:latest` (`moin.run`) |
| `moin` binary or `cloud/` API | `Release` (`release.yml`) on signed `v*` tag | `moin update` + `cloud.moin.run` |

## Releases

One finished change is one `v*` tag (`main` stays releasable):

1. Pre-release E2E passes, release notes go into `site/content/changelog.md`, then tag `v…`.
2. `Release` runs `Test` in full, builds `moin` binaries and the `cloud/` image (`candidate-<commit>`), and pauses for maintainer approval in GitHub's `release` environment.
3. After approval, signs `SHA256SUMS` (binaries + `cloud` image digest, including `/deploy`) with `RELEASE_SIGNING_KEY` into `SHA256SUMS.sig` (`moin update`) and `SHA256SUMS.sshsig` (`ssh-keygen`).
4. Publishes the draft GitHub release and promotes the `cloud/` image to version, `stable`, and `latest`.

### Release notes

Each release in `site/content/changelog.md` starts with `## v…`, the date (`November 3, 2026`), and `**In short:**` in one sentence, followed by non-empty sections in order: `### New`, `### Changed`, `### Fixed`, `### Removed`, `### Upgrade` (always present). Use `- **Name**: one plain sentence.` (ending with `(#N)` if tied to an issue). Never mention internals or commit hashes.

## Deploying cloud

`moin.run` is a stateless static site (`site/`) with no database or secrets. `cloud.moin.run` is one Go app + SQLite (`ghcr.io/axadrn/moin`) behind a Cloudflare Tunnel (routing both `cloud.moin.run` and `status.moin.run` to `http://cloud:8090`), with every port closed except Tailscale (`41641/udp`) and ping. GitHub holds zero keys to the cloud server.

Deploy or roll back `cloud.moin.run` from the owner's laptop:

```bash
tailscale ssh root@<server> /opt/moin/update.sh v1.0.0
```

`update.sh` verifies `SHA256SUMS.sshsig` against pinned release keys, pulls the digest-pinned image, extracts `/deploy` (keeping `previous/`), validates `/opt/moin/.env`, restores the latest DB backup on an empty server, starts healthy (`/healthz`), rolls back automatically on failure, and installs the daily restore check timer. To edit env vars, update `/opt/moin/.env` and rerun `update.sh`.

### Env vars

| Env var | What it is |
| --- | --- |
| `DOMAIN` | `cloud.moin.run` (no `https://`) |
| `COMPOSE_FILE` | `compose.yml:compose.tunnel.yml` |
| `TUNNEL_TOKEN` | Cloudflare Tunnel token (route `cloud.moin.run` + `status.moin.run` → `http://cloud:8090`) |
| `EMAIL_FROM`, `CLOUDFLARE_ACCOUNT_ID`, `CLOUDFLARE_API_TOKEN` | Sender address and Cloudflare Email Sending credentials |
| `GITHUB_APP_CLIENT_ID`, `GITHUB_APP_CLIENT_SECRET` | GitHub App OAuth credentials |
| `STRIPE_SECRET_KEY`, `STRIPE_WEBHOOK_SECRET`, `STRIPE_PRODUCT_ID_PRO`, `STRIPE_PRICE_ID_PRO_MONTHLY`, `STRIPE_PRICE_ID_PRO_YEARLY` | Stripe billing keys and product/price IDs |
| `BACKUPS_ENDPOINT`, `BACKUPS_BUCKET`, `BACKUPS_ACCESS_KEY`, `BACKUPS_SECRET_KEY` | S3 bucket for user cloud backups |
| `DB_BACKUP_ENDPOINT`, `DB_BACKUP_BUCKET`, `DB_BACKUP_ACCESS_KEY`, `DB_BACKUP_SECRET_KEY`, `DB_BACKUP_PUBLIC_KEY` | S3 bucket and post-quantum `age1pq1…` public key for `cloud.moin.run`'s own SQLite DB |

### First install

On a fresh cloud server as root with Docker installed, verify the signed release and extract `update.sh`:

```bash
mkdir -p /opt/moin && cd /opt/moin
version=v1.0.0
url=https://github.com/axadrn/moin/releases/download/$version
curl -fsSLO "$url/SHA256SUMS"
curl -fsSLO "$url/SHA256SUMS.sshsig"
cat > allowed_signers << 'KEYS'
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHZMF3btxHJfEbOLX18SK74qTn0WuUetbX1hHSiEsNyw
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICtglRxa7QWCtSE+7Pvtv0fy2TcTuvoxj3OvBGYlAyoU
KEYS
ssh-keygen -Y verify -f allowed_signers -I moin-release -n moin-release -s SHA256SUMS.sshsig < SHA256SUMS
```

Confirm `Good "moin-release" signature`, then extract and generate the backup key:

```bash
image=ghcr.io/axadrn/moin@sha256:$(awk -v image="ghcr.io/axadrn/moin:$version" '$2 == image { print $1 }' SHA256SUMS)
docker pull "$image"
container=$(docker create "$image")
docker cp "$container:/deploy/update.sh" .
docker cp "$container:/deploy/env.example" .
docker rm "$container"
chmod 755 update.sh
rm SHA256SUMS SHA256SUMS.sshsig allowed_signers
age-keygen -pq -o /opt/moin/db-backup.key && chmod 600 /opt/moin/db-backup.key
```

Save `/opt/moin/db-backup.key` in your password manager, put its `age1pq1…` public key and all env vars into `/opt/moin/.env` (`chmod 600`), route `cloud.moin.run` and `status.moin.run` to `http://cloud:8090`, and run `./update.sh $version`.

### Upgrading from beta.53

`v1.0.0` removed Litestream. To upgrade an existing `v1.0.0-beta.53` cloud server:

1. Generate `/opt/moin/db-backup.key` (`age-keygen -pq -o /opt/moin/db-backup.key && chmod 600 /opt/moin/db-backup.key`), save it in your password manager, and set all five `DB_BACKUP_*` vars in `/opt/moin/.env`. Keep your existing `LITESTREAM_*` vars in `/opt/moin/.env` until `v1.0.0` is verified healthy in case you need to roll back to `v1.0.0-beta.53`.
2. Verify `SHA256SUMS` and extract the new `update.sh` from [First install](#first-install) (skip the `age-keygen` line, since you already generated `/opt/moin/db-backup.key` in step 1).
3. Run `/opt/moin/update.sh v1.0.0`.
4. Once `v1.0.0` is verified healthy, remove `/opt/moin/litestream.yml` and the old `LITESTREAM_*` vars.
5. Route `status.moin.run` to `http://cloud:8090` in Cloudflare Tunnel.

## Cloud database

`cloud` backs up its own SQLite database every 5 minutes (`VACUUM INTO` → gzip → post-quantum `age` with `DB_BACKUP_PUBLIC_KEY` → `cloud-db/<timestamp>.sqlite.gz.age`, 14-day bucket lifecycle). `/opt/moin/db-backup.key` stays out of the running container and is mounted read-only only for restores and checks.

### Daily restore check

Every morning, systemd runs `restore-check.sh` (`./cloud restore-check`), which downloads and decrypts the newest `cloud-db/*.sqlite.gz.age`, runs `PRAGMA integrity_check`, verifies rows in `workspaces`, deletes the temp file, and emails `OK` or `FAILED` via Cloudflare Email Sending. Run by hand with `tailscale ssh root@<server> /opt/moin/restore-check.sh` (`journalctl -u restore-check`).

## Brand and updates

Regenerate checked-in brand assets when `mark.svg`, `logo.svg`, or `og.html` change (Playwright Chromium required):

```bash
npx playwright screenshot --viewport-size=1200,630 --color-scheme=light \
  "file://$PWD/scripts/og/og.html" site/assets/img/og.png
npm install --no-save --prefix "$HOME/.cache/brand" playwright
NODE_PATH="$HOME/.cache/brand/node_modules" node scripts/brand/build.cjs
```

Nothing updates automatically. Check your version with `moin version` and update with `moin update` or `moin server update --server my-server`. See [Updates](/docs/security#updates).

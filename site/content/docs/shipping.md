---
title: "How moin ships"
description: "Release engineering for moin: pull requests, CI and throwaway-VPS E2E testing, signed releases, and deploying moin.run and cloud.moin.run."
group: "Docs"
order: 15
hidden: true
---

This document tracks how changes move from a branch to production releases. Update it in the same PR whenever release tooling or workflows change.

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

One branch, one focused change, squash-merged to `main` after `Test` passes and a maintainer reviews it (no direct pushes to `main`):

- **Title & commits:** Conventional Commits (`feat:`, `fix:`, `docs:`, `chore:`, `refactor:`, `test:`, optional scope).
- **Description:** plain text (`-` lists and backticks, no bold/headings/tables), no AI attribution (`Co-Authored-By`, "Generated with"), and `Fixes #N` once when closing an issue.
- **External PRs:** open an issue first (typos and broken links do not need one); a merged PR earns a [year of moin cloud free](https://github.com/axadrn/moin/discussions/178). See [CONTRIBUTING.md](https://github.com/axadrn/moin/blob/main/CONTRIBUTING.md).

## Testing

Tests cover what protects user data: real database backups and restores, secrets handling, firewall/proxy security, and docs matching code.

- **Local:** `go build ./... && go vet ./... && go test` on modified packages.
- **CI (`test.yml`):** `verify` with `-race` on every PR; `databases` against real Docker database containers whenever backup code changes and before every release.
- **Pre-release E2E (from your computer against throwaway Hetzner VPS nodes via `scripts/test-servers.sh`, never in CI; delete every server you create):** `go-task e2e` (~20 min) and `go-task e2e:cloud` (~12 min). After a change in `catalog/`, also `go-task e2e:catalog`: it deploys every app and opens it. Verify `site/` layout changes in Chromium and WebKit at mobile and desktop viewports.

## Workflows

| What changed | Workflow | Ships to |
| --- | --- | --- |
| Repo only (`AGENTS.md`, tests, workflows) | `Test` (`test.yml`) | Nobody |
| Site (`site/`, `catalog/`, `internal/ui/components/`) | `Publish Site` (`site.yml`) on push to `main` | `ghcr.io/axadrn/moin-site:latest` (`moin.run`) |
| `moin` binary or `cloud/` API | `Release` (`release.yml`) on signed `v*` tag | `moin update` + `cloud.moin.run` |

## Releases

Each finished release is one signed `v*` tag (`main` stays releasable):

1. Pre-release E2E passes, release notes are added to `site/content/changelog.md`, then tag `v…`.
2. `Release` runs `Test` in full, builds `moin` binaries and the `cloud/` container image (`candidate-<commit>`), and pauses for maintainer approval in GitHub's `release` environment.
3. After approval, signs `SHA256SUMS` (binaries + `cloud` image digest, including `/deploy`) with `RELEASE_SIGNING_KEY` into `SHA256SUMS.sig` (`moin update`) and `SHA256SUMS.sshsig` (`ssh-keygen`).
4. Publishes the draft GitHub release and promotes the `cloud/` image to version, `stable`, and `latest`.

### Release notes

Each entry in `site/content/changelog.md` starts with `## v…`, the date (`December 28, 2026`), and `**In short:**` in one sentence, followed by non-empty sections in order: `### New`, `### Changed`, `### Fixed`, `### Removed`, `### Upgrade` (always present). Format items as `- **Name**: one plain sentence.` (ending with `(#N)` when tied to an issue). Omit internal implementation details and commit hashes.

## Deploying cloud

`moin.run` is a stateless static site (`site/`) with no database or secrets. `cloud.moin.run` is one Go binary + SQLite (`ghcr.io/axadrn/moin`) behind a Cloudflare Tunnel routing `cloud.moin.run` to `http://cloud:8090`, with every port closed except Tailscale (`41641/udp`) and ICMP ping. GitHub holds zero keys to the cloud server.

Deploy or roll back `cloud.moin.run` from the operator's computer:

```bash
tailscale ssh root@<server> /opt/moin/update.sh v2.0.0
```

`update.sh` verifies `SHA256SUMS.sshsig` against pinned release keys, pulls the digest-pinned image, extracts `/deploy` (keeping `previous/`), validates `/opt/moin/.env`, restores the latest DB backup on an empty server, waits for `/healthz`, rolls back automatically on failure, and installs the daily restore-check systemd timer. To update env vars, edit `/opt/moin/.env` and rerun `update.sh`.

### Env vars

| Env var | Purpose |
| --- | --- |
| `DOMAIN` | `cloud.moin.run` (no `https://`) |
| `COMPOSE_FILE` | `compose.yml:compose.tunnel.yml` |
| `TUNNEL_TOKEN` | Cloudflare Tunnel token (route `cloud.moin.run` → `http://cloud:8090`) |
| `EMAIL_FROM`, `CLOUDFLARE_ACCOUNT_ID`, `CLOUDFLARE_API_TOKEN` | Sender address and Cloudflare Email Sending credentials |
| `GITHUB_APP_CLIENT_ID`, `GITHUB_APP_CLIENT_SECRET` | GitHub App OAuth credentials |
| `STRIPE_SECRET_KEY`, `STRIPE_WEBHOOK_SECRET`, `STRIPE_PRODUCT_ID_PRO`, `STRIPE_PRICE_ID_PRO_MONTHLY`, `STRIPE_PRICE_ID_PRO_YEARLY` | Stripe billing keys and product/price IDs |
| `BACKUPS_ENDPOINT`, `BACKUPS_BUCKET`, `BACKUPS_ACCESS_KEY`, `BACKUPS_SECRET_KEY` | Locked Cloudflare R2 bucket for user off-site backups |
| `DB_BACKUP_ENDPOINT`, `DB_BACKUP_BUCKET`, `DB_BACKUP_ACCESS_KEY`, `DB_BACKUP_SECRET_KEY`, `DB_BACKUP_PUBLIC_KEY` | S3 bucket and post-quantum `age1pq1…` public key for `cloud.moin.run`'s own SQLite DB |

### First install

On a fresh Linux VPS as `root` with Docker installed, verify the signed release and extract `update.sh`:

```bash
mkdir -p /opt/moin && cd /opt/moin
version=v2.0.0
url=https://github.com/axadrn/moin/releases/download/$version
curl -fsSLO "$url/SHA256SUMS"
curl -fsSLO "$url/SHA256SUMS.sshsig"
cat > allowed_signers << 'KEYS'
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHZMF3btxHJfEbOLX18SK74qTn0WuUetbX1hHSiEsNyw
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICtglRxa7QWCtSE+7Pvtv0fy2TcTuvoxj3OvBGYlAyoU
KEYS
ssh-keygen -Y verify -f allowed_signers -I moin-release -n moin-release -s SHA256SUMS.sshsig < SHA256SUMS
```

Confirm `Good "moin-release" signature`, then extract deploy scripts and generate the post-quantum `age` backup key:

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

Store `/opt/moin/db-backup.key` in your password manager, place its `age1pq1…` public key and all env vars into `/opt/moin/.env` (`chmod 600`), route `cloud.moin.run` to `http://cloud:8090` in Cloudflare Tunnel, and run `./update.sh $version`.

## Cloud database

`cloud` backs up its own SQLite database every 5 minutes (`VACUUM INTO` → gzip → post-quantum `age` with `DB_BACKUP_PUBLIC_KEY` → `cloud-db/<timestamp>.sqlite.gz.age`, 14-day bucket lifecycle). `/opt/moin/db-backup.key` stays outside the running container and is mounted read-only only during restores and checks.

### Daily restore check

Every morning, systemd triggers `restore-check.sh` (`./cloud restore-check`), which downloads and decrypts the newest `cloud-db/*.sqlite.gz.age`, runs `PRAGMA integrity_check`, verifies rows in `workspaces`, deletes the temp file, and emails `OK` or `FAILED` via Cloudflare Email Sending. Run manually with `tailscale ssh root@<server> /opt/moin/restore-check.sh` (`journalctl -u restore-check`).

## Brand and updates

Regenerate checked-in brand assets whenever `mark.svg`, `logo.svg`, or `og.html` changes (requires Playwright Chromium):

```bash
npx playwright screenshot --viewport-size=1200,630 --color-scheme=light \
  "file://$PWD/scripts/og/og.html" site/assets/img/og.png
npm install --no-save --prefix "$HOME/.cache/brand" playwright
NODE_PATH="$HOME/.cache/brand/node_modules" node scripts/brand/build.cjs
```

Nothing updates automatically. Check versions with `moin version` and upgrade with `moin update` or `moin server update --server prod-1`. See [Updates](/docs/security#updates).

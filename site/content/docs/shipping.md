---
title: "How moin ships"
description: "Release engineering for moin: pull requests, CI and throwaway-VPS E2E testing, signed releases, and deploying moin.run."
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
└───────────────────┘   └──────────────┘   │ (moin update) │
                                           └───────────────┘
```

## Pull requests

One branch, one focused change, squash-merged to `main` after `Test` passes and a maintainer reviews it (no direct pushes to `main`):

- **Title & commits:** Conventional Commits (`feat:`, `fix:`, `docs:`, `chore:`, `refactor:`, `test:`, optional scope).
- **Description:** plain text (`-` lists and backticks, no bold/headings/tables), no AI attribution (`Co-Authored-By`, "Generated with"), and `Fixes #N` once when closing an issue.
- **External PRs:** open an issue first (typos and broken links do not need one). See [CONTRIBUTING.md](https://github.com/axadrn/moin/blob/main/CONTRIBUTING.md).

## Testing

Tests cover what protects user data: real database backups and restores, secrets handling, firewall/proxy security, and docs matching code.

- **Local:** `go build ./... && go vet ./... && go test` on modified packages.
- **CI (`test.yml`):** `verify` with `-race` on every PR; `databases` against real Docker database containers whenever backup code changes and before every release.
- **Pre-release E2E (from your computer against throwaway Hetzner VPS nodes via `scripts/test-servers.sh`, never in CI; delete every server you create):** `go-task e2e` (~20 min). After a change in `catalog/`, also `go-task e2e:catalog`: it deploys every app and opens it. Verify `site/` layout changes in Chromium and WebKit at mobile and desktop viewports.

## Workflows

| What changed | Workflow | Ships to |
| --- | --- | --- |
| Repo only (`AGENTS.md`, tests, workflows) | `Test` (`test.yml`) | Nobody |
| Site (`site/`, `catalog/`, `internal/ui/components/`) | `Publish Site` (`site.yml`) on push to `main` | `ghcr.io/axadrn/moin-site:latest` (`moin.run`) |
| `moin` binary | `Release` (`release.yml`) on signed `v*` tag | `moin update` |

## Releases

Each finished release is one signed `v*` tag (`main` stays releasable):

1. Pre-release E2E passes, release notes are added to `site/content/changelog.md`, then tag `v…`.
2. `Release` runs `Test` in full, builds `moin` binaries (`candidate-<commit>`), and pauses for maintainer approval in GitHub's `release` environment.
3. After approval, signs `SHA256SUMS` (binaries) with `RELEASE_SIGNING_KEY` into `SHA256SUMS.sig` (`moin update`) and `SHA256SUMS.sshsig` (`ssh-keygen`).
4. Publishes the draft GitHub release and promotes the binaries to version, `stable`, and `latest`.

### Release notes

Each entry in `site/content/changelog.md` starts with `## v…`, the date (`December 28, 2026`), and `**In short:**` in one sentence, followed by non-empty sections in order: `### New`, `### Changed`, `### Fixed`, `### Removed`, `### Upgrade` (always present). Format items as `- **Name**: one plain sentence.` (ending with `(#N)` when tied to an issue). Omit internal implementation details and commit hashes.

## Deploying the site

`moin.run` is a stateless static site (`site/`) with no database or secrets. `Publish Site` builds the image and deploys it on push to `main`.

Verify a release manually with `ssh-keygen`:

```bash
curl -fsSLO https://github.com/axadrn/moin/releases/download/v2.0.0/moin-linux-amd64
curl -fsSLO https://github.com/axadrn/moin/releases/download/v2.0.0/SHA256SUMS
curl -fsSLO https://github.com/axadrn/moin/releases/download/v2.0.0/SHA256SUMS.sshsig
cat > allowed_signers << 'KEYS'
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHZMF3btxHJfEbOLX18SK74qTn0WuUetbX1hHSiEsNyw
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICtglRxa7QWCtSE+7Pvtv0fy2TcTuvoxj3OvBGYlAyoU
KEYS
ssh-keygen -Y verify -f allowed_signers -I moin-release -n moin-release -s SHA256SUMS.sshsig < SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS
```

## Brand and updates

Regenerate checked-in brand assets whenever `mark.svg`, `logo.svg`, or `og.html` changes (requires Playwright Chromium):

```bash
npx playwright screenshot --viewport-size=1200,630 --color-scheme=light \
  "file://$PWD/scripts/og/og.html" site/assets/img/og.png
npm install --no-save --prefix "$HOME/.cache/brand" playwright
NODE_PATH="$HOME/.cache/brand/node_modules" node scripts/brand/build.cjs
```

Nothing updates automatically. Check versions with `moin version` and upgrade with `moin update` or `moin server update --server prod-1`. See [Updates](/docs/security#updates).

# AGENTS.md

moin: the `moin` binary (CLI, TUI, `moin web`, daemon) at the root, stateless `moin.run` in `site/`, and headless `moin cloud` API (`cloud.moin.run`) in `cloud/`. `site/content/docs` is the one source of truth.

## Priority

1. **Safety**: protect user data, secrets, and servers first.
2. **Simplicity**: delete complexity before adding abstractions.
3. **DX**: obvious, fast, calm tools for humans and agents.

## Architecture & Invariants

- **Two one-way roads:** Commands go from CLI to server over SSH; reports go from daemon to `moin cloud`. The daemon takes no commands; `moin cloud` never reaches a server (only exception: backup upload URL in `how-it-works.md`).
- **One file describes an app:** `moin.yml` says where and when it runs, and exactly one line says how: `from: railpack`, or `from:` with `dockerfile:`, `image:`, or `compose:`. Every line that applies must be there; a missing file or line stops the deploy and is named. Never guess, never fall back. The `dockerfile:` and `compose:` values run as the user wrote them. Volumes live in `moin.yml`, with `compose:` only in the compose file. No databases in `moin.yml`. Everything is committed, and only `moin init` writes it.
- **CLI is the interface:** No public web dashboard, API, or MCP server commands a server. `moin web` runs only on `127.0.0.1` and commands servers by spawning the CLI. CLI, TUI, and `moin web` do and show the same: every command lands in all three and in the docs in the same PR.
- **Strict layers (imports point down; `rules_test.go` enforces it):** `site/internal` (`config`, `routes`, `middleware`, `handler`, `service`, `model`, `ui`; stateless: no `db`, no auth, no Stripe); `cloud/internal` (`config`, `routes`, `middleware`, `handler`, `service`, `model`, `db`, `ui`; `handler` → `service` → `model` & `db`, `ui` → `model`); `internal/web` (`routes`, `middleware`, `handler`, `service`, `model`, `ui`).
- **One UI kit:** Every CLI question and result line comes from `internal/ui/terminal`. Pages come from `internal/ui/components` and `cloud/DESIGN.md`. Zero foreign UI libraries, not even icons.
- **Server safety:** A server changes only when its user runs a command; `moin update` does every step of a release, nothing by hand. Every write to an app's files holds that app's lock, one app's lock at a time. A partial update never clears a field the user did not name.
- **One version, strict wire contract:** CLI and servers run one version (no compat or migration code; release notes say how to upgrade). `moin cloud` reads reports from `oldestReport` on; breaking changes raise it; `server`, `version`, `every_seconds` never change and no field changes its type.
- **Repo hygiene:** Nothing private in the repo (no secrets, customer data, server names, or addresses). PRs, commits, release notes, and releases follow `site/content/docs/shipping.md`.

## Code, Language & Security

- **Native Go, zero comments:** Standard library first; add a dependency only when stdlib can't do the job well. Zero comments in Go code: names and clear functions explain it.
- **Grugbrain:** Flat control flow (aim for ≤2 levels of `if`/`for`, a 3rd only for a short filter in a loop, never 4, enforced by `TestFlatControlFlow`), early `return`/`continue`, push `if`s up and `for`s down. Each function does one clear job top-to-bottom; never chop straight-line code into tiny 1-caller wrappers. Boring plain names (no cryptic abbreviations). Zero single-implementation interfaces, frameworks, workarounds, or hybrid leftovers.
- **No timing guesses:** Never use fixed sleeps in code or tests. Wait for real readiness, channels, events, or state transitions, and stage atomic temp files outside watched directories before renaming in.
- **Single Source of Truth:** Shared URLs, formatters, validators, and state mappings live once (`internal/build`, `internal/human`, `internal/docsurl`, `protocol`, `internal/state`), never copy-pasted across CLI, TUI, `moin web`, `cloud`, or `site`.
- **Clear developer language:** Write short, direct, plain technical English for developers. Name real tools and primitives explicitly (`Linux VPS`, `SSH`, `Docker`, `Docker Compose`, `Railpack`, `Traefik`, `nftables`, `Tailscale`, `S3`, `PostgreSQL`, `SQLite`, `MySQL`, `MariaDB`, `MongoDB`, `ClickHouse`, `age`, `Let's Encrypt`). Say `computer` instead of `laptop`. One idea per sentence. Say what the user gets first, then the tool behind it. Docs explain a thing once and link to it. Claims about other tools need a source in `compare.go`. Zero marketing fluff and zero em dashes in docs or UI copy.
- **Security in every layer:** Zero open ports where possible; verified release digests (`SHA256SUMS.sshsig`); `os.OpenRoot` plus symlink-ancestor and companion-file checks on host FS; `url.URL`-escaped SQLite URIs (never raw `"file:" +`, never `query_only` with `VACUUM INTO`); allowlist read-only SQL per DB engine; refuse symlinks in mount paths; hold app lock on writes and restore recovery; mask IPv6 to `/64` in rate limits; no secrets in logs, history, CLI args, or disk; bounded loops, streams, and maps; explicit error, host, and redirect checks; run output always visible above wire prompts for one-time secrets.
- **Harness Engineering:** Test what protects users (backups and restores against real databases, secrets, security, docs matching code). Every fixed bug adds a test or a `rules_test.go` check so no agent can repeat it. Test positive space (what must work) and negative space (what must never happen). Flat, self-documenting test names (`Test<Feature><Behavior>`).

## Not Done Until

1. Grugbrain flat code, SSOT, zero comments, and clear developer wording.
2. CLI (`--json`/`--yes`), TUI, `moin web`, and docs (`cli.md` + `internal/cli/table.go`, feature doc, `how-it-works.md`, `what-moin-runs.md`, `skill.md`) synced in the same PR.
3. Security and negative-space check passed across every touched layer.
4. Clear flat tests added, plus real DB or throwaway-server E2E (`scripts/test-servers.sh`) when applicable.
5. Fresh adversarial and simplicity review pass completed.
6. `go tool templ generate && go-task fmt && go build ./... && go vet ./... && go test -count=1 -race . ./protocol/... ./internal/... ./cloud/... ./site/...` green.

End-to-end runs on throwaway servers (`scripts/test-servers.sh`), never locally or in CI. Remove what you start.

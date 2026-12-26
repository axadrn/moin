---
title: "Contributing"
nav: "Contributing"
description: "Set up a local moin dev environment with Go, Task, and a throwaway Ubuntu 24.04 server."
group: "Docs"
order: 15
---

Run `site/`, `cloud/`, and `moin` locally and test safely against a throwaway server. Supported on Linux, macOS, and Windows via WSL2. For PR rules, see [CONTRIBUTING.md](https://github.com/axadrn/moin/blob/main/CONTRIBUTING.md).

## Setup

Install Go (matching `go.mod`) and [Task](https://taskfile.dev) (`task` or `go-task`). For `dev:tui`, `dev:web`, and E2E tests (not needed for `site/` or `cloud/` alone), point `DEV_SERVER` at a throwaway Ubuntu 24.04 server (VPS, Multipass, or Incus) reachable over SSH as `root`:

```bash
export DEV_SERVER=root@203.0.113.10
```

Never point `DEV_SERVER` at a production server: `task dev:tui` and `task dev:web` overwrite `/usr/local/bin/moin` with your local `dev` build.

## Isolation

Every dev task stays inside `.dev/` (gitignored): `.dev/moin`, `.dev/config/` (`XDG_CONFIG_HOME`), and `.dev/cloud.db`, so `~/.config/moin` is never touched.

```bash
XDG_CONFIG_HOME="$PWD/.dev/config" ./.dev/moin server
task dev:reset
```

## Tasks

| Task | What it does |
| --- | --- |
| `task dev:site` | Runs `site/` with `templ` watch and live reload on `http://127.0.0.1:7331` |
| `task dev:cloud` | Runs `cloud/` on `http://127.0.0.1:8091` with `.dev/cloud.db` (bridges `DEV_SERVER` if set) |
| `task dev:server` | Builds `.dev/moin` and adds/updates `DEV_SERVER` as `dev` in `.dev/config/` |
| `task dev:tui` / `dev:web` | Runs `dev:server`, then launches the isolated TUI or `moin web` |
| `task dev:reset` | Removes `.dev/` |
| `task fmt` / `task test` | Formats `.go`/`.templ` files; runs `go build`, `go vet`, and `go test -count=1 -race` |

## Cloud dev

```bash
task dev:cloud
```

Listens on `http://127.0.0.1:8091` (`APP_ENV=development`); mail logs to stdout and Stripe stays off unless you export `STRIPE_SECRET_KEY`, `STRIPE_WEBHOOK_SECRET`, `STRIPE_PRODUCT_ID_PRO`, `STRIPE_PRICE_ID_PRO_MONTHLY`, and `STRIPE_PRICE_ID_PRO_YEARLY`. When `DEV_SERVER` is set, Task opens an SSH reverse tunnel (`127.0.0.1:8091`) so the throwaway server reaches your local cloud cleanly.

## E2E tests

Run against two throwaway Ubuntu 24.04 servers (or omit `SERVERS` with an `hcloud` `moin-test` context so `scripts/test-servers.sh` creates and deletes them):

```bash
SERVERS="203.0.113.10 203.0.113.11" task e2e
SERVERS="203.0.113.10 203.0.113.11" task e2e:cloud
SERVERS="203.0.113.10 203.0.113.11" task e2e:starters
```

Always remove any throwaway servers you start.

## Pull requests

Open an issue first (typos and broken links don't need one), follow `AGENTS.md`, run `task fmt` and `task test`, and see [How moin ships](/docs/shipping).

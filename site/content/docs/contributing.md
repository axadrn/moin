---
title: "Contributing"
nav: "Contributing"
description: "Set up a local moin dev environment with Go, Task, and a throwaway Ubuntu 24.04 server."
group: "Docs"
order: 15
---

This page covers how to run `site/`, `cloud/`, and the `moin` binary locally, how to test against a throwaway server safely, and how to run the test suites. For issue and pull request rules, see [CONTRIBUTING.md](https://github.com/axadrn/moin/blob/main/CONTRIBUTING.md).

## Platforms

Local development is supported on **Linux**, **macOS**, and **Windows via WSL2**. Native Windows is not supported.

## Quick start

You need:

- **Go** (matching the version in `go.mod`)
- **[Task](https://taskfile.dev)** (`task` on most systems, or `go-task` on some Linux distributions)
- **A throwaway Ubuntu 24.04 server** reachable over SSH as `root` (only needed for `dev:tui`, `dev:web`, and E2E tests; not needed if you only work on `site/` or `cloud/`)

Use any throwaway Ubuntu 24.04 machine you can reach over SSH:

- A cheap throwaway VPS from any provider
- A local VM with [Multipass](https://multipass.run): `multipass launch 24.04 --name moin-dev`
- A local VM with [Incus](https://linuxcontainers.org/incus/)

Export its SSH target as `DEV_SERVER`:

```bash
export DEV_SERVER=root@203.0.113.10
```

**Never point `DEV_SERVER` at a production server.** `task dev:tui` and `task dev:web` overwrite `/usr/local/bin/moin` on `DEV_SERVER` with your local `dev` build.

## How isolation works

Every dev task keeps its files inside `.dev/` (which is gitignored):

- `.dev/moin`: your locally compiled `moin` binary (version `dev`).
- `.dev/config/`: passed as `XDG_CONFIG_HOME` so your real `~/.config/moin` and production servers are never touched.
- `.dev/cloud.db`: the local SQLite database used by `task dev:cloud`.

When you run `task dev:tui` or `task dev:web`, `task dev:server` builds `.dev/moin`, adds `DEV_SERVER` as `dev` on the first run (`moin server add "$DEV_SERVER" --name dev --yes`), and pushes your rebuilt dev binary on later runs (`moin server update --server dev`).

To run individual CLI commands against your dev server with the same isolated config:

```bash
XDG_CONFIG_HOME="$PWD/.dev/config" ./.dev/moin server
```

To wipe `.dev/` and start clean:

```bash
task dev:reset
```

## Dev tasks

If your package manager installs Task as `go-task`, replace `task` with `go-task`.

| Task | What it does |
| --- | --- |
| `task dev:site` | Runs `site/` with `templ` watch and live reload on `http://127.0.0.1:7331`. |
| `task dev:cloud` | Runs `cloud/` locally on `http://127.0.0.1:8091` with `.dev/cloud.db`. Bridges `DEV_SERVER` automatically when set. |
| `task dev:server` | Builds `.dev/moin` and adds or updates `DEV_SERVER` as `dev` in `.dev/config/`. |
| `task dev:tui` | Runs `dev:server`, then launches the 5-tab TUI with isolated config. |
| `task dev:web` | Runs `dev:server`, then launches `moin web` on `127.0.0.1` with isolated config. |
| `task dev:reset` | Removes `.dev/` (binary, isolated config, local cloud database). |
| `task fmt` | Formats all `.go` and `.templ` files. |
| `task test` | Runs `go build ./...`, `go vet ./...`, and `go test -count=1 -race` across the repo. |

## Cloud development

Start the local `moin cloud` API:

```bash
task dev:cloud
```

It listens on `http://127.0.0.1:8091` with `APP_ENV=development` and stores its SQLite database in `.dev/cloud.db`. With no extra env vars set, mail logs to stdout and Stripe billing stays off.

To test Stripe billing locally, export Stripe test keys and IDs in your shell before running `task dev:cloud`:

```bash
export STRIPE_SECRET_KEY=sk_test_...
export STRIPE_WEBHOOK_SECRET=whsec_...
export STRIPE_PRODUCT_ID_PRO=prod_...
export STRIPE_PRICE_ID_PRO_MONTHLY=price_...
export STRIPE_PRICE_ID_PRO_YEARLY=price_...
task dev:cloud
```

If `DEV_SERVER` is set when you run `task dev:cloud`, Task also opens an SSH reverse port forward (`127.0.0.1:8091` on `DEV_SERVER` to `127.0.0.1:8091` on your laptop) and closes it cleanly on `Ctrl+C`. That lets your throwaway server send reports and requests to your local cloud without opening any port to the internet.

## End-to-end tests

Unit and package tests run locally with `task test`.

The end-to-end suites run against two throwaway Ubuntu 24.04 servers reachable over SSH as `root` with your SSH key. Pass your own two server IPs with `SERVERS`:

```bash
SERVERS="203.0.113.10 203.0.113.11" task e2e
SERVERS="203.0.113.10 203.0.113.11" task e2e:cloud
SERVERS="203.0.113.10 203.0.113.11" task e2e:starters
```

If you have the Hetzner CLI (`hcloud`) installed with a `moin-test` context (`hcloud context create moin-test`), you can omit `SERVERS` and `scripts/test-servers.sh` will book and delete two throwaway servers automatically:

```bash
task e2e
task e2e:cloud
task e2e:starters
```

Always remove any throwaway servers you created yourself once the run finishes.

## Pull requests

- Open an issue first and wait for a yes before writing a pull request (typos and broken links are fine without one).
- Follow `AGENTS.md`: standard library first, no comments in Go code, small focused changes.
- Run `task fmt` and `task test` before sending your pull request.
- Read [How moin ships](/docs/shipping) for commit format, workflows, and the release process.

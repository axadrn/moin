---
title: "CLI, TUI & Web UI"
nav: "CLI, TUI & Web UI"
description: "One binary on your computer with three synchronized interfaces over SSH: scriptable CLI (--json), 5-tab TUI, and local 127.0.0.1 web UI."
group: "Docs"
order: 9
---

One `moin` binary on your computer gives you three interfaces that do and show the same: a scriptable CLI, an interactive 5-tab TUI, and a local `127.0.0.1` web UI. All three execute the exact same commands over SSH and leave zero admin ports open on any Linux VPS.

```text
┌──────────────────────┐               ┌───────────────────┐
│ Your computer        │   ┌── SSH ───▶│ prod-1            │
│                      │   │           │ Hetzner           │
│ moin CLI (--json)    │   │           └───────────────────┘
│ moin TUI             ├───┤           ┌───────────────────┐
│ moin web (127.0.0.1) │   ├── SSH ───▶│ staging-1         │
│                      │   │           │ DigitalOcean      │
│ (one binary,         │   │           └───────────────────┘
│  any Linux VPS)      │   └── SSH ───▶│ eu-db             │
└──────────────────────┘               │ any 64-bit Linux  │
                                       └───────────────────┘
```

## CLI

Every command follows `moin <thing> <action>` with `--app` and `--server`. Only `moin init` and `moin app deploy` work with the folder you are in. Every reading command accepts `--json` for scripts and AI coding agents.

```bash
moin init
moin app deploy
moin backup --app shop --server prod-1 --json
```

See every command, flag, and exit code in the [CLI Reference](/docs/cli) and exact native commands in [What moin runs](/docs/what-moin-runs).

## TUI

Run `moin` with no arguments to open the 5-tab TUI (`Apps`, `Servers`, `Backups`, `Catalog`, `Cloud`), refreshed every 5 seconds over SSH. Press `ctrl+k` anywhere to search and run any command with inline prompts and masked secret inputs.

Start it in your project folder: **Set up an app here** and **Deploy** use the `moin.yml` files there, and **Settings** of an app shows what applies on the server.

See every keybinding in [The terminal UI](/docs/cli#the-terminal-ui).

## Local web UI

```bash
moin web
moin web --no-open
```

Starts the matching 5-tab browser UI bound strictly to `127.0.0.1` on a random port with a one-time URL token, `cmd+k`/`ctrl+k` command palette, live CLI command preview, health badges, and pending-change counts. **Set up app** and **Deploy** use the folder where you started it. Actions run by invoking your local `moin` CLI over SSH; press `Ctrl-C` and the local server disappears completely. See [The local web UI](/docs/security#the-local-web-ui).

## Live stats and history

Inspect live CPU, load average, memory, and disk usage per server and per container, or review the SSH audit log:

```bash
moin top --watch
moin top --app shop --server prod-1 --json
moin history --server prod-1
```

The same live metrics and audit trail appear in the **Top** and **History** views of every server in the TUI and `moin web`.

## Bar widget

On Omarchy Linux, monitor servers and apps from the top bar with one-click logs and TUI/web shortcuts:

```bash
omarchy plugin add https://github.com/axadrn/omarchy-moin --enable
```

See [github.com/axadrn/omarchy-moin](https://github.com/axadrn/omarchy-moin).

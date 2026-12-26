---
title: "CLI, TUI & Web UI"
nav: "CLI, TUI & Web UI"
description: "One binary on your laptop with three calm interfaces: CLI, 5-tab TUI, and local 127.0.0.1 web UI."
group: "Docs"
order: 2
---

One `moin` binary gives you three ways to run your servers from your laptop. All three run the same commands over SSH and leave zero admin ports open on your server.

```text
┌──────────────────────┐               ┌───────────────────┐
│ Your computer        │   ┌── SSH ───▶│ prod              │
│                      │   │           │ Hetzner           │
│ moin CLI             │   │           └───────────────────┘
│ moin TUI             ├───┤           ┌───────────────────┐
│ moin web (127.0.0.1) │   ├── SSH ───▶│ staging           │
│                      │   │           │ DigitalOcean      │
│ (one binary,         │   │           └───────────────────┘
│  any provider)       │   │           ┌───────────────────┐
└──────────────────────┘   └── SSH ───▶│ eu-db             │
                                       │ any Linux server  │
                                       └───────────────────┘
```

## CLI

Every command is `moin <thing> <action>` with `--app` and `--server`. Add `--json` on reading commands for scripts and AI agents.

```bash
moin app deploy --app my-app --server my-server
moin backup --app my-app --server my-server --json
```

See every command and flag in the [CLI Reference](/docs/cli).

## TUI

Run `moin` alone in a terminal for the 5-tab TUI (`Apps`, `Servers`, `Backups`, `Catalog`, `Cloud`), refreshed every 5 seconds. Press `ctrl+k` anywhere to search and run any command with inline prompts and secret inputs.

See every keybinding in [The terminal UI](/docs/cli#the-terminal-ui).

## Local web UI

```bash
moin web
moin web --no-open
```

Opens the matching 5-tab interface in your browser on `127.0.0.1` with a one-time URL token, `cmd+k`/`ctrl+k` command palette, live CLI preview, status indicators, and pending-change counts. Stop the command and it disappears. See [The local web UI](/docs/security#the-local-web-ui).

## Live stats and history

Watch live CPU, load, memory, and disk usage per server and per app, or see who changed what on any server:

```bash
moin top --watch
moin top --app my-app --server my-server --json
moin history --server my-server
```

The same live numbers and change history are built into the **Top** and **History** tabs of every server in the TUI and `moin web`.

## Bar widget

On Omarchy Linux, watch servers and apps from the top bar with one-click logs and TUI/web shortcuts:

```bash
omarchy plugin add https://github.com/axadrn/omarchy-moin --enable
```

See [github.com/axadrn/omarchy-moin](https://github.com/axadrn/omarchy-moin).

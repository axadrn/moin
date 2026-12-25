---
title: "CLI, TUI & Web UI"
nav: "CLI, TUI & Web UI"
description: "One binary on your laptop with three calm interfaces: CLI, 5-tab TUI, and local 127.0.0.1 web UI."
group: "Docs"
order: 2
---

One `moin` binary gives you three ways to run your servers from your laptop. All three run the exact same commands over SSH and leave zero admin ports open on your server.

## CLI

Every command follows the same shape: `moin <thing> <action>`, with `--app` and `--server` explicitly named. Add `--json` on reading commands for scripts and AI agents.

```bash
moin app deploy --app my-app --server my-server
moin backup --app my-app --server my-server --json
```

See every command and flag in the [CLI Reference](/docs/cli).

## TUI

Run `moin` alone in a terminal to open the live 5-tab terminal UI. It refreshes every five seconds and gives you keyboard access to every command.

The five tabs cover Apps, Servers, Backups, Catalog, and Cloud. Press `ctrl+k` anywhere to open the command palette and filter actions by name.

Every change shows its exact CLI command before running, streams output live, and turns prompts, pickers, and secret fields into calm inline dialogs. See [The terminal UI](/docs/cli#the-terminal-ui) for every keybinding.

## Local web UI

Run `moin web` to open the matching 5-tab interface in your browser on `127.0.0.1`. When you stop the command, the server disappears.

```bash
moin web
moin web --no-open
```

The web UI mirrors the TUI with Apps, Servers, Backups, Catalog, and Cloud tabs plus a `cmd+k` / `ctrl+k` command palette. Every action spawns the local `moin` CLI over the same question pipe, with a live CLI command preview and copy-only Type-to-Confirm dialogs for destructive actions.

Indicators show Tailscale, Cloudflare Tunnel, and moin cloud status at a glance. Backup views show whether copies live in your bucket, moin cloud, or both, and pending `env`, `domain`, and `password` changes are counted until you restart the app.

The listener binds strictly to `127.0.0.1` on a random port, exchanges a one-time URL token for an `HttpOnly` `SameSite=Strict` cookie, validates `Host` and `Origin`, and enforces a CSRF header on every POST. Read more in [The local web UI](/docs/security#the-local-web-ui).

## Omarchy bar widget

Running Omarchy Linux? Watch your servers and apps right from the top bar with live status, one-click logs, and shortcuts to the TUI and local web UI:

```bash
omarchy plugin add https://github.com/axadrn/omarchy-moin --enable
```

See configuration, languages, and updates in [github.com/axadrn/omarchy-moin](https://github.com/axadrn/omarchy-moin).

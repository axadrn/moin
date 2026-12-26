---
name: moin
description: Deploy, inspect, roll back, and back up apps on Linux servers with the moin CLI. Use when deploying a repository or catalog app, checking server/app status or logs, managing env vars, domains, backups, or moin cloud.
---

# moin CLI Skill

moin is one Go binary that commands servers strictly over SSH. No MCP server, no SaaS dashboard.

## Rules

1. Always read with `--json` for structured output without ANSI formatting.
2. Always pass `--app <app>` and `--server <server>` explicitly. Never rely on interactive pickers.
3. Set `CI=1` when running inside a TTY so missing flags fail fast with exact usage instead of prompting.
4. Never run paid, destructive, or disruptive commands (`server create`, `server secure`, `server rm`, `app rm`, `app stop`, `app rollback`, `app sql --write`, `domain rm`, `env rm`, `network rm`, `password rm`, `follow rm`, `preview rm`, `key rm`, `registry rm`, `alert rm`, `cloud disconnect`, `cloud status rm`, `cloud heartbeat rm`, `backup restore`, `backup set --new-key`, `daemon uninstall`, or `--force`) without asking the user first. When approved, pass `--yes` where supported.
5. Secret values (`env set`, `password set`, `backup set`, `registry add`) go through stdin or `--file <file|->` (never as command-line arguments). For bulk env updates, pipe `.env` content into `moin env set --file - --app <app> --server <server> --yes`.
6. `env`, `domain`, and `password` changes save without auto-restarting. Run `moin app restart --app <app> --server <server>` when ready to apply pending changes.
7. If a deploy fails, the previous version stays live. Read the exit code and `moin app logs --app <app> --server <server> --tail 100`, fix the cause, and deploy again.

## Core commands

- Overview: `moin --json`
- Apps & servers: `moin app --json`, `moin server --json`
- Create server (ask first): `moin server create --provider <provider> --name <name> --place <place> --size <size> --json`
- Live metrics & audit log: `moin top --json` (never with `--watch`), `moin history --limit 50 --json`
- Deploy from git repo: `moin app deploy --app <app> --server <server> --json`
- Deploy catalog app: `moin app deploy --app <app> --server <server> --catalog <slug> --json`
- Follow & previews: `moin follow --json`, `moin follow add --repo <url> --branch <branch> [--path <dir>] --app <app> --server <server>`, `moin preview --json`
- Logs & exec: `moin app logs --app <app> --server <server> --tail 100`, `moin app exec --app <app> --server <server> -- <cmd>`
- Rollback & restart: `moin app rollback --app <app> --server <server>`, `moin app restart --app <app> --server <server>`
- Env & domains: `moin env --app <app> --server <server> --json`, `moin domain --app <app> --server <server> --json`
- Backups: `moin backup --app <app> --server <server> --json`, `moin backup add --app <app> --server <server> --json`, `moin backup files on --app <app> --server <server>`
- Cloud status, pages, heartbeats & billing: `moin cloud --json`, `moin cloud status --json`, `moin cloud heartbeat --json`, `moin cloud billing --no-open --json`
- Full command schema: `moin help --json`

## Full docs

- Map of all Markdown docs: `https://moin.run/llms.txt`
- Any docs page as Markdown: append `.md` (e.g. `https://moin.run/docs/teams.md`, `https://moin.run/docs/cli.md`)

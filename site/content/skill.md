---
name: moin
description: Deploy, inspect, roll back, and back up apps on Linux servers with the moin CLI and moin.yml. Use when initializing moin.yml or a catalog app, deploying a repository, checking server/app status or logs, managing env vars, backups, or moin cloud.
---

# moin CLI Skill

moin is one Go binary that commands Linux servers strictly over SSH. No MCP server, no SaaS dashboard. Declarative app configuration lives in a committed `moin.yml` file in each repo.

## Rules

1. Always read with `--json` for structured output without ANSI formatting.
2. `moin app deploy` reads `app`, `server`, `domains`, `service_domains`, `backups`, `keep`, `files`, `networks`, `follow`, and `image` from committed `moin.yml` (pass `--file <path>` for another manifest or `--server <server>` to override). For all other app commands, pass `--app <app>` and `--server <server>` explicitly and never rely on interactive pickers.
3. Set `CI=1` when running inside a TTY so missing flags fail fast with exact usage instead of prompting.
4. Never run destructive or disruptive commands (`server secure`, `server rm`, `app rm`, `app stop`, `app rollback`, `env rm`, `password rm`, `key rm`, `registry rm`, `alert rm`, `cloud disconnect`, `backup restore`, `backup set --new-key`, `daemon uninstall`, or `--force`) without asking the user first. When approved, pass `--yes` where supported.
5. Secret values (`env set`, `password set`, `backup set`, `registry add`) go through stdin or `--file <file|->` (never as command-line arguments). For bulk env updates, pipe `.env` content into `moin env set --file - --app <app> --server <server> --yes`.
6. `env` and `password` changes save without auto-restarting; run `moin app restart --app <app> --server <server>` when ready to apply them. Declarative settings (`domains`, `service_domains`, `networks`, `follow`, `backups`, `keep`, `files`, `image`) are edited in `moin.yml`, committed to git, and applied with `moin app deploy`.
7. If a deploy fails, the previous version stays live. Read the exit code and `moin app logs --app <app> --server <server> --tail 100`, fix the cause, and deploy again.

## Core commands

- Overview: `moin --json`
- Initialize `moin.yml`: `moin init --app <app> --server <server> [--domain <d1,d2>] [--backups <hourly|15m|daily|off>] --yes --json`
- Scaffold a curated catalog app: `moin init --catalog <slug> --app <app> --server <server> [--domain <d1,d2>] --yes --json`
- Apps, servers & catalog: `moin app --json`, `moin server --json`, `moin catalog --json`
- Live metrics & audit log: `moin top --json` (never with `--watch`), `moin history --limit 50 --json`
- Deploy from git repo (requires committed `moin.yml` and `compose.yml`; with `follow.repo`, push the commit first): `moin app deploy --json` (optional `--file <path>`, `--image <image>`, `--no-backup`, `--server <server>`)
- Logs & exec (including DB clients like `psql` or `sqlite3`): `moin app logs --app <app> --server <server> --tail 100`, `moin app exec --app <app> --server <server> [--service <svc>] -- <cmd>`
- Rollback & restart: `moin app rollback --app <app> --server <server>`, `moin app restart --app <app> --server <server>`
- Env & read-only manifest state: `moin env --app <app> --server <server> --json`, `moin domain --app <app> --server <server> --json`, `moin network --server <server> --json`, `moin follow --app <app> --server <server> --json`
- Backups: `moin backup --app <app> --server <server> --json`, `moin backup add --app <app> --server <server> --json`
- Cloud & billing: `moin cloud --json`, `moin cloud billing --no-open --json`
- Full command schema: `moin help --json`

## Full docs

- Map of all Markdown docs: `https://moin.run/llms.txt`
- Exact Linux commands behind moin: `https://moin.run/docs/what-moin-runs.md`
- Any docs page as Markdown: append `.md` (e.g. `https://moin.run/docs/cli.md`, `https://moin.run/docs/config.md`, `https://moin.run/docs/teams.md`)

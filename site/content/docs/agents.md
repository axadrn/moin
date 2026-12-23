---
title: "moin for agents"
description: "Claude Code, Codex, and Cursor drive moin via the CLI. --json to read, --yes to confirm, clean exit codes, no MCP server."
group: "Run"
order: 7
---

AI coding agents use moin the exact same way you do: plain CLI commands.

## What an agent needs

- **`--json`**: every reading command outputs clean JSON. On write commands (`deploy`, `rollback`, `backup add`, `backup restore`), logs go to `stderr` and only JSON goes to `stdout`.
- **`--app` and `--server`**: always required—moin never guesses from the folder. Agents in a real TTY should set `CI=1` so moin fails fast with exact usage instead of opening a picker.
- **`--yes`**: required for destructive actions so confirmations stay visible in the agent's transcript.
- **Exit codes**: `0` on success, non-zero with a clear reason on failure (`moin app exec` passes through the container's exit code).

## Example session

```bash
moin app deploy --app my-app --server my-server --json
moin --json
moin app logs --app my-app --server my-server --json
moin app rollback --app my-app --server my-server --to v3 --json
```

If a deploy fails, the previous version stays live—the agent reads the exit code and logs, fixes the bug, and tries again.

## Snippet for AGENTS.md / CLAUDE.md

```markdown
Deploy with `moin app deploy --app my-app --server my-server --json`.
Check status with `moin --json`. Logs: `moin app logs --app my-app --server my-server --json`.
Rollback: `moin app rollback --app my-app --server my-server`.
Every command documents its flags with `--help` (`moin help --json`).
```

Agents can also read [/llms.txt](/llms.txt) for a complete map of the docs.

## Why no MCP server

The CLI is already the interface. An MCP server would be another process to run, authenticate, and secure—and nothing on your server listens for commands. An agent gets exactly what its SSH key allows. [Teams](/docs/teams)

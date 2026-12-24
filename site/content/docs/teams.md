---
title: "Teams & Agents"
nav: "Teams & Agents"
description: "Your team is the SSH keys on the server. AI agents drive the same CLI with --json, --yes, and clean exit codes."
group: "Docs"
order: 8
---

Your team is the SSH public keys in `/root/.ssh/authorized_keys`. There are no moin accounts and no roles.

## Manage keys

Anyone with a key logs in as root and can do everything on that server.

```bash
moin key
moin key add anna.pub --name anna --server my-server
moin key rm anna --server my-server
```

`moin key` lists every key across every server by name and fingerprint. `moin key add` requires a plain public key (`.pub`) and a unique [name](/docs/cli#names), written as the key comment.

`moin key rm` removes a key by name or fingerprint, asks first (`--yes` in scripts), and refuses to remove root's last plain key. Older keys without a comment show as `unknown`; remove them by fingerprint and re-add with `--name`.

## Someone leaves

Removing a key blocks future logins, not secrets someone already saw. Rotate in this order (`moin key rm` prints this checklist too):

1. Remove the key on every server with `moin key rm anna --server my-server`.
2. Rotate app secrets with `moin env set <NAME> --app <app> --server my-server`.
3. Rotate your bucket secret key with `moin backup set --bucket <name> --server my-server`.
4. Generate a new backup key with `moin backup set --new-key --server my-server`.
5. Rotate registry tokens with `moin registry add <registry> <user> --server my-server`.
6. Refresh the moin cloud token with `moin cloud connect --server my-server`.
7. Remove them from your Tailscale tailnet.
8. Sign their laptop out of moin cloud with `moin cloud logout`. See [Sessions](/docs/cloud#sessions).

## Ship without root

Give designers or contractors Git push access instead of SSH keys:

```bash
moin follow add --repo git@github.com:you/my-app.git --branch main --app my-app --server my-server
```

Protect `main` with pull request reviews. Every merge deploys within a minute, or you can follow a CI-pushed image with `--image ghcr.io/you/my-app:main`. See [Deploy from CI](/docs/deploy#deploy-from-ci).

## Why no roles

A deploy runs arbitrary code on the server. A "deploy-only" SSH role creates a false sense of safety, so moin keeps the line sharp: either you hold root SSH, or you push through protected Git branches.

## Agents

AI coding agents like Claude Code, Codex, Antigravity, OpenCode, and Cursor use moin straight through the CLI.

CLI plus `--json` plus `SKILL.md` beats an MCP server on every count: zero idle tool schemas bloating your prompt, zero extra server or auth surface to maintain, and it works anywhere a terminal exists.

Install the official skill in one line:

```bash
mkdir -p ~/.agents/skills/moin && curl -fsSL https://moin.run/skill.md -o ~/.agents/skills/moin/SKILL.md
```

Or point any agent directly at [https://moin.run/skill.md](/skill.md).

Every reading command accepts `--json`. On write commands (`deploy`, `rollback`, `backup add`, `backup restore`), logs go to `stderr` and only JSON goes to `stdout`.

Always pass `--app` and `--server`. Agents running in a real TTY should set `CI=1` so moin fails fast with exact usage instead of opening an interactive picker. Destructive actions require `--yes`, keeping confirmations visible in the transcript.

Exit codes are `0` on success and non-zero with a clear reason on failure (`moin app exec` passes through the container's exit code).

```bash
moin app deploy --app my-app --server my-server --json
moin --json
moin app logs --app my-app --server my-server --json
moin app rollback --app my-app --server my-server --to v3 --json
```

If a deploy fails, the previous version stays live so the agent can read the exit code and logs, fix the bug, and try again.

Put a short note in your project's `AGENTS.md` or `CLAUDE.md`:

```markdown
Deploy with `moin app deploy --app my-app --server my-server --json`.
Check status with `moin --json`. Logs: `moin app logs --app my-app --server my-server --json`.
Rollback: `moin app rollback --app my-app --server my-server`.
Every command documents its flags with `--help` (`moin help --json`).
```

Agents can also read [/llms.txt](/llms.txt) for a complete map of the docs. An agent gets exactly what its SSH key allows.

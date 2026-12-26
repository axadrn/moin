---
title: "Teams & Agents"
nav: "Teams & Agents"
description: "Your team is the SSH keys on the server. AI agents drive the same CLI with --json, --yes, and clean exit codes."
group: "Docs"
order: 8
---

Your team is `/root/.ssh/authorized_keys`. No moin accounts and no roles.

```text
┌───────────────────┐             ┌────────────────────────┐
│ Ada (own SSH key) ├──┐          │ Your server            │
└───────────────────┘  │          ├────────────────────────┤
┌───────────────────┐  ├─────────▶│ authorized_keys        │
│ Ben (own SSH key) ├──┤   SSH    │   no shared password   │
└───────────────────┘  │          │                        │
┌───────────────────┐  │          │ one app lock at a time │
│ Kai (own SSH key) ├──┘          │ logs who changed what  │
└───────────────────┘             └────────────────────────┘
```

## Keys

Anyone with a key logs in as root and can do everything on that server:

```bash
moin key
moin key add anna.pub --name anna --server my-server
moin key rm anna --server my-server
```

`moin key add` requires a plain public key (`.pub`) and a unique [name](/docs/cli#names). `moin key rm` removes by name or fingerprint (`--yes` in scripts) and refuses to remove root's last plain key.

## Audit log

Every SSH change is stamped with the SSH key name (and `moin` for `moin follow` deploys; `moin app exec` and automatic `moin preview` deploys aren't logged):

```bash
moin history --server my-server
moin history --app my-app --server my-server --limit 20
moin history --json
```

Also visible under **Servers → History** in the TUI and `moin web`, and backed up encrypted every hour when a bucket is set.

## Someone leaves

Removing a key blocks future logins, not secrets already seen. Rotate in order (`moin key rm` prints this checklist too):

1. `moin key rm anna --server my-server` (on every server; locks them out of servers right away)
2. `moin env set <NAME> --app <app> --server my-server` (app secrets)
3. `moin backup set --bucket <name> --server my-server` (bucket secret key)
4. `moin backup set --new-key --server my-server` (new backup key)
5. `moin registry add <registry> <user> --server my-server` (registry tokens)
6. `moin cloud connect --server my-server` (refresh server cloud token)
7. Remove them from your Tailscale tailnet.
8. If they signed in to moin cloud on a shared account, run `moin cloud logout` on their computer (needs access to that computer; sessions last one year, and servers keep reporting). Removing their SSH key already locks them out of servers right away. See [Sessions](/docs/cloud#sessions).

## Deploy via Git

A deploy runs arbitrary code on the server, so a "deploy-only" SSH role is false safety. Give contributors protected Git branch access instead of SSH keys:

```bash
moin follow add --repo git@github.com:you/my-app.git --branch main --app my-app --server my-server
```

Or follow a CI-pushed image tag with `--image ghcr.io/you/my-app:main`. See [Deploy from CI](/docs/deploy#deploy-from-ci).

## Agents

AI coding agents (Claude Code, Codex, Antigravity, OpenCode, Cursor) use the CLI directly with `--json`, `--yes`, and `CI=1` (no MCP server or extra auth surface needed).

Install the skill in one line (or point your agent at [/skill.md](/skill.md) and [/llms.txt](/llms.txt)):

```bash
mkdir -p ~/.agents/skills/moin && curl -fsSL https://moin.run/skill.md -o ~/.agents/skills/moin/SKILL.md
```

- **Structured output:** every read except `moin backup download` accepts `--json`; supported write commands send logs to `stderr` and JSON to `stdout` (see [Scripts](/docs/cli#scripts)).
- **Safe & explicit:** always pass `--app` and `--server`, set `CI=1` in real TTYs so moin fails fast instead of prompting, and pass `--yes` for destructive actions so confirmations appear in transcripts.
- **Clean recovery:** failed deploys leave the old version live so the agent can read logs and retry.

Add to your project's `AGENTS.md` or `CLAUDE.md`:

```markdown
Deploy with `moin app deploy --app my-app --server my-server --json`.
Check status with `moin --json`. Logs: `moin app logs --app my-app --server my-server --json`.
Rollback: `moin app rollback --app my-app --server my-server`.
Every command documents its flags with `--help` (`moin help --json`).
```

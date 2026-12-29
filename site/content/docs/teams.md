---
title: "Teams & Agents"
nav: "Teams & Agents"
description: "Team access via SSH authorized_keys and audit history. AI coding agents drive the same CLI with --json, --yes, CI=1, and declarative moin.yml."
group: "Docs"
order: 10
---

Your team is `/root/.ssh/authorized_keys`. No moin accounts, no proprietary user database, and no shared root passwords.

```text
┌───────────────────┐             ┌────────────────────────┐
│ Ada (own SSH key) ├──┐          │ Your Linux VPS         │
└───────────────────┘  │          ├────────────────────────┤
┌───────────────────┐  ├─────────▶│ authorized_keys        │
│ Ben (own SSH key) ├──┤   SSH    │   per-app file locks   │
└───────────────────┘  │          │   SSH key audit log    │
┌───────────────────┐  │          │                        │
│ Kai (own SSH key) ├──┘          │                        │
└───────────────────┘             └────────────────────────┘
```

## Keys

Anyone whose SSH public key is in `/root/.ssh/authorized_keys` logs in as `root` and can run every command on that server:

```bash
moin key --server prod-1
moin key add anna.pub --name anna --server prod-1
moin key rm anna --server prod-1
```

`moin key add` validates that the file is a plain public key (`.pub`) and assigns a unique [name](/docs/cli#names). `moin key rm` deletes by name or fingerprint (`--yes` in scripts) and refuses to delete root's last plain key.

## Audit log

Every SSH state-changing command is logged in `/var/lib/moin/state.db` stamped with the SSH key name (and `moin` for automatic `follow:` deploys; interactive `moin app exec` sessions are not logged):

```bash
moin history --server prod-1
moin history --app shop --server prod-1 --limit 20
moin history --json
```

The audit log is also shown under **Servers → History** in the TUI and `moin web`, and backed up encrypted every hour when an S3 bucket is configured.

## Someone leaves

Removing an SSH key blocks future logins immediately, but does not revoke secrets the person has already seen. Rotate credentials in order (`moin key rm` prints this checklist too):

1. `moin key rm anna --server prod-1` (on every server to revoke SSH immediately).
2. `moin env set <NAME> --app <app> --server prod-1` (rotate app secrets, then `moin app restart`).
3. `moin backup set --bucket <name> --server prod-1` (rotate S3 bucket secret key).
4. `moin backup set --new-key --server prod-1` (rotate post-quantum `age` backup key).
5. `moin registry add <registry> <user> --server prod-1` (rotate private registry tokens).
6. `moin cloud connect --server prod-1` (rotate server `moin cloud` token).
7. Remove them from your Tailscale tailnet.
8. If they signed in to `moin cloud` on a shared account, run `moin cloud logout` on their computer (sessions last one year; servers keep reporting). Removing their SSH key already locks them out of servers immediately. See [Sessions](/docs/cloud#sessions).

## Deploy via Git

Because deploying runs arbitrary container code on the server, a "deploy-only" SSH role is false security. Give contributors protected Git branch access instead of SSH keys by adding `follow:` to `moin.yml`, pushing the commit, and deploying once:

```yaml
app: shop
server: prod-1
follow:
  repo: git@github.com:you/shop.git
  branch: main
```

Or follow a CI-pushed container image tag (`follow: { image: ghcr.io/you/shop:main }`). See [Deploy from CI](/docs/deploy#deploy-from-ci).

## Agents

AI coding agents (Claude Code, Codex, Antigravity, OpenCode, Cursor) use the `moin` CLI directly with `--json`, `--yes`, and `CI=1`, with no MCP server or extra auth layer required.

Install the agent skill in one command (or point your agent at [/skill.md](/skill.md) and [/llms.txt](/llms.txt)):

```bash
mkdir -p ~/.agents/skills/moin && curl -fsSL https://moin.run/skill.md -o ~/.agents/skills/moin/SKILL.md
```

- **Structured JSON:** every read command except `moin backup download` accepts `--json`; supported write commands stream progress to `stderr` and JSON to `stdout` ([Scripts](/docs/cli#scripts)).
- **Explicit and non-interactive:** commit `moin.yml`, pass `--app` and `--server` on operational commands, set `CI=1` in TTYs so moin fails fast instead of prompting, and pass `--yes` on destructive commands so confirmations stay visible in transcripts.
- **Safe retries:** failed builds or unhealthy containers leave the previous version live so the agent can inspect `moin app history` / `moin app logs`, fix the issue, and redeploy.

Example snippet for your repository's `AGENTS.md` or `CLAUDE.md`:

```markdown
Deploy with `moin app deploy --json` (config lives in committed `moin.yml`).
Check status with `moin --json`. Logs: `moin app logs --app shop --server prod-1 --json`.
Rollback: `moin app rollback --app shop --server prod-1 --yes`.
Inspect flags with `moin help --json`.
```

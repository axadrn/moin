# AGENTS.md

moin: the `moin` binary (CLI, daemon) at the root, the stateless site moin.run in `site/`, and the headless moin cloud API cloud.moin.run in `cloud/`. How it works is in `site/content/docs`, the one source of truth.

- Simple, native Go. Standard library first: a new dependency only when it can't do the job well. No interfaces with one implementation, no frameworks.
- Code carries no comments. Names and small functions explain it.
- Two one-way roads: commands go from the CLI to a server over SSH, reports go from a daemon to moin cloud. The daemon takes no commands, moin cloud never reaches a server. The one exception, a backup's upload address, is in `how-it-works.md`.
- The CLI is the interface: no public web dashboard, API or MCP server that commands a server. `moin web` runs only on your laptop over `127.0.0.1` and commands servers by spawning the CLI. A command lands in the CLI, the TUI and `moin web` in the same pull request.
- `site/` is stateless and built by layers, one folder each in `site/internal`: `config`, `routes`, `middleware`, `handler`, `service`, `model`, `ui`. No `db` layer, no auth, no Stripe. Imports point down. A test checks it.
- moin cloud is built by layers, one folder each in `cloud/internal`: `config`, `routes`, `middleware`, `handler`, `service`, `model`, `db`, `ui`. Imports point down: handler to service to model and db, ui to model. A test checks it.
- `moin web` is built by layers, one folder each in `internal/web`: `routes`, `middleware`, `handler`, `service`, `model`, `ui`. Imports point down. A test checks it.
- Every question and result line comes from `internal/ui/terminal`. Pages come from `internal/ui/components` and `cloud/DESIGN.md`: no foreign UI library, not even icons.
- A server changes only when its user runs a command. `moin update` does every step of a release, nothing by hand.
- Every write to an app's files holds that app's lock. One app's lock at a time.
- CLI and servers run one version. No compat or migration code: the release notes say how to upgrade.
- moin cloud reads reports from `oldestReport` on. A report change that breaks it raises it. `server`, `version`, `every_seconds` never change, and a field never changes its type.
- A change updates its docs in the same pull request: its page, `cli.md` with the command table in `internal/cli/table.go`, the file tree in `how-it-works.md`.
- Tests only where they protect users: backups and restores against real databases, secrets, security, docs that match the code. A fixed bug gets one test or lint.
- Nothing private in the repo: no secrets, customer data, server names or addresses.
- Pull requests, commits, release notes and releases: `site/content/docs/shipping.md`.

## Test

`go build ./... && go vet ./... && go test` on the packages you changed. The Test workflow runs everything.
End-to-end runs on throwaway servers (`scripts/test-servers.sh`). Remove what you start.

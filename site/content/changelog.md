---
title: Changelog
description: What shipped in moin, newest first.
---

## v2.1.0

January 1, 2027

**In short:** One `from:` line in `moin.yml` says how your app builds, private repos deploy with read-only git host tokens, `${MOIN_TAG}` deploys images named by release tags, and `moin stats` streams live resource usage.

### New
- **One `from:` source line in `moin.yml`**: Write `from: railpack`, or a block with one of `dockerfile:`, `image:`, or `compose:`. This replaces `build`, `build_file`, and the flat `image` field. [Which build](/docs/deploy#which-build)
- **Images named by release tags**: Write `${MOIN_TAG}` in `from.image` or `compose.yml` with `follow: tag: v*`. The server waits for the image named after the tag that triggered the deploy, the same way `${MOIN_COMMIT}` works. [Images from your CI](/docs/deploy#image-from-your-ci)
- **Git host tokens**: Save one read-only token per git host per server with `moin git add <host> --server <server>`, list hosts with `moin git`, and remove one with `moin git rm <host> --server <server>`. Public repos need none, and private repos clone over HTTPS. Enter `username:token` when your host needs another username than `x-access-token`. [Auto-deploy](/docs/deploy#auto-deploy)
- **Live `moin stats`**: Replaces `moin top`. Streams CPU, load, memory, disk, and per-app usage live without clearing the screen, with small CPU curves, `--json` for one snapshot, and app disk refreshed every 5 minutes. The TUI and `moin web` read the same snapshot. [CLI](/docs/cli)

### Changed
- **`moin init` writes in the current folder**: Normal init no longer takes `--dir`.
- **Catalog apps get their own folder**: `moin init --catalog <name>` creates `<name>/` and prints the commit hint for that folder. `--dir <folder>` picks another folder and works only with `--catalog`; `.` means here. (#436)
- **`follow:` polls faster**: The server looks for new commits and tags every 5 seconds instead of 15.
- **Any image tag is allowed**: The server pulls the named image on deploy and records its digest. It never checks the registry for a new image under the same tag.
- **TUI and `moin web` follow the new model**: They show git host tokens, `from:` sources, `MOIN_TAG`, and live stats.
- **Git token changes in audit history**: `moin git add`, `moin git rm`, and `deploy --tag` are recorded in `moin history`.
- **Git follow reads HTTPS only**: HTTPS and SSH repo URLs in `moin.yml` are read over HTTPS, keeping `.git` in the path. Repos compare the same regardless of host case and `.git` suffix.

### Fixed
- **`follow:` works with git servers without shallow clones**: The server falls back to a full clone when the host does not support shallow HTTP.
- **`moin stats` recovers from dropped SSH streams**: It reconnects and keeps showing the last values.
- **Catalog commit hints work inside another Git repository**: `moin init --catalog` prints a `cd <folder>` hint when the app has its own folder.

### Removed
- **`build`, `build_file`, and flat `image` in `moin.yml`**: Use `from:` instead.
- **Per-app SSH deploy keys for `follow:`**: Use read-only git host tokens with `moin git`.
- **`moin top` and `--watch`**: Use `moin stats`, which streams live by default.
- **`moin init --dir` without `--catalog`**: Normal `moin init` writes the current folder.

### Upgrade
1. Run `moin update` on your computer and every server.
2. Change every `moin.yml` to `from:`: `build: railpack` becomes `from: railpack`; `build: dockerfile` with `build_file: X` becomes `from:` with `dockerfile: X`; `build: compose` with `build_file: X` becomes `from:` with `compose: X`; `build: image` with `image: X` becomes `from:` with `image: X`. Keep `volumes` as it is, except with `from: compose` where volumes live in `compose.yml`.
3. For each private followed repo, run `moin git add <host> --server <server>` with a read-only token. Remove the old moin deploy keys (titled `moin on <server>`) from your Git host's repository settings; the server also stops using them.
4. For images your CI names after a release tag, write `${MOIN_TAG}` in the image name and use `follow: tag: v*`.
5. Use `moin stats` instead of `moin top`; `--watch` is gone because live is the default.
6. Commit the updated `moin.yml`, then run `moin app deploy` once per app.

## v2.0.0

December 29, 2026

**In short:** One `moin.yml` in your repo now says how your app is built, where it runs, and when it deploys. Nothing is guessed, and your whole server fits in Git. Every command moin runs is documented in [What moin runs](/docs/what-moin-runs).

### New
- **One `moin.yml` per app**: `moin init` asks for everything and writes it. Every line that applies must be there, and a deploy stops and names what is missing. [Every field](/docs/deploy#every-field)
- **You pick the build**: `railpack`, `dockerfile`, `compose`, or `image`. moin never falls back to another one. [Which build](/docs/deploy#which-build)
- **Volumes without a compose file**: Name the folders that survive a deploy right in `moin.yml`. [Volumes](/docs/apps#volumes)
- **Deploy on a version tag**: `follow` takes a branch or a tag like `v*`. Your server looks for new commits every 15 seconds. [Auto-deploy](/docs/deploy#auto-deploy)
- **Images from your CI**: Write `${MOIN_COMMIT}` into the image name. The server waits until your CI has pushed the image of that commit. Code, `compose.yml`, `moin.yml`, and image always belong together. [Image from your CI](/docs/deploy#image-from-your-ci) (#433)
- **Environments**: Add a `moin.staging.yml`, `moin.dev.yml`, or `moin.test.yml`. Each gets its own domain, database, and secrets. [Environments](/docs/deploy#environments)
- **Many apps at once**: `moin app deploy` finds every app in your folder and asks which one. `--all` deploys them all. [Many apps in one repo](/docs/deploy#many-apps-in-one-repo)
- **Set up and deploy everywhere**: The TUI and `moin web` run `moin init` and `moin app deploy` for the folder you started them in, and show what applies to each app: build, file, volumes, branch or tag, and commit.
- **Switch to moin**: A short guide moves your app from Coolify, Dokploy, Kamal, CapRover, or Dokku, with its env vars, data, and domain. [Switch to moin](/docs/switch)
- **Ordered `domains` 301 redirects**: Listing both apex and `www` in `domains` now redirects automatically with 301 toward whichever domain you put first (`example.com` to `www.example.com`, or `www.example.com` to `example.com`).

### Changed
- **`env_file: .env` works**: `compose.yml` runs as it is. `${NAME}` gets that value from `moin env`, and `env_file: .env` gets all of them. A variable without a value stops the deploy.
- **One deploy at a time**: Your server deploys one app after the other, by hand or by `follow`. The next one waits and says for which app.
- **Railpack builds stay the same**: The deploy stops when your repo does not say which language version it needs, and shows the lines to add.
- **Clear developer language across site and docs**: Site and docs now name Linux VPS providers, SSH, Docker, Railpack, Traefik, nftables, S3, and all 6 supported database engines (SQLite, Postgres, MySQL, MariaDB, MongoDB, and ClickHouse) directly.
- **Visible `what-moin-runs` docs**: [What moin runs](/docs/what-moin-runs) is now linked in the main Docs navigation so you can inspect every underlying command moin executes on your computer and server.
- **Catalog apps are plain files**: `moin init --catalog <name>` writes `compose.yml` and `moin.yml` into your repo, for all 51 apps. You commit and deploy them like any other app. [Catalog](/docs/catalog)
- **Read-only declarative views in TUI and `moin web`**: Both the terminal UI and local `moin web` display domains, networks, follow settings, and backup schedules read-only from `moin.yml`.

### Fixed
- **Networks before the first start**: An app that needs another app over a private network now joins it before it starts, so its first deploy can go live.
- **`backups: off` is shown as off**: `moin backup`, the TUI, and `moin web` no longer show a schedule for an app whose backups are off.
- **Follow keeps your manifest file**: An app deployed with `--file moin.staging.yml` keeps using that file on every push.
- **No deploy without your volumes**: `moin app deploy` stops when `compose.yml` has uncommitted changes, so an app never goes live without the volumes you just added.
- **No surprise with `follow:`**: `moin app deploy` stops when the branch in `follow:` does not have your commit yet.
- **`moin.yml` survives a crash**: Domains, networks, and `follow` are saved together with the new version, and the backup schedule is applied even when the server restarts in the middle of a deploy.
- **A domain belongs to one app**: When two apps deploy the same domain at the same time, the second deploy fails and its old version keeps running.
- **Your own Docker networks stay**: A failed deploy no longer removes a network that moin did not create.
- **Rollback to a version with fewer services**: `moin app rollback` skips domains of a service the old version does not have, instead of refusing.
- **Cloud copies stay on schedule**: A backup before a deploy no longer delays the scheduled copy in `moin cloud`, and old backups are still cleaned up.
- **`backups: off` means off**: It closes open backup alerts and also skips the backup before a deploy.
- **Fewer false backup alerts**: An app stopped with `moin app stop`, a bucket lock longer than `keep`, and `backups: 15m` without your own bucket no longer raise alerts.
- **`moin history` with `--file`**: Deploys with another manifest file show up under the right app.
- **Backups say why they stopped**: When your `moin cloud` trial or plan is over, `moin backup` says so instead of only calling the backups late.
- **GlitchTip uploads**: GlitchTip from the catalog can now write its uploads.
- **Pinned Traefik to `traefik:v3.8.3`**: Servers now pull `traefik:v3.8.3` on `moin update` so they receive security patches instead of staying stuck on an end-of-life `v3.6` image.

### Removed
- **Following an image tag**: `moin app deploy --image` and `follow` on an image are gone. Use `build: image` with `follow` on your repo.
- **`moin server create`**: Create your VPS directly at Hetzner, DigitalOcean, Vultr, Linode, Scaleway, UpCloud, or any 64-bit Linux host, then run `moin server add <user@host>`.
- **`moin preview`**: Branch preview deploys are removed; deploy staging or review environments with a separate manifest and `moin app deploy --file moin.staging.yml`.
- **`moin app sql`**: Removed in favor of running native database clients with `moin app exec --app <app> --server <server> -- <command>`.
- **`moin cloud status` and `moin cloud heartbeat`**: Removed public status pages and cron heartbeats so `moin cloud` stays focused on 1-minute uptime checks, server offline alerts, and un-deletable off-site backups.
- **`moin app update`**: Edit the image tag in your app's `compose.yml` and run `moin app deploy`.
- **Imperative app settings commands**: Removed `moin domain add`/`rm`, `moin network add`/`rm`, `moin follow add`/`rm`, `moin backup files`, and per-app `moin backup set --every`/`--keep`; set them in `moin.yml` and run `moin app deploy` (read-only `moin domain`, `moin network`, and `moin follow` remain).
- **`docs/basics` and `docs/guides`**: Removed the extra Basics and Guides doc tabs and folded essential reference material into the main Docs section.

### Upgrade
1. Run `moin update` on your computer to upgrade the CLI and every server (including the `traefik:v3.8.3` proxy update).
2. Run `moin init` in the folder of each app. Use the app name and server it has now. Take over the settings it has now: `volumes` from `moin app compose`, `domains` from `moin domain`, `networks` from `moin network`, `follow` from `moin follow`, and `backups`, `keep`, and `files` from `moin backup`. What `moin.yml` says replaces them. For an app without a compose file that kept data in `/data`, write `./data:/data`. If it reads `DATA_DIR`, set that yourself now: `echo /data | moin env set DATA_DIR --app <app> --server <server>`.
3. Commit and push `moin.yml`, then run `moin app deploy` once per app, also when the app follows a branch. Until then the running version stays live, and the server does not deploy new commits of it.
4. An app that followed an image: set `build: image` with `image: ghcr.io/you/shop:${MOIN_COMMIT}`, and let your CI push the image with the full commit ID as its tag. Until you deploy it, `moin follow` shows nothing for it, and you may get one alert. Wait until your CI has pushed the image, then deploy it once with `moin app deploy --app <app> --server <server> --force`, because it did not come from Git before.
5. An app from the old catalog has no repository yet. Run `moin init --catalog <name> --app <app> --server <server>`, compare `compose.yml` with `moin app compose --app <app> --server <server>`, keep the volumes and the image version it has now, commit, and run `moin app deploy --app <app> --force`.

## v1.0.0

December 26, 2026

**In short:** moin leaves beta with zero-downtime deploys, public status pages, cron heartbeats, 90-day uptime, `moin top`, `moin history`, branch previews, app file backups, `moin server create`, and post-quantum encrypted backups.

### New
- **Zero-downtime deploys**: For running web apps (including multi-service apps when only the main service changes), moin starts the new container beside the old one, waits until healthy, confirms the proxy switched to the new route, drains open requests (up to 10 seconds), and stops the old one. If the new one fails, the old container stays live. (#38)
- **Public status pages**: Share a plain HTML, zero-JS status page at `status.moin.run/<slug>` showing only the domains you pick, with 90-day uptime and incidents, managed with `moin cloud status`, the TUI, and `moin web`. (#427)
- **Cron heartbeats**: Give any scheduled job a secret URL at `cloud.moin.run/hb/<token>` with `moin cloud heartbeat add` and get alerted (including via the `heartbeat` webhook event) when a run is late and its grace time is over. (#428)
- **90-day domain uptime**: moin cloud tracks 24h, 7d, 30d, and 90d uptime percentages for every watched domain across the CLI, TUI, `moin web`, and public status pages. (#330)
- **Branch preview deploys**: `moin preview add --domain preview.example.com` deploys up to 10 non-base git branches, each to its own HTTPS URL, and removes each one when its branch is deleted. (#37)
- **Create servers from your terminal**: `moin server create` spins up a fresh server in your own Hetzner, DigitalOcean, Vultr, Linode, Scaleway, or UpCloud account and installs moin. Your API token stays on your computer and moin never deletes servers. (#396)
- **Live resource usage**: `moin top` (`--watch`, `--json`) shows live CPU, load, memory, and disk usage per server and app across the CLI, TUI, and `moin web`. (#328)
- **Server audit history**: `moin history` shows who changed what on every server, and moin backs up each server's `state.db` hourly with post-quantum encryption to your bucket. (#325)
- **Encrypted app file and volume backups**: Turn on opt-in `.tar.gz.age` backups of non-database bind mounts and named Docker volumes per app with `moin backup files on`, checked daily and restored with `--db files`. (#51)
- **Bulk `.env` paste**: Paste a whole `.env` block privately with `moin env set --file -`, **Bulk .env** in the TUI, or the **Single / Bulk .env** switch in `moin web`.
- **Monorepo subfolder follows**: Pass `--path <dir>` to `moin follow add` to watch and deploy only one folder inside a monorepo. (#301)
- **App deploy source**: `moin` and `moin app` show a `SOURCE` column (`follows <branch|image>`, `catalog`, or `laptop`) so you always know where each app came from. (#300)

### Changed
- **Safer MongoDB and ClickHouse backups**: MongoDB backups keep every collection in step at one point in time, and ClickHouse backups and daily restore checks now handle replicated tables too. (#181)
- **Broader database detection**: Database auto-detection now recognizes Bitnami Postgres, MySQL, MariaDB, MongoDB, and TimescaleDB images out of the box. (#353)
- **Post-quantum encrypted cloud backups**: `cloud.moin.run` now backs up its own database every 5 minutes with post-quantum encryption and tests a restore every day. (#323)
- **Clearer SSH logs**: Commands moin runs on your server now show a clearer name in server SSH logs. (#339)

### Upgrade
- **From `v1.0.0-beta.53`**: run `moin update`.
- **Breaking change from `v1.0.0-beta.51` or `v1.0.0-beta.52` with `moin cloud`**: those releases saved `https://moin.run` or `https://api.moin.run` in `/etc/moin/config.yml`, while `v1.0.0` only reports to `https://cloud.moin.run`. Before updating, run `moin cloud disconnect --server <server>` (or change `cloud.url` in `/etc/moin/config.yml` to `https://cloud.moin.run`), then run `moin update` and `moin cloud connect --server <server>`.
- **Breaking change from older betas (before `v1.0.0-beta.51`)**: download the `v1.0.0-beta.53` binary from GitHub Releases, run `./moin-<os>-<arch> server update --server <server>` for each old server so old folders and volumes migrate first, then run `moin update` (and `moin cloud connect --server <server>` if that server used `moin cloud`).

## v1.0.0-beta.53

December 25, 2026

**In short:** Full-width active and hover highlights in the TUI, 1:1 Cloud and Backups views across TUI and `moin web`, and `moin cloud` unified on `cloud.moin.run`.

### New
- **Yearly and monthly pricing switch**: Switch between `$49/year` (save `$35`) and `$7/month` right on the landing page. (#422)
- **Contributing guide and isolated dev workflow**: Develop against any throwaway Ubuntu server with `DEV_SERVER=root@<ip>` without touching your real `~/.config/moin` or production servers. [Contributing](/docs/contributing) (#424)

### Changed
- **Unified Cloud and Backups views**: Both the TUI and `moin web` now separate `Account & Plan` from per-server `Silence alerts` and `Uptime alerts` (grouping `www.` onto the root domain), replace the duplicate cloud backup table with a clear summary pointing to Backups, and use `Your S3` and `Cloud (locked)` filter labels. (#419)
- **Full-width TUI highlights and hover**: The TUI replaces the left selection bar with full-width active highlights and live mouse hover across sidebars, actions, tabs, sub-tabs, and the `ctrl+k` palette. (#419)
- **`moin cloud` on `cloud.moin.run`**: Standardized the cloud host to `cloud.moin.run` and locked release builds to it so releases cannot be redirected by an environment variable. (#423)

### Fixed
- **Centered cloud sign-in screens**: All headings, hints, and expandable sign-in prompts on `cloud.moin.run` are centered cleanly. (#419)

### Upgrade
`moin update`

## v1.0.0-beta.52

December 24, 2026

**In short:** Run moin from a local browser with `moin web`, hand coding agents `moin.run/skill.md`, and get cleaner alerts when an entire server goes offline.

### New
- **Local web UI**: `moin web` opens a browser UI on `127.0.0.1` with a one-time URL token, full parity with the CLI and TUI, and zero open ports on your server. (#412, #414)
- **Coding agent skill**: Download `https://moin.run/skill.md` for Claude Code, Codex, Antigravity, OpenCode, or Cursor so agents use safe flags and `--json` automatically. (#417)
- **Force-remove unreachable servers**: `moin server rm --force --server <server>` drops a dead or deleted server from your local list without an SSH connection. (#415)
- **Monochrome catalog icons**: All 51 catalog apps carry unified monochrome icons that adapt cleanly to light and dark mode across the site and `moin web`. (#415)

### Changed
- **Shared UI and redesigned site**: The public site and `moin web` share one component library, with a redesigned landing page, clearer `$49/year` launch pricing, and plain-language docs. (#414, #417)
- **Stateless public site and cloud API**: `moin.run` runs as a stateless site while `moin cloud` runs as a dedicated API at `api.moin.run`. (#414)
- **Free year for contributors**: Show your deploy, report a bug, or get a pull request merged to claim a free year of moin cloud. (#413)

### Fixed
- **Disconnect removed servers from moin cloud**: `moin cloud disconnect` works even after a server has already been deleted. (#410)
- **Grouped server-down alerts**: When an entire server goes offline, moin cloud skips individual domain failures and sends one grouped alert instead of a flood. (#411)

### Upgrade
`moin update`

## v1.0.0-beta.51

December 22, 2026

**In short:** One way to type every command, one word for each thing, and one version on your computer and every server: a big update, so read Upgrade first.

Run `moin update` right away. Until then, backups to moin cloud stop, and moin cloud shows your servers as outdated.

### New
- **One command updates everything**: `moin update` updates the CLI, then every server, one after the other. A server it can't reach is skipped and named at the end. `moin server update --server <server>` still updates one. (#379)
- **The terminal UI runs every command**: `ctrl+k` lists them all. The output shows live. A question shows in a window. `/` finds text in any output. `esc` leaves a running change, and it goes on. (#387)
- **moin asks for what is missing**: On a terminal, moin asks for every value a command needs. A script without one stops with one line: the command to type. (#380, #402)
- **Certificate alert**: A domain's certificate not renewed two weeks before it runs out alerts you. (#376)
- **Commit messages**: `moin app history` and the rollback picker show the first line of each commit. (#377)
- **Telegram finds the chat**: `moin alert add telegram` asks only for the bot token. Send your bot a message, and moin finds the chat ID. (#375)
- **Starter guides**: The steps for each framework, in its normal way. Snippets for each database. (#373, #390, #369)
- **What moin runs**: A docs page shows the plain `ssh`, `docker` and files behind every command. [What moin runs](/docs/what-moin-runs) (#368)

### Changed
- **One grammar**: Every command is `moin <thing> <action>`, the thing singular. `moin deploy` is `moin app deploy`. `moin servers` is `moin server`. `moin backups` is `moin backup`. Every flag stays. Every command is in [CLI](/docs/cli). (#368)
- **One version**: Your CLI and your servers run the same moin. A server on another version refuses every command but the update. (#383)
- **One word per thing**: deploy, not release. backup, not copy. moin cloud, not watcher. domain, problem, env. Your computer, not laptop. (#385, #386, #391, #393, #394)
- **Scripts and webhooks**: In `--json`, `release` is `deploy`, and `watchers` is `cloud`, true or false. `moin help --json` lists each command with its actions. The webhook events `cloud-copy` and `watchers` are `cloud-backup` and `cloud`. (#366, #386, #393, #394)
- **One name rule**: Servers, apps, SSH keys and networks take lowercase letters, digits and dashes. 1 to 63 characters. A letter or digit at each end. [Names](/docs/cli#names) (#399)
- **Plain app names in Docker**: An app's images, volumes and routes carry its own name, like `my-app_data`. No `moin-` in front. (#400)
- **Your bucket's folder is `backups/`**: Backups go to `backups/`, not `copies/`. (#398)
- **Go apps without a Dockerfile**: Railpack builds them, like every other language. (#402)
- **One date format**: Every date reads `Nov 30, 2026, 09:13 UTC`. In the CLI, alerts, mails and moin cloud. (#384)

### Fixed
- **A backup before a catalog update**: `moin app update` backs up the databases first, as the docs promise. A failed backup stops the update. (#374)

### Removed
- **Your own watcher**: moin cloud is the one. Without it, point any uptime monitor at your domains. (#363)
- **Knocks**: `moin knocks` and the Knocks card are gone. The firewall still closes every port. (#360)
- **Redis and Valkey backups**: They hold a cache or a queue that your app fills again. (#362)
- **Renames, the picker switch and `alerts test`**: A server's name stays. Remove a key and add it with a new name. moin always asks on a terminal. `moin alert add` sends a test alert. (#361)
- **Old backups**: Unencrypted backups and backups from before beta.26 are not listed, restored or deleted any more. They stay in your bucket. Open them by hand. (#372)
- **Old backup keys**: moin reads only post-quantum keys. A backup made with an old key opens by hand: `age -d -i <old key file> <backup>`. (#372, #397)

### Upgrade
1. A server name with capitals, dots, underscores or a trailing dash? Fix it first. `moin server rm --server <old>`. Set a valid `name:` in `/etc/moin/config.yml` on the server. Then `moin server add <user@host>`.
2. `moin update` on your computer. It updates the CLI, then every server. Every teammate runs it too. Update every server before you retire one.
3. It moves by itself: each app's deploys to `deploys/`, the backup data on each server, and your bucket's `copies/` to `backups/`.
4. It also drops `moin-` from each app's Docker names. Each app stops while its volumes are copied: seconds for small ones, minutes for big ones. Update at a quiet time.
5. A bucket file that is locked, or over 5 GB, stays in `copies/`. `moin update` names it. Delete or move it by hand once you can.
6. A server you retired before it updated keeps its backups in `copies/`. To restore them with `--from`, move its folders to `backups/` by hand.
7. An SSH key name that breaks the name rule: `moin key rm <old> --server <server>`, then `moin key add <file.pub> --name <new> --server <server>`.
8. Your backup key is from before post-quantum (`age1…` without `pq1`)? Make a new one: `moin backup set --new-key --server <server>`. Keep the old one for its backups.
9. An app you have not deployed for a long time: `moin app deploy` it once.
10. Docker commands you type by hand use the app's name: `docker compose -p my-app logs`.
11. Change your scripts, CI and `AGENTS.md` to the new commands. [CLI](/docs/cli)

## v1.0.0-beta.50

December 17, 2026

**In short:** moin's account on X is gone, so moin.run no longer links to it.

### Removed
- **moin on X**: The account is deleted. News come in this changelog and on [GitHub](https://github.com/axadrn/moin/releases).

### Upgrade
Nothing to do. Only moin.run changed. `moin update` is the same as beta.49.

## v1.0.0-beta.49

December 14, 2026

**In short:** Your server keeps every restore check, a watcher saves no secrets anymore, and every question in the CLI and the terminal UI looks the same.

### New
- **Check history**: `moin backups --app <app> --server <server>` shows the last 10 restore checks of each database, and which copy each proved. The terminal UI and the watcher's pages show them too. [Backups](/docs/backups) (#348)

### Changed
- **One look for every question**: The CLI and the terminal UI ask the same way. Every yes or no is one key. A secret takes a paste. The alert kind, the database of `moin sql` and the deploy of `moin rollback` are picked from a list.
- **Updates over SSH**: `moin update --server <server>` sends moin to the server over SSH, like `moin servers add` does. The server never needs to reach GitHub.
- **A watcher saves no secrets**: Your own watcher and moin cloud keep the alert channels only in memory. Your own watcher keeps what it knows in `watcher.db`. (#346)
- **Confirming your backup key**: It says your key opens every copy of the server. An old key you paste is named as your old key. (#322)

### Upgrade
1. `moin update` updates the CLI.
2. `moin update --server <server>` updates each server.
3. Your own watcher starts fresh: it forgets the outages from before.

## v1.0.0-beta.48

December 5, 2026

**In short:** One way to type every command, post-quantum backup keys, and apps that stay apart until you connect them: a big update, so read Upgrade first.

### New
- **Pick the server and the app**: Leave out `--server` or `--app` on a terminal, and moin asks. Then it shows the full command for next time. `moin deploy` offers `+ New app`. `moin config set --picker off` turns it off. [CLI](/docs/cli#when-you-leave-out---server-or---app)
- **Networks**: `moin networks add shop --app shop-api --server web-1` connects apps on one server. It works right away, with no restart. There each app answers to its name, like `shop-api`. [Several apps on one server](/docs/apps#private-networks) (#299)
- **Post-quantum backups**: Every new copy is encrypted with a post-quantum key, ML-KEM-768 with X25519. A copy taken today stays closed, even for a quantum computer later. [Encryption](/docs/backups#encryption)
- **Rename a server**: `moin servers rename web-2 --server web-1` renames it for your whole team. On the server, in Tailscale, at its watchers and in moin cloud. Copies from before stay where they are and still restore.
- **A deploy only moves forward**: `moin deploy` stops when your folder lacks the commit that runs live, or would replace a catalog app or an image. So another app's code never replaces an app by mistake. `--force` deploys anyway. [Deploy](/docs/apps#how-a-deploy-works)
- **Outdated servers**: `moin`, `moin servers`, the terminal UI and the watcher's pages mark a server that runs an older moin. They show the command that updates it.
- **Every command as JSON**: `moin help --json` lists every command with its flags, for scripts and AI agents.
- **Change a catalog app's settings**: A catalog app's fixed settings are only defaults now. `moin env set` changes one. [Catalog](/docs/catalog)
- **Guides**: moin.run/guides has the steps for one job each, like a VPS with no open ports.
- **Proxy page**: A Basics page on the proxy in front of your apps. What it does, and why moin runs Traefik. [Proxy](/docs/how-it-works)

### Changed
- **`--app` and `--server`**: Every command for one app names it with `--app` and its server with `--server`, like `moin logs --app shop --server web-1`. Commands for a server take `--server` too, like `moin secure --server web-1`. moin never guesses them from your folder.
- **Servers by name**: A server's name lives on the server, so your whole team types the same one. `--server` takes only a name from `moin servers`, never `root@203.0.113.7`. A new name is lowercase letters, digits and dashes. A name you have keeps working.
- **Add a server first**: `moin servers add <user@host>` is the one way to set up a server. `moin deploy` no longer sets one up.
- **Lists show everything**: `moin domains`, `moin env`, `moin deploys`, `moin keys`, `moin registry` and `moin alerts` show every app or server without flags. `--app` and `--server` narrow them. Their `--json` is always a list.
- **Every copy command lives under backups**: `moin backups add` takes a copy. `moin backups restore --to <copy>` goes back to one. `moin backups download --copy <copy>` downloads one. Without the copy, they list the newest.
- **The bucket and your key are backups settings**: `moin backups --server <server>` shows where the copies go. `moin backups set --server <server> --bucket <name>` sets the bucket. `moin backups confirm --server <server>` confirms your backup key. `moin backups --json` is one object, with `servers` and `apps`.
- **The backup schedule is per app**: `moin backups set --app <app> --server <server> --every 1h --keep 30d`. A schedule you set for a whole server moves into each app that has none of its own.
- **One way to change the env**: `moin env set <NAME>` sets one. `moin env set --file .env` sets many and keeps the others. `moin env rm <NAME>` removes one. A value never leaves your server.
- **Password and follow use set and rm**: `moin password` and `moin follow` only show now. `moin password set` and `moin follow set` change it. `rm` removes it, and asks first.
- **Every SSH key has a name**: `moin keys add anna.pub --name anna --server web-1` needs the person it is for. A key from before keeps its comment as its name. `moin keys rename` gives a key another name. `moin keys --json` has `name` where it had `comment`. [Teams](/docs/teams)
- **Old spellings get no hints**: An old command or flag gets the same stop as any unknown one. Removed says what replaced each.
- **Docker 28 or newer**: moin needs Docker 28 on the server. `moin servers add` and `moin update --server` stop on an older one, and change nothing. [FAQ](/docs/faq#do-i-need-docker-on-my-computer)
- **No shared network**: Apps no longer share the proxy's network. Apps that talked over it stop. Connect them with `moin networks add`. `moin update --server` moves your running apps by itself.
- **Env per service**: Each service of your `compose.yml` gets only the env vars it names, like `STRIPE_KEY: ${STRIPE_KEY}` or `- STRIPE_KEY`. As in plain Docker Compose. An app without its own `compose.yml`, and a catalog app's main service, still get them all. [Env vars](/docs/apps#env-vars)
- **Every image pinned**: Each deploy keeps the image of every service, not only the main one. A rollback or a restart runs exactly what ran, even when a tag like `:main` or `postgres:17` moved. A new deploy takes each tag as it is on the server. [Roll back](/docs/apps#rollbacks)
- **New backup keys**: Your backup key and the server's key are post-quantum now: `AGE-SECRET-KEY-PQ-1…` and `age1pq1…`. `moin update --server` makes your new key with you once, on a terminal. A script gives one with `--public-key age1pq1…`.
- **Copies from before open only by hand**: moin no longer opens them. Open one with `age -d -i <your old key file> <copy>`, with age 1.3 or newer. Keep your old key until those copies expire.
- **Traefik labels do nothing**: The proxy reads only the routes moin writes. A `traefik.` label in your `compose.yml` did something by chance before. Now it does nothing.
- **Update check**: moin asks GitHub for a new release at most once an hour, next to the command. A watcher you run asks too. `MOIN_NO_UPDATE_CHECK=1` turns it off.
- **Appsmith**: Appsmith runs its MongoDB as its own service now, so moin copies it every day. An Appsmith you run starts empty after its next update: export your Appsmith apps first.

### Fixed
- **Apps stay apart**: An app can't reach another app's containers past the proxy and its password any more. Only on its domain.
- **The proxy has no Docker access**: The proxy faces the internet. It now reads only its own folder and its routes, nothing else. (#61)
- **Live means live**: `moin deploy` says live once your browser trusts the new address. Not while its certificate is still on its way.
- **The daily check mirrors your database**: The check runs in a container of its own, set up like your database service, with its `command:`. Your live Postgres is no longer touched. A check that can't start says so in seconds. (#281)
- **Firewall kept as configured**: Every minute the daemon compares the firewall with its settings, and loads it again when it differs. (#284)
- **Reinstall keeps the tunnel**: After `moin daemon uninstall` without `--apps`, a moin installed again keeps the web in the Cloudflare Tunnel. (#284)
- **Nothing by guess**: When moin can't read what is closed on a server, it closes and opens nothing, and alerts you. `moin unlock` still opens port 22.
- **Unlock only on a server**: `moin unlock` no longer turns SSH on on a machine that is only a watcher.
- **Settings at the same time**: Two setting commands at once on a server no longer lose one of the changes.
- **Hidden alert token**: `moin alerts add telegram` no longer shows the bot token while you type it. (#286)
- **Install on a Mac or with fish**: When moin's folder is not on your PATH, the install script prints the exact line that adds it. For zsh, bash, fish and bash on a Mac.
- **Tailscale on a Mac**: `moin secure` says how the Tailscale app adds its `tailscale` command.

### Removed
- **Short flags**: `-s` is `--server`, `-y` is `--yes`, `-f` is `--follow`, `-o` is `--out`. `--database` is `--db`, `--key` is `--key-file`, `--public` is `--public-key`.
- **The app or the server as a word**: `moin logs shop` is `moin logs --app shop --server <server>`. `moin secure web-1` is `moin secure --server web-1`. `moin deploy web-1` is `moin deploy --app <app> --server web-1`.
- **`moin update` with a word**: `moin update web-1` is `moin update --server web-1`. `moin update umami` is `moin update --app umami --server <server>`.
- **`moin backup` and `moin restore`**: `moin backup` is `moin backups add`. `moin backup download` is `moin backups download --copy <copy>`. `moin restore` is `moin backups restore --to <copy>`. `moin backups --every` is `moin backups set --app <app> --server <server> --every`.
- **`moin bucket`**: `moin bucket` is `moin backups --server <server>`. `moin bucket set` is `moin backups set --server <server> --bucket <name>`. `moin bucket key` is `moin backups set --server <server> --new-key`. `moin bucket confirm` is `moin backups confirm --server <server>`.
- **`moin env edit` and `moin env push`**: Use `moin env set --file <file>` and `moin env rm <NAME>`.
- **`moin password off` and `moin follow --off`**: Use `moin password rm` and `moin follow rm`. A script that piped a password into `moin password` uses `moin password set`. `moin follow --branch main` is `moin follow set --repo <url> --branch main`.
- **`--yes` on deploy**: `moin deploy` asks nothing, so it takes no `--yes`.
- **apps.json**: moin no longer reads `~/.config/moin/apps.json`. Delete it.
- **Flowise**: Its makers ended it on August 31, 2026. Use n8n or Activepieces from the catalog for AI flows.
- **The blog**: Its posts with steps are guides now, at moin.run/guides.

### Upgrade
1. Docker older than 28 on a server? Update it there first: `curl -fsSL https://get.docker.com | sh`.
2. A service of your `compose.yml` uses an env var it does not name? Add it to its `environment`, like `STRIPE_KEY: ${STRIPE_KEY}`. Otherwise that service loses the value at its next deploy or restart.
3. `moin update`, for your CLI. Every teammate updates theirs too.
4. `moin update --server <server>` on a terminal, for each server. When it shows your new backup key, put it in your password manager. Keep the old one. In a script: `age-keygen -pq -o key.txt`, then `moin update --server <server> --public-key <age1pq1…>`.
5. Take a fresh backup of each app right after: `moin backups add --app <app> --server <server>`.
6. Apps that talked to each other on one server: `moin networks add <name> --app <app> --server <server>` for each of them.
7. Appsmith from the catalog: export your Appsmith apps before `moin update --app <app> --server <server>`, and import them after.
8. Before you rename a server that a teammate reaches by its tailnet name: they run `moin servers rm --server <server>`, then `moin servers add <user>@<tailnet name>`. Their laptop then keeps the server's tailnet address, which a new name does not change.

## v1.0.0-beta.47

November 30, 2026

**In short:** A release now holds only what you need. moin for your system, its checksums and its signature.

### Removed
- **moin.run's own files in the release**: The files of moin.run's server are gone from the release. They live in its image now. You never needed them.

### Upgrade
Nothing to do. `moin update`, then `moin update my-server` as always.

## v1.0.0-beta.46

November 30, 2026

**In short:** Your own watcher shows the same pages as moin cloud. It signs you in with a password page. And every page reads calmer.

### New
- **The same pages everywhere**: Your own watcher shows the same overview, server pages and alerts as moin cloud.
- **Sign in with a password**: Your own watcher asks for its password on a page. No user name. Sign out is in the bar.
- **Change a token**: The docs and `moin watcher token` say how, in four steps.

### Changed
- **A calm overview**: One row per server. One dot. "All good" or how many issues.
- **What needs you**: One line per server on the overview. The full list is on the server's page, each with what to do.
- **Shorter words**: Alerts, backups and restore checks read in short sentences.
- **Pages reload**: moin cloud's pages reload every minute, like the watcher's.

### Upgrade
`moin update`, then `moin update my-server`. Your own watcher: `moin update` on its machine, then `systemctl restart moin-watcher`.

## v1.0.0-beta.45

November 29, 2026

**In short:** `moin secure` keeps a running tunnel without asking, the download count on moin.run counts only moin itself, and the old address of moin.run is gone.

### Changed
- **Honest download count**: The number on moin.run counts downloads of moin itself, not of checksums and signatures. Our own updates count too.

### Fixed
- **`moin secure` with a tunnel**: A server that runs a Cloudflare Tunnel keeps it. moin no longer asks for a token.
- **Links in the release notes**: Links to the docs in the release notes on GitHub work again.

### Removed
- **The old address of moin.run**: It no longer sends you on. Use moin.run.

### Upgrade
`moin update`, then `moin update my-server`.

## v1.0.0-beta.44

November 29, 2026

**In short:** moin.run checks its own backup every day and mails the result, GitHub holds no key to it at all, and a compose file with an old `x-moin` block deploys like any other.

### Changed
- **moin.run checks its own backup**: Every day moin.run restores the newest copy of its database into a spare file, checks it, and mails the result. GitHub holds no key to it, not even one that only reads. [Shipping](/docs/shipping)
- **No special check for `x-moin`**: A compose file with an old `x-moin` block goes to Docker Compose like any other. Docker ignores the block.

### Upgrade
`moin update`, then `moin update my-server`.

## v1.0.0-beta.43

November 29, 2026

**In short:** moin.run now runs the way moin asks you to run your apps: GitHub only builds and signs, nothing outside holds a key to its server, and its own database is copied off the server.

### Changed
- **How moin.run goes live**: Only a signed release goes live on moin.run, rolled out by hand over SSH. GitHub tests, builds and signs it, and has no way into the server. [Shipping](/docs/shipping) (#214)
- **moin.run's database off its server**: moin.run streams its own database to a bucket of its own, and a weekly check restores the newest copy. [Shipping](/docs/shipping) (#213)

### Upgrade
`moin update`, then `moin update my-server`.

## v1.0.0-beta.42

November 29, 2026

**In short:** A cleaner terminal UI that shows moin cloud copies and wraps long warnings, the same server warnings in moin cloud and self-hosted watchers, more named knock ports, and a sidebar with an active table of contents on every docs page.

### New
- **Docs sidebar and table of contents**: Every docs page now has a sticky navigation sidebar on the left and an active "On this page" table of contents on the right, with matching slide-over drawers on phones and tablets.
- **Same warnings everywhere**: Unconfirmed or missing backup keys, open public SSH, and publicly published app ports now appear under Needs you in moin cloud and self-hosted watchers, matching the CLI and terminal UI.
- **More named knock ports**: `moin knocks` and the landing page now name HTTP / HTTPS (80, 443 on servers behind a tunnel or without public web ports), n8n (5678), ClickHouse (8123), Portainer (9443), SIP (5060), and WinRM (5985, 5986).

### Changed
- **Redesigned terminal UI**: `moin` now uses a borderless split layout with hairline dividers, a highlighted selection bar, a summary strip, full-width live logs, and floating modals that adapt to light and dark terminals.
- **Crashed vs. stopped**: Apps that stop on their own now say `crashed` across the CLI, terminal UI, and watcher pages; apps you stopped with `moin stop` stay muted `stopped` and never raise a warning.

### Fixed
- **moin cloud backups in the terminal UI**: The terminal UI now lists copies stored in moin cloud alongside bucket copies instead of showing `! no copy yet` on cloud-only servers, and points cloud restores to the `moin restore` command.
- **No cut-off warnings in the terminal UI**: Long warnings and error messages in the detail pane now wrap cleanly instead of clipping at the right edge.
- **Updated database list in the terminal UI**: Apps without a database now list all supported engines, including MySQL, MariaDB, MongoDB, ClickHouse, and Redis.
- **Docs samples**: Updated backup download formats and CLI output samples in the docs. (#186)

### Upgrade
`moin update`, then `moin update my-server`.

## v1.0.0-beta.41

November 28, 2026

**In short:** A clean first run: `moin update` updates the CLI again, `moin watcher connect` checks the watcher before it says ✓, and a server whose copies go to moin cloud confirms its key and says where its copies are.

### Changed
- **Watcher connect tries first**: `moin watcher connect my-server <url> <token>` sends a first report. A wrong token or an `http://` address on the internet is refused, and nothing is saved.
- **Where the copies go**: `moin bucket my-server` names your bucket and moin cloud, says when the daily check last restored every database, and shows your backup key also without a bucket. (#201)
- **Every app's backups**: `moin backups` outside an app's folder lists the backups of every app. With `-s my-server`, the apps of that server. `--json` is a list now, one entry per app, also for one app.
- **Stopped or crashed**: An app you stopped with `moin stop` is `stopped`, grey, with `moin start` under the table. An app that does not run without that is `crashed`, with its logs.
- **An image without compose.yml**: `moin deploy my-server --image …` in a repo without a `compose.yml` runs the image as the one service `web`, on the port it exposes. Nothing is built.
- **Secure checks your laptop first**: Without Tailscale on your laptop, moin does not offer to close public SSH after the first deploy. It says what to install.
- **Reached over the tailnet**: After `moin secure`, moin connects to the server at its tailnet address, with the name you gave it. A server you named by its address, like `root@203.0.113.7`, keeps working for every command.
- **Names keep their case**: An error that starts with a server, an app or a domain no longer capitalizes it.
- **Pushed or not**: The warning that a commit is not pushed comes only for a branch that tracks a remote.

### Fixed
- **moin update**: `moin update` downloads the new CLI again. It failed with `context canceled`.
- **No moin yet**: A command to a server without moin says so, and how to set it up, instead of `exit status 127`.
- **Keys with a passphrase**: A server that does not answer `moin` because your key is locked hints at `ssh-add`.
- **Follow an image without using up pulls**: `moin follow --image` asks the registry with HEAD, which Docker Hub does not count as a pull. (#187)
- **Port 80 taken**: A server with nginx, Apache or Caddy on port 80 says so before the proxy starts.
- **Docker's reason**: A step that fails gives Docker's last line, not `exit status 1` or the first line of a pull.
- **.env not in the commit**: `env_file: .env` with `.env` in `.gitignore` fails before anything starts, and says to send it with `moin env push`.
- **env push in the app's folder**: `moin env push prod.env` reads the file, for the app of the folder.
- **A watcher hint you can run**: Under the table, a server without a watcher shows `moin watcher connect my-server`, and the docs for your own.
- **Ports open to the internet**: The deploy and `moin` say when a service publishes a port past the proxy, without HTTPS, and how to close it.
- **Hints that work as printed**: The hints after `moin backups`, `moin restore` and `moin sql` carry `-s`, `--from` and `--key` as you ran them.
- **A name that is no server**: `moin update my-server` before it is in your list says to add it with `moin servers add`.
- **A folder that is no app name**: `moin deploy` in a folder like `My_App` says to name the app with `--app`.
- **An unknown catalog app**: `moin deploy my-server --catalog …` with a name the catalog does not have stops before anything is sent.
- **Scripts and agents**: `moin watcher connect my-server` off a terminal stops at once when the laptop is not signed in, instead of waiting 10 minutes.
- **An older server**: A server that does not know a command or flag of a newer CLI says to run `moin update my-server`.
- **No moin backup without a bucket**: `moin backup` on a server without a bucket names the server and says where its scheduled copies go.
- **Restore from a gone server**: A copy of another server, restored without your key, names the exact command that opens it, with `-s`, `--from` and `--key`. The docs of moin cloud name `--key` too.
- **Env before a failed first deploy**: The `moin env push` a failed first deploy names finds the server, without `-s`.
- **Rollback in scripts**: `moin rollback my-app -y` goes back to the release before.
- **Empty logs**: `moin logs my-app` of an app without lines says so.
- **Exec on a stopped app**: `moin exec my-app` on an app you stopped says to start it.
- **Unlock on a laptop**: `moin unlock` on your laptop says it runs on the server, in your provider's web console.
- **A watcher without a config**: `moin watcher run` without one says to make it with `moin watcher token`.
- **The IP for your DNS**: `moin domains add` names the address of the A record, and of the AAAA record.
- **Tunnel off without a tunnel**: `moin secure my-server --tunnel off` on a server without a tunnel changes nothing.
- **One way to allow a mount**: A refused mount of a folder of the server names `mounts:` once, or `server_access` for everything.
- **A catalog version that does not exist**: `moin update umami --version …` that does not come up says the version before keeps running, and why.
- **1 app**: `moin servers add` says `1 app`, not `1 apps`.

### Upgrade
`curl -fsSL https://moin.run/cli.sh | sh`, then `moin update my-server`. The `moin update` of beta.38 to beta.40 can't update the CLI.

## v1.0.0-beta.40

November 28, 2026

**In short:** `moin secure` works on servers that only Tailscale SSH serves, a port published on loopback no longer shows as open, and a short server name finds the saved `user@` one.

### Fixed
- **Secure with Tailscale SSH**: `moin secure my-server` closes the ports on a server whose SSH only Tailscale SSH serves. What counts is that a new SSH session over Tailscale works.
- **No false port 22 warning**: After `moin secure`, moin checks port 22 on the server's public address, not on the tailnet. A name that already goes over Tailscale gets no `~/.ssh/config` hint.
- **Loopback ports**: An app published on `127.0.0.1` or `::1` no longer shows as open to the internet. Only the server itself reaches it.
- **Short server names**: `moin update my-server` and every other command that takes a server find the saved `root@my-server`, when it is the only one with that name.

### Upgrade
`curl -fsSL https://moin.run/cli.sh | sh`, then `moin update my-server`.

## v1.0.0-beta.39

November 28, 2026

**In short:** Every database a catalog app needs is backed up now (MySQL, MariaDB, MongoDB, ClickHouse, Redis), a new page adds up the subscriptions you can cancel, and what beta.38 lost is back: env before the first deploy, `moin compose`, the app password, `moin sql`, deploy logs and more.

### New
- **Kill your SaaS subscriptions**: [A new page](/kill-your-saas-subscriptions) adds up what you pay for Slack, Notion, Zapier and more, and gives the one command that puts an app you host yourself for each on your server.
- **MySQL and MariaDB backups**: moin finds a `mysql` or `mariadb` service in your `compose.yml` and backs it up like Postgres: encrypted copies, the daily restore check, restore and undo.
- **MongoDB backups**: moin finds a `mongo` service in your `compose.yml` and backs up every database in it, with the same check, restore and undo.
- **ClickHouse backups**: moin finds a `clickhouse` service in your `compose.yml`, like the one of Plausible, and backs up every database in it. No disk to set up.
- **Redis and Valkey backups**: A `redis` or `valkey` service with a volume at `/data` keeps data, so moin backs it up. One without is a cache, and `moin backups` says `cache, not backed up`.
- **New catalog apps**: Rallly, Chatwoot, GlitchTip, DocuSeal and Infisical start with one command, with their databases backed up.
- **A password for an app**: `moin password my-app` makes every visitor type a user and a password, on every address of the app. `moin password off my-app` lets everyone in again. (#180)
- **Look at your data**: `moin sql my-app "SELECT …"` shows the rows of the app's SQLite, Postgres, MySQL or MariaDB database, and `--tables` its tables. It only reads. (#180)
- **Change your data with a way back**: `moin sql my-app "UPDATE …" --write` shows the statement, asks, takes a copy and runs it in one transaction. `moin restore my-app --to before-sql` undoes it. (#180)
- **Env before the first deploy**: `moin env set my-app DATABASE_URL -s my-server` works before the app ever ran, so its first deploy starts with it. (#180)
- **Env from scripts**: `moin env set my-app API_KEY` reads the value from a hidden prompt or stdin, never the command line. `moin env push my-app prod.env` lists the names that change and asks first. (#180)
- **See the compose file**: `moin compose my-app > compose.yml` saves the file moin runs, without your env values, to run the app anywhere. `C` in the terminal UI shows it. (#180)
- **Every deploy and its log**: `moin deploys my-app` lists each deploy: from where, which commit or image, failed or not, how long it took. `moin deploys my-app v12` prints its log, also of a deploy nobody watched. A failed automatic deploy's alert names that command, and `moin rollback` shows the commit of each release. (#180)
- **Download a backup**: `moin backup download my-app` brings the newest copy to your laptop as a plain database file. Your backup key opens it there. No link is made. (#180)
- **Backup schedule from the CLI**: `moin backups my-app --every 15m --keep 30d` sets how often an app is copied and how long each copy stays. `-s my-server` without an app sets the server's. `moin backups my-app` shows it. (#180)
- **Sessions in moin cloud**: Settings lists every browser and CLI signed in to your account, with when each was last used. Sign out one, or all. `moin watcher logout` signs this laptop out. (#180)
- **Domains for other services**: `moin domains add my-app api.example.com --service api` sends a domain to another service of your `compose.yml`, on its own port. `moin domains` shows which service each one reaches. (#180)
- **A catalog app with its domain**: `moin deploy my-server --catalog umami --domain stats.example.com` starts the app with its domain, so it knows its own address. A domain added later becomes its address too. (#180)
- **Update a catalog app**: `moin update umami` takes a copy, then starts the newest images of its version. `--version 2.15.1` picks one. `moin apps` shows the version. (#180)
- **Signed webhooks**: `moin alerts add my-server webhook --url …` prints a secret. Every post carries `X-Moin-Signature`, and an `event` field says what it is about. A webhook added before stays unsigned: remove it and add it again. (#180)
- **The server's own problems on the watcher**: A disk almost full or an app that keeps crashing shows under "Needs you" on your watcher and on moin cloud, not only in the alert. (#180)
- **Remove an app**: `moin apps rm my-app` removes it after you say yes. Its volumes and copies stay. (#180)
- **A server without apps**: `moin servers add my-server` sets moin up on a server with no app, for the firewall, the knocks and the reports. `moin secure my-server` there closes every port and asks for no tunnel.

### Changed
- **The proxy starts again once**: The first deploy or restart on a server after the update starts its proxy again, so it can read app passwords. Its apps do not answer for a few seconds. (#180)
- **80 and 443 wait for an app**: A server without apps starts no proxy, and moin's firewall keeps ports 80 and 443 closed. The first deploy opens them.

### Fixed
- **www goes to your domain**: An app with `example.com` and `www.example.com` sends www to `example.com` again, for good. The path and the query stay.
- **Stopped on purpose**: An app you stopped with `moin stop` shows grey on the watcher and on moin cloud, not as a problem. (#180)
- **Logs fill no disk**: Each service keeps three log files of 10 MB at most, from its next deploy or restart. (#180)
- **http to https behind a Cloudflare Tunnel**: A visitor on `http://` goes to `https://`, with the path and the query. (#180)
- **No false alarms behind a tunnel**: A server behind a Cloudflare Tunnel no longer reports the instant addresses of its apps, which nobody can reach there. So the watcher stops mailing that they are down.
- **Back to moin cloud**: The header of the site shows `Sign in` next to `Get started`. Signed in, it shows `moin cloud` instead, a link to your workspace.
- **No bucket warning with moin cloud**: A server whose copies go to moin cloud no longer says "no bucket yet", and never asks for one. (#180)
- **No maintenance databases**: Postgres's own `postgres`, `template0` and `template1` are not backed up as a second database of the app. (#180)
- **Connect adds the server**: `moin watcher connect my-server` on a laptop that never deployed there adds the server, so `moin watcher` shows it. (#180)

### Upgrade
`curl -fsSL https://moin.run/cli.sh | sh`, then `moin update my-server`. The proxy restarts once, for a few seconds. Then `moin restart my-app` for an app with both domains.

## v1.0.0-beta.38

November 28, 2026

**In short:** moin runs without a hub now: you deploy over your own SSH, public SSH closes after the first deploy, and every backup is encrypted, checked every day and kept where a hacked server can't delete it.

### Why
The hub was the one place every server trusted. Whoever took it over could reach every server behind it. Now commands go one way: from your laptop to your server, over SSH, with your key. Reports go one way: from your server to a watcher. Nothing in between holds a key. The story: [Why I deleted the hub](https://axeladrian.com/blog/why-i-deleted-the-hub).

### New
- **Deploy over SSH**: `moin deploy my-server` sends the committed code of this folder to your server, and the server builds it. If `ssh my-server` works, it works. (#171)
- **Set up by the first deploy**: The first `moin deploy my-server` installs Docker and moin on the server, after you say yes.
- **Live without DNS**: The first deploy ends in an HTTPS address, like `https://my-app.203-0-113-7.sslip.io`.
- **Deploys you can read**: One line per step, with its time. A failure keeps the lines that say why.
- **One command for everything**: `moin` shows every server you deployed to, its apps and what needs you, with the command that settles it.
- **A terminal app**: On a terminal, `moin` opens three live tabs: Apps, Servers and Backups. Logs, restart, rollback, a copy and a restore are a key away.
- **Typos get a hint**: A mistyped command suggests the one you meant.
- **Public SSH closes**: After the first deploy, moin asks to close port 22. Enter says yes. From then on, SSH goes over Tailscale.
- **No lockout**: Port 22 closes only once a new SSH session over Tailscale works. If the next one fails, the server opens port 22 again within 2 minutes.
- **`moin unlock`**: Locked out anyway? Type it in your provider's web console. Port 22 opens again.
- **`moin secure`**: A firewall for every other port, and the web through a Cloudflare Tunnel. No public TCP port is left.
- **Knocks**: Once public SSH is closed, `moin knocks` shows what the firewall dropped, by port.
- **The team is SSH keys**: `moin keys add my-server anna.pub` lets Anna in. `moin keys rm my-server anna@laptop` takes her out.
- **Images from your registry**: `moin deploy my-server --image ghcr.io/you/my-app:1.4` makes the server pull the image your CI built.
- **Deploy after your tests pass**: `moin follow my-app --image ghcr.io/you/my-app:main` deploys each new image your CI pushes under that tag. CI needs no key to your server.
- **Follow a branch**: `moin follow my-app --branch main` deploys each new commit, read with a deploy key the server makes.
- **Private registries**: `moin registry set my-server ghcr.io you` logs the server in. The token is asked, and stays on the server.
- **Encrypted backups**: Every copy is encrypted on the server before it leaves, for the server's key and for yours.
- **Checked every day**: Once a day, the server restores a fresh copy into a throwaway database before it uploads it. A copy that does not restore is an alert.
- **Your backup key**: `moin bucket set my-server` shows it once. `moin bucket confirm my-server` proves it by opening a copy on your laptop.
- **Is your bucket locked?**: `moin bucket set my-server` and `moin bucket my-server` check whether a hacked server could delete your copies. The docs show how to lock R2, AWS S3, Backblaze B2 and MinIO.
- **Restore when the server is gone**: On a new server, `moin restore my-app --from my-server --to <copy> --key` brings the copy back with your key.
- **Alerts. Set once.**: `moin alerts add my-server telegram --token … --chat-id …`. A failed backup or restore check, a crashing app or a full disk goes to Telegram, Slack, Discord or a webhook.
- **Alerts by email**: `moin alerts add my-server email --to ada@example.com --smtp smtp.example.com:587 --user alerts@example.com` sends them through your own SMTP server. The password is asked, never a flag.
- **Every watcher alerts there too**: The server tells its watchers where its alerts go. A silent server or a domain down from outside reaches the same places.
- **Your own watcher**: `moin watcher run`, on another machine. It alerts when a server goes silent, or a domain is down from outside.
- **moin cloud**: The watcher we run for you, with alerts by mail too. `moin watcher connect my-server` signs you in the first time. `moin watcher` shows your plan and the days left of the trial. 30 days free from the first report, then $7 a month or $49 a year. (#174)
- **A copy nobody can delete**: moin cloud keeps a copy of each database, at most one an hour, each for 14 days. Your server can add one, never delete one.
- **Copies from day one**: During the trial with 5 GB. With a subscription or the free year with 50 GB.
- **All copies in one list**: `moin backups my-app` shows the bucket's copies and moin cloud's in one table. `moin restore my-app` puts back either.
- **moin cloud on the web**: [moin cloud](/docs/cloud) shows what needs you, your servers, the alerts, the copies, the last restore checks and your plan. It can't command a server.
- **Security. Side by side.**: Each comparison on [moin.run/compare](/compare) has a Security group: who can command the server, the open ports, what one break-in reaches. Every answer has its source.

### Changed
- **Nobody else can command your server**: Only who has SSH to it as root. Not a watcher, not moin cloud, not us.
- **Code comes from your laptop**: A deploy sends your committed code over SSH, not from GitHub. `--image my-app:dev` sends a local image instead.
- **A local image stays yours**: The server pulls it from the registry only when the registry has the very same image. Otherwise it goes over SSH.
- **The catalog over SSH**: `moin catalog` lists the open source apps. `moin deploy my-server --catalog umami` deploys one.
- **Your server never updates by itself**: `moin update my-server` puts your CLI's version on it, signed and checked. The CLI says once a day when a new release is out.
- **Settings live on the server**: The bucket, the alerts, the watchers and the backup schedule are in `/etc/moin/config.yml`, for root only.
- **A failed copy stops the deploy**: moin copies the databases right before a deploy. If that fails, the deploy stops. `moin deploy --no-copy` goes on without it.
- **A more open license**: moin stays open source, under a license that allows more. [What it allows](/docs/faq#is-moin-open-source)

### Removed
- **The hosted hub**: moin.run no longer runs your servers. moin cloud watches them, and holds no key.
- **Self-hosting a hub**: There is nothing to host. Run your own watcher with `moin watcher run`.
- **The web app that ran your servers**: The CLI is the interface. `moin` shows everything.
- **The API and the MCP server**: Scripts and AI agents use the CLI, with `--json`.
- **`moin cloud …`**: Use `moin watcher connect`, `moin watcher`, `moin backups` and `moin restore`.
- **Passkeys and teams and roles**: Whoever has SSH to the server is the team. `moin keys add my-server anna.pub`.
- **`moin login` and CI tokens and the GitHub App**: Deploy from your laptop, or let the server follow a branch or a tag with `moin follow`.
- **The old terminal UI**: `moin` opens the new one.
- **The data grid and the SQL editor and metrics**: `moin exec my-app -- psql`.
- **The app password**: `moin password` is gone. Use the app's own sign-in, or Cloudflare Access in front of it.
- **The rules file**: `/etc/moin/rules` is gone. Nobody but SSH can command a server, so there is nothing to narrow.
- **Updates by themselves**: A daemon no longer updates itself. Run `moin update my-server`.
- **moin UI and moin next**: `/ui` and `/next` are gone.

### Upgrade
Read all steps first. Your apps and their data stay. Domains, the bucket and the alerts lived in the hub. You set them again.

1. On every laptop: `curl -fsSL https://moin.run/cli.sh | sh`.
2. On each server, once: `ssh -t my-server moin daemon uninstall`. The apps keep running, with their data. An old tunnel: `ssh my-server docker rm -f moin-cloudflared`. An old firewall: `ssh my-server nft delete table inet moin`.
3. The app password is gone. An app behind it is public after the next step. Give it a sign-in of its own, or put Cloudflare Access in front of it.
4. In each app's folder: `moin deploy my-server`. It takes the app over, with its data and env. The web pauses for a few seconds. Another folder name: add `--app <name>`. A catalog app: `moin deploy my-server --catalog umami`.
5. Right after it, add your domains again: `moin domains add my-app my-app.example.com`. Until then only the instant address answers.
6. Set the rest again: `moin bucket set my-server`, `moin alerts add my-server …`, and `moin secure my-server` for the tunnel and the firewall. Your old copies stay in the bucket, unlisted: plain `.db.gz` and `.dump` files in a folder named by a long ID. Delete it once the new copies cover you.
7. moin cloud: `moin watcher connect my-server` with the same mail. Your plan comes with you. Early backers keep their free year.
8. CI that deployed through the hub: remove that step, then `moin follow my-app --branch main`.
9. A self-hosted hub: in `/opt/moin`, `docker compose down --rmi all`, then `rm -rf /opt/moin /var/lib/moin-hub /etc/moin-hub /etc/moin/rules`.

## v1.0.0-beta.37

November 26, 2026

**In short:** beta.36 did not start on a hub with people signed in. This fixes it, and an update now tries the new hub on a copy of your database before it replaces the running one.

### New
- **Every update tries first**: `update.sh` starts the new hub once on a copy of your database, with your settings. If that fails, it says why and stops. The running hub stays. (#159)
- **Install your way**: One server stays the default. `--hub-only` runs the hub on its own server, with HTTPS from Caddy. Add `--tunnel-token` for a Cloudflare Tunnel and no open port, or `--no-proxy` for your own proxy. (#161)

### Changed
- **One settings file**: A self-hosted hub keeps its settings in `/opt/moin/.env`, next to its compose files. The domain is written once, as `DOMAIN`. One line, `COMPOSE_FILE`, says which way it runs. (#161)
- **The tunnel gets only its token**: `cloudflared` no longer sees the hub's other settings. (#161)

### Fixed
- **beta.36 starts on every hub**: A change to the database stopped the hub when someone was signed in. It runs now, and keeps everyone signed in. (#158)

### Removed
- **Update now**: A self-hosted hub no longer updates itself from the web, `moin update` or the MCP tool `update_hub`. It shows what is new and the command. Run `sh /opt/moin/update.sh` on the server. The hub never gets Docker, not even to update itself. (#160)
- **Settings from 1Password in `update.sh`**: `env.tpl` and `op-token` are no longer filled. Write your settings into `/opt/moin/.env`. (#161)

### Upgrade
Self-hosted, once: move your settings to `/opt/moin/.env` and fetch the new files. Your daemons update by themselves.

## v1.0.0-beta.36

November 26, 2026

**In short:** Name your passkeys, confirm it's you without signing out, and catalog apps get back a secret that beta.35 left behind.

### New
- **Name your passkeys**: Name one right when you add it, or rename it later under **Settings**, **Account**, **Security**. moin suggests the name of your password manager. (#154)
- **Confirm it's you**: Adding a passkey, more rights or a new connection asks you to confirm, and you stay signed in. With a passkey you confirm with it. Without one, a sign-in or GitHub from the last five minutes counts. (#156)

### Changed
- **Passkeys carry the hub's domain**: Your password manager files them under `moin.run`, or your own hub's domain. (#154)
- **A hub update tries the new hub first**: It starts the new hub once with your settings. If one is missing or wrong, it says why, and the running hub stays. (#151)

### Fixed
- **A missing registry login shows under Needs you**: When the app's server has no login for the registry of its image, the overview says so before the next deploy stops. (#153)
- **Catalog apps keep every secret**: beta.35 could leave out a secret of a catalog app, like Umami's `APP_SECRET`. The daemon now takes it back from the running app. (#150)
- **Backups checked today**: The overview counts only backups that run. A stopped backup is not checked. (#152)
- **Compose file of an older deploy**: moin says to deploy again, instead of pointing at an empty log. (#152)

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. Your daemons update by themselves. Coming from beta.34, read the Upgrade steps of beta.35 first.

## v1.0.0-beta.35

November 26, 2026

**In short:** Your secrets live only on your server, every login gets the rights you pick, and hosted moin costs $7 a month.

### Why
Someone who breaks into a hub should find nothing worth stealing. This release moves every secret value to your server, gives every login its own rights, and writes every request of the hub into your server's journal. Some changes break old setups, so read the Upgrade steps first.

### New
- **Passkeys**: Sign in with one. Add it under **Settings**, **Account**, **Security**. (#111)
- **Connections**: `moin login`, the TUI and AI agents sign in in the browser. You pick what each may do: read, deploy, secrets and data, delete, servers. More rights need your passkey. See and remove them under **Settings**, **Connections**. (#135)
- **AI agents sign in in the browser**: Add `https://moin.run/mcp` in Claude, Claude Code, Cursor or ChatGPT. The browser opens, you pick the rights. No token to copy. (#140)
- **CI tokens**: For scripts and CI. Each has its own rights, for one app or all. (#135)
- **See the compose file**: Every app shows the compose file moin runs, with the proxy and without your secret values. Save it, put a `.env` next to it, run it anywhere. Web, `moin compose`, API and MCP. (#131)
- **One password per app**: One switch guards the app's domains and its instant address. New apps start with it on. (#129)
- **Uptime per domain**: Each domain is watched on its own. Down after 3 failed visits, up after 3 answers. (#115)
- **Your server's journal**: Every request of the hub, and what came of it, in `journalctl -u moin-daemon`. Never a secret value. (#134)
- **The rules. Written down.**: A new server gets `/etc/moin/rules` with every rule and its value. (#137)
- **GitHub App in one click**: A self-hosted hub creates its GitHub App with one button. (#138)
- **A blog**: Guides on servers, backups and deploys at `/blog`. (#128)

### Changed
- **$7 a month or $49 a year**: Hosted moin, everything unlimited. The 30 free days start when your first server connects, not at sign-up. (#132)
- **Sign in with GitHub or a passkey**: Passwords and sign-in links are gone. Everyone signs in once more. (#110)
- **Secrets live on your server**: Env values, catalog passwords, bucket keys and registry logins stay on your server. The hub sets them and never reads them. Setting one needs the server online. (#112, #113, #123, #130)
- **compose.yml is plain Docker**: Domains, the password and backups are set in moin only. A compose file with an `x-moin` block stops the deploy and says why. moin finds the port in `ports`, `expose`, `PORT`, then the Dockerfile's `EXPOSE`. (#124)
- **The instant address follows the password**: An app with a domain and no password of its own no longer guards its instant address. Turn on the password to guard it. (#129)
- **A domain is unique per app**: Two apps may use the same domain. (#125)
- **Code comes from GitHub or an image or the catalog**: `moin deploy` deploys the pushed commit. Your server fetches code only from GitHub, over HTTPS. (#106, #107)
- **A rollback keeps today's settings**: It runs the old code with today's env, domains and password. (#130)
- **Only what a normal app needs**: `privileged`, the Docker socket or a folder of the server are refused unless `/etc/moin/rules` allows them. (#96)
- **Personal tokens are CI tokens**: Read stays read. Read and write becomes read, deploy and secrets, without delete and servers. (#135)
- **Reading data needs "secrets and data"**: Database rows, SQL and backup downloads. Changing rows also needs delete. `exec` needs deploy, secrets and delete. (#135)
- **121 API requests a minute**: Per connection or CI token. More get "try again in N seconds". (#139)
- **Deploy every push is on by default**: In the API and MCP too, unless the app has a deploy hook.
- **Servers with rules update too**: Like any other server. (#102)
- **A CLI that is too old says so**: The hub answers it with the command that updates it. (#148)

### Fixed
- **1 update**: The TUI says "1 update", not "1 updates". (#93)

### Removed
- **Passwords and sign-in links and password reset**: Use GitHub or a passkey. (#110)
- **`x-moin`**: Set domains, the password and backups in moin. Use Docker's `expose` and `healthcheck`. (#124)
- **Folder uploads**: `moin deploy --dir` is gone. Push to GitHub, or deploy an image. (#106)
- **Reading env values**: `moin env --show`, `moin env pull`, `moin run` and MCP `get_env` are gone. Values are write-only. (#112)
- **The instant password**: The app has one password now. (#129)
- **`moin protect`**: Now `moin password <app>` and `moin password off <app>`. API `/apps/{app}/password`, MCP `set_password` and `remove_password`. `POST /apps` answers `{app, password}`. (#144)
- **MCP aliases**: `name` for app and server is gone. `remove_bucket`, `set_default_bucket` and `set_bucket_key` take `name`.
- **`GITHUB_CLIENT_ID` and `GITHUB_CLIENT_SECRET` and `API_URL`**: A self-hosted hub signs in through its one GitHub App. (#110)

### Upgrade

Read all steps first.

1. Self-hosted, before you update: a GitHub App you made by hand needs the account permission **Email addresses: Read** and the callback URL `https://<your hub>/auth/github/callback`.
2. Update. Self-hosted: **Update now**, or `sh update.sh`, then `chmod 700 /var/lib/moin-hub`. Your daemons update by themselves and keep the env values of every app. Check each app once with `moin env <app>`.
3. A server with `/etc/moin/rules` updates once by hand, as root: `curl -fsSL https://<your hub>/download/moin-linux-amd64 -o /usr/local/bin/moin.new && chmod 755 /usr/local/bin/moin.new && mv /usr/local/bin/moin.new /usr/local/bin/moin && systemctl restart moin-daemon` (`arm64` on ARM).
4. Update the CLI on every computer: `curl -fsSL https://moin.run/cli.sh | sh`. Then `moin login`.
5. Enter bucket keys and registry logins once more: **Backups**, or `moin buckets key <name> --server <server>`. Backups pause until you do.
6. Remove the `x-moin` block from each compose.yml and move its port to `expose`. moin already took over its domains.
7. Give CI tokens the rights they now miss under **Settings**, **Connections**: delete to remove apps or run `moin exec`, servers to manage servers.
8. An app guarded only by the instant password asks for a new one after its next restart: `moin password off <app>`, then `moin password <app>`.
9. Self-hosted: once all works, delete the hub's database copies from before this update (`backup-before-*.db` in `/var/lib/moin-hub`, and older hub backups). They still hold the old secrets.

## v1.0.0-beta.34

November 19, 2026

**In short:** A safer moin. Daemons install only signed releases, and an app's env vars reach only the app.

### New
- **The way to a live app**: Your first visit shows the steps from a server to an app that answers. (#91)

### Changed
- **Signed daemon updates**: Your daemons take each update straight from the GitHub release and check its signature first. Someone who takes over a hub cannot hand them anything else. Your servers need to reach `github.com` to update. (#94)

### Fixed
- **An app's env cannot steer Docker**: Env vars reach your app and nothing else. Before, one like `DOCKER_CONFIG` could make Docker run a program from the app's code. (#98)

### Upgrade

Self-hosted: **Update now**, or `sh update.sh`. CLI: `curl -fsSL https://moin.run/cli.sh | sh`. Your daemons update by themselves.

## v1.0.0-beta.33

November 16, 2026

**In short:** Changing SSH or the firewall saves right away, and a mismatch says what is wrong.

### Changed
- **Clear words when the server differs**: A red line says it, for example "SSH on the server is Off. moin says Everyone. Pick the one you want."
- **Each line says what it is about**: SSH names port 22. Web names ports 80 and 443. The firewall names nftables.

### Fixed
- **Saving security is fast again**: Changing SSH or the firewall no longer waits on Cloudflare. It took up to 11 seconds and sometimes failed with red DNS errors.

### Upgrade

Self-hosted: **Update now**, or `sh update.sh`. CLI: `curl -fsSL https://moin.run/cli.sh | sh`. Your daemons update by themselves.

## v1.0.0-beta.32

November 16, 2026

**In short:** Security that tells the truth and keeps itself. Your keys in one place.

### New
- **Integrations in Settings**: GitHub, Cloudflare and Tailscale on one page. A new key replaces the old one, without disconnecting. (#81)
- **Security that tells the truth**: Each line shows what really is on the server. When it differs from what you set, it says both. (#82)
- **moin keeps it**: The daemon looks every five minutes and puts back what drifted. Each fix is in the activity. (#82)
- **SSH off**: A third choice next to Everyone and Only through Tailscale. Port 22 closes.
- **Hub backup in Settings**: Admins see whether the hub's own database is backed up, and when the last copy landed. (#84)

### Changed
- **Web and SSH and Firewall in plain words**: Each line says in one sentence what it is. Visitors is now Web.
- **SSH and the firewall always work**: Without Cloudflare or Tailscale too. Only the tunnel and SSH through Tailscale need them.
- **Hosted moin is for businesses**: Subscribe asks you to confirm you subscribe as a business. (#83)
- **Settings. GitHub is now Settings and Integrations.**: Same place, with Cloudflare and Tailscale next to it.
- **API: `ssh` replaces `ssh_tailscale`**: It takes `everyone`, `tailscale` or `off`.
- **CLI: `--ssh everyone` replaces `--ssh open`**: And `--ssh off` is new.

### Fixed
- **The firewall says when nftables is missing**: The line names the package to install. moin turns the firewall on by itself once it is there.

### Upgrade

Self-hosted: **Update now**, or `sh update.sh`. CLI: `curl -fsSL https://moin.run/cli.sh | sh`. Your daemons update by themselves. Scripts send `ssh` instead of `ssh_tailscale`, and `--ssh everyone` instead of `--ssh open`.

## v1.0.0-beta.31

November 15, 2026

**In short:** Pages load faster and never show old styles after an update.

### Changed
- **Faster pages**: The web loads one stylesheet and one script instead of about fifty files.

### Fixed
- **No old styles after an update**: After a release, some pages showed old styles for hours, like a gray square instead of an icon. Every file now carries the version in its address, so browsers and CDNs always load the new one.

### Upgrade

Self-hosted: **Update now**, or `sh update.sh`. CLI: `curl -fsSL https://moin.run/cli.sh | sh`. Your daemons update by themselves.

## v1.0.0-beta.30

November 15, 2026

**In short:** Clearer apps. See where an app deploys from, find registries and IDs, and see only the databases that exist.

### New
- **Deploy from**: One card on the Deploys tab: Folder, GitHub or CI. A green dot shows the one in use. `moin apps <app>` shows it too, the API and MCP call it `deploy_from`.
- **Registries in the workspace**: Settings, Registries, right under Bucket.
- **IDs to copy**: The workspace, each app and each server show their ID at the end of their settings.

### Changed
- **One place at a time**: Linking a repo turns the deploy hook off. Turning the hook on unlinks the repo. moin asks first, `--yes` skips it.
- **Domains from compose.yml everywhere**: The app overview, the API, the CLI and MCP list them.
- **`moin hook` links the docs**: A full link to the CI workflow, on your hub.

### Fixed
- **Deploy hooks after a restart**: A restart no longer stops the hook from deploying new tags.
- **Deleted databases leave the list**: At the next deploy or restart. Their copies stay in your bucket.

### Upgrade

Self-hosted: **Update now**, or `sh update.sh`. CLI: `curl -fsSL https://moin.run/cli.sh | sh`. Your daemons update by themselves.

## v1.0.0-beta.29

November 15, 2026

**In short:** Safer deploy hooks. A leaked hook URL can only ship new versions of your own image.

### Changed
- **Deploy hooks deploy only new tags**: A hook deploys new tags of the image running now. Another image gets `422`. Any registry works, Docker Hub too. **Deploy from CI** and `moin hook` show the image. (#70)
- **First image by hand**: An app that runs from its repo needs one image deploy by hand. Then the hook takes over. To change the image, deploy the new one by hand. The hook follows, its URL stays. (#70)
- **A calmer Deploy from CI**: One line says what runs. A new hook shows in one box, with a link to add it to your CI. (#70)

### Upgrade

Self-hosted: **Update now**, or `sh update.sh`. CLI: `curl -fsSL https://moin.run/cli.sh | sh`. Your daemons update by themselves.

## v1.0.0-beta.28

November 15, 2026

**In short:** Updates you can trust. The daemon does its own steps. Your hub shows the notes first.

### New
- **Daemon updates do their own steps**: Some updates need something first, like stopping the apps that use SQLite. moin does it. You never do a step by hand. If a step fails, moin puts everything back and alerts you with `server.daemon_update_failed`. (#58)
- **Read the notes before you update**: On a self-hosted hub, **Update now** shows the whole release notes first. So do `moin update` and MCP. (#58)
- **How moin ships**: One page says how a change reaches your server. Pull requests, deploys, releases, images and daemon updates. See `/docs/reference/shipping`.
- **What the daemon does**: How moin works now says who talks to whom and what the daemon may do on your server.
- **The catalog in the search**: An empty search shows the catalog. Settings and the search link to the source code.

### Changed
- **`latest` is the newest release**: Like `stable`. A pull without a tag never gets work in between.
- **`update_hub` asks first**: The MCP tool shows the notes. It updates only with `confirm`.
- **Settings say Version**: The row that opens the changelog is called **Version**.

### Upgrade

Self-hosted: **Update now**, or `sh update.sh`. CLI: `curl -fsSL https://moin.run/cli.sh | sh`. Your daemons update by themselves.

## v1.0.0-beta.27

November 10, 2026

**In short:** moin has a new face. Our own UI. No Tailwind. Yours to copy.

### New
- **moin UI**: Our own UI kit. Native HTML, CSS and JS. No build step. Copy it into your project. See `/ui`.
- **moin next**: What grows next to deploys. Highly experimental. See `/next`.
- **A real roadmap**: Now. Soon. Later. All on one page at `/roadmap`.
- **Search finds moin UI**: Components and blocks show up in the site search.

### Changed
- **Every page is new**: Rebuilt on moin UI. Softer corners. No more pills. One look everywhere.
- **The home page reads faster**: Fewer sections. One bento for what moin does.
- **The changelog is a timeline**: Each version in one line. The notes one click away.

### Fixed
- **Switches tell the truth**: A change that is refused or fails goes back to what is saved. The back button shows the real state too. (#49)
- **GitHub sign-in says what went wrong**: A failed sign-in shows one clear line. The email field stays clean.
- **Select lists work with the keyboard in Safari**: The arrow keys move. The list stays open.

### Upgrade

Self-hosted: **Update now**, or `sh update.sh`. CLI: `curl -fsSL https://moin.run/cli.sh | sh`.

## v1.0.0-beta.26

November 9, 2026

**In short:** A new web app and simple backups; stop apps that use SQLite before you update.

### New
- **A new web app**: Grouped lists, one row of tabs per app, and pages that load whole and fast. Light and dark. Built from moin's own parts.
- **One search everywhere**: Press `⌘K` or `/`. The same box opens in the web and in the terminal UI.
- **Backups on your schedule**: moin copies every SQLite and Postgres database to your own bucket. Pick every 15 minutes, hourly or daily. Keep each copy for 1, 3, 7 or 30 days.
- **A daily check**: moin restores the newest copy into a throwaway database and reads all of it.
- **Undo a restore**: A restore keeps the database as it was. One step puts it back.
- **Download a copy**: Get the full database as one file. On the web, with `moin backup download`, or in the terminal UI.
- **New databases are found by themselves**: moin looks again every hour. A SQLite file created long after a deploy gets backed up too.
- **Red when moin can't back something up**: MySQL, MongoDB and a Postgres in an unknown image show in red. They no longer look safe.
- **`backups` in x-moin**: Set `every` and `keep` in `compose.yml`.
- **What happens when**: A new page says what moin does when a server restarts, a bucket is gone or a copy is broken. We tried each case on real servers.
- **Rename an app**: Do it in the app's Settings, with `moin apps rename` or through the API. Its data and backups stay. (#17)
- **Short links**: Links are plain names you can read, like `/app/acme/apps/my-app`. Links inside moin follow a rename. An old bookmark shows "not found".
- **Compare moin**: Each page at `/compare/<name>` shows moin next to Coolify, Dokploy, Kamal, Railway, Render, Fly.io or Heroku, fact by fact.
- **Charts of your own**: Server and app metrics, drawn by the server.
- **The catalog has its own place**: Find it at `/catalog`. Each app shows its logo, its source and its versions.
- **Pin apps**: Pinned apps come first.

### Changed
- **The agent is now the daemon. The control plane is now the hub.**: The new names are in every command, page and file. An update moves a server over by itself.
- **`moin deploy` asks before it creates an app**: A typo no longer makes a new app. Scripts pass `--yes`.
- **A setting in compose.yml is locked in moin**: Domains, backups, the instant address and a required password show **from compose.yml**. Change them only there.
- **Saving never restarts an app**: A changed env var, domain or password waits. The top of the app page says how many wait.
- **Restores never change your data in place**: moin builds the restored database next to the live one. Then it switches in one step.
- **A big database gets the time it needs**: A copy runs as long as data moves.
- **A database over 1 GB gets no extra copy before each data edit**: The newest scheduled copy is the way back. Deploys still take a copy first.
- **One word per thing**: The web, CLI, terminal UI, API and MCP say the same words. Old names are gone, with no aliases and no redirects.
- **The docs**: Short pages in plain words, and one overview of every way to deploy.

### Fixed
- **A bucket that is gone**: The backup list says so within seconds. `moin deploy` names the bucket, not the hub.
- **A restart in the middle of a deploy**: The app comes back by itself. The deploy ends as soon as the server is back. It no longer blocks the app for 30 minutes.
- **A failed daily check**: The backup shows red everywhere, not green next to a broken copy.
- **A full disk no longer starts a restore**: moin checks the room against the size noted on the copy.
- **A lost connection during a restore**: moin says it cannot tell. It no longer says "nothing changed".
- **A broken bucket**: It pauses only its own app, not the others on the server.
- **Backup alerts**: A stopped app no longer raises them.

### Removed
- **Every change for SQLite**: Going back to any minute is gone. It could damage the live database of apps that open SQLite for each request. Pick every 15 minutes for the closest backups.
- **`x-moin.database`**: Every database is backed up anyway. Pick one in the list or with `--db`.
- **Aliases in the CLI**: `ls`, `list`, `remove`, `unset`, `moin app` and `registry add` are gone. Use the one name each command has now.
- **`moin agent`**: Use `moin daemon`.

### Upgrade
1. Stop every app that uses SQLite: `moin stop`. The old backup process can damage a database that is being written when it exits.
2. Self-hosted: update with **Update now**, or `sh update.sh`. Your servers follow by themselves.
3. Self-hosted with a Cloudflare Tunnel: right after the update, change its service from `http://controlplane:8090` to `http://hub:8090`.
4. Self-hosted with a path under `/run/moin-controlplane/` in 1Password: change it to `/run/moin-hub/`.
5. Start your apps again: `moin start`.
6. CLI: `curl -fsSL https://moin.run/cli.sh | sh`.

Old copies stay in your bucket. moin no longer lists them. Do not delete them.

## v1.0.0-beta.25

November 5, 2026

**In short:** A new terminal UI, `moin login` through the browser and a new home page.

### New
- **A new terminal UI**: `moin` opens a dashboard of your apps and servers. `space` shows everything you can do. `space space` searches apps, servers and actions. `esc` goes back.
- **Instant start**: The terminal UI shows your last view at once and refreshes behind it. Switches and env changes show before the server answers.
- **Log in through the browser**: `moin login` and the terminal UI show a code. Approve it in the browser with GitHub, an email link or your password. No token to copy.
- **Your computers under Tokens**: Each browser login shows as "CLI on <computer name>". It ends after 90 days without use. You can sign each one out.
- **Where things work**: A docs page lists every feature for web, CLI, terminal UI, API and MCP. Where one is missing, it says why.
- **A new home page**: One calm screen with a wall of app containers. Then everything moin does in tabs: live in two minutes, security, backups, four ways in and a comparison.
- **Built in the open**: The home page shows how often moin ships, read from the changelog.

### Changed
- **One promise everywhere**: Deploy anything. Lose nothing. Your apps on your servers. Every change backed up. Every restore tested. Home, sign-in, docs, CLI and catalog say the same.
- **Deploy now**: The main button says Deploy now everywhere. It used to say Get started or Start free.
- **Calmer navbar**: On a phone, only the logo and the menu show. Apps has no New badge. GitHub stars show from 1,000 on.
- **Comparison in black and white**: Color only means status now.
- **`moin login` in a terminal**: It always goes through the browser. To pass a token, use `--token`, stdin or `MOIN_TOKEN`.
- **Setup in the web**: The terminal UI covers daily work. Team, billing, adding servers, GitHub, the catalog and SQL open the right page in the browser.

### Fixed
- **http on your tailnet**: The CLI connects over plain http to short tailnet names like your server's name, not only to IP addresses.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. CLI: `curl -fsSL https://moin.run/cli.sh | sh`.

## v1.0.0-beta.24

November 5, 2026

**In short:** The old name ops is gone and only `moin` works now, so update scripts, CI and compose files that still say ops.

### Changed
- **Guides**: A small book icon on each card opens its guide. It replaces the "How it works" link.
- **`x-ops` stops a deploy**: A compose.yml with an `x-ops` block now fails. The message tells you to rename it to `x-moin`.
- **Instant address user**: The user in front of a protected instant address is `moin`. `moin protect` asks for `moin` by default. It takes effect with the app's next deploy.
- **Rules file**: moin reads only `/etc/moin/rules`. Move `/etc/ops/rules` there if you still have one.

### Fixed
- **Switches stay where you put them**: Every switch saves only its own setting and shows what was saved. "Deploy every push" no longer flips back when GitHub is slow.
- **Uptime pause sticks**: A paused check stays paused, even when a check was running at that moment or the hub restarts.

### Removed
- **The `ops` command**: Use `moin`. A server still running ops no longer updates itself. Install moin on that server again.
- **`OPS_*` variables**: Use `MOIN_URL`, `MOIN_TOKEN`, `MOIN_STATE_DIR`, `MOIN_RULES`, `MOIN_IMAGE` and `MOIN_PULL`.
- **The old CLI config folder**: Run `moin login` once if the CLI says you are not logged in.
- **Old downloads and image**: `/download/ops-*` and `ghcr.io/axadrn/ops-controlplane` get no new releases. Use `/download/moin-*` and `ghcr.io/axadrn/moin`.
- **`X-Ops-Signature`**: Webhooks carry only `X-Moin-Signature`.
- **The move from ops**: `update.sh` no longer copies `/etc/ops-controlplane`. Settings that point to `/run/ops-controlplane` need `/run/moin-controlplane`.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. Your servers update themselves. CLI: `curl -fsSL https://moin.run/cli.sh | sh`.

## v1.0.0-beta.23

November 4, 2026

**In short:** Page counts only on the public site, never inside your workspace.

### Changed
- **Analytics only where it belongs**: Only the home page, docs, changelog, catalog and legal pages are counted. The app, the admin and sign-in never are. No workspace name, app name or sign-in link reaches a page counter.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`.

## v1.0.0-beta.22

November 4, 2026

**In short:** Every app in the catalog now uses the moin name, so installs keep working after the old name goes on December 4.

### Fixed
- **Catalog after December 4**: The 47 apps still used the old `x-ops` block in their compose files. They would have stopped installing then. They use `x-moin` now.
- **Messages**: The last hints that still said `ops deploy` now say `moin deploy`.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. Your servers update themselves.

## v1.0.0-beta.21

November 4, 2026

**In short:** The site says everything moin does today: Postgres next to SQLite, a fair comparison with sources, and answers to the questions people ask now.

### Changed
- **Postgres everywhere it belongs**: The homepage, the comparison and the docs name Postgres next to SQLite. That covers backups to any second, the daily restore check and the data browser.
- **A fairer comparison**: A new row for Postgres backups. Every competitor fact comes from their own docs.
- **Answers that are true today**: They now cover any language without a Dockerfile, the catalog, instant addresses, `moin exec`, and alerts for backups, deploys and full disks.
- **Roadmap**: What shipped moved to Now. MySQL backups are next.
- **A new footer**: Product, docs, open source and company, at a glance.
- **Why moin**: It has its own section on the homepage, linked under the buttons.

### Fixed
- **Self-hosting commands**: The install URL and `git clone` pointed at the old repository name. They use the right one now.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`.

## v1.0.0-beta.20

November 4, 2026

**In short:** ops is now moin, at moin.run; everything you run moves over by itself, and nothing breaks on the way.

### Why
moin is how Hamburg says hello. Hamburg is a container port, and your apps run in containers too.

### Changed
- **New name. New home.**: moin lives at [moin.run](https://moin.run). The command is `moin`. The logo is `moin.`. The old address sends you to the new one.
- **Your servers move by themselves**: The next update renames everything on the server to moin. It copies each app's data and checks it file by file. Apps keep serving while it moves.
- **Backups go on**: Postgres starts a fresh continuous backup under its new name right away. Every older snapshot and point in time still restores.
- **Self-hosted moves too**: `update.sh` copies your settings and data to the new folders. It starts moin from the image `ghcr.io/axadrn/moin`. The old folders stay.
- **Old names keep working until December 4, 2026**: The `ops` command, `x-ops` in compose.yml, `OPS_*` variables, the old download paths and image, and the `X-Ops-Signature` webhook header next to the new `X-Moin-Signature`.
- **One address for everything**: Write to hello@moin.run.

### Upgrade
Hosted: nothing to do. Self-hosted: **Update now**, or `sh update.sh`. Your servers follow by themselves. CLI: `curl -fsSL https://moin.run/cli.sh | sh`.

## v1.0.0-beta.19

November 4, 2026

**In short:** 47 apps in the catalog, with AI on your own server: Open WebUI, Ollama, Flowise, plus Metabase, Outline, Twenty, Directus, Jellyfin and more.

### New
- **17 more apps**: Open WebUI, Ollama, Flowise, Activepieces, Metabase, Outline, Twenty, Directus, Appsmith, Jellyfin, Audiobookshelf, Trilium, Homepage, Gatus, Healthchecks, PrivateBin and Seafile. Each one was installed for real before it got in.
- **An AI category**: Chat with your own models, next to your data.

### Fixed
- **Newest releases from GitHub's registry**: ops read only the first page of tags. Some apps showed an old release as the newest. It reads them all now.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. The catalog comes with it.

## v1.0.0-beta.18

November 4, 2026

**In short:** Run a command in your app's container from anywhere, with no SSH: migrations, the first admin, a quick look.

### New
- **Run a command**: `ops exec shop -- rails db:migrate`, or `--service db -- psql -c "…"`. The output streams live. The command's exit code comes back. Web: **Run a command** on the app page. Also the TUI `:exec`, the API and MCP `exec_command`.
- **Safe by default**: Only owners and admins can run a command. It never goes through a shell. It runs at most an hour. Every run shows in the activity with its exit code. `exec: off` in `/etc/ops/rules` turns it off for a server.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. Your servers update themselves. A server that has not updated yet says it needs the update first.

## v1.0.0-beta.17

November 4, 2026

**In short:** Every app is online at once, with HTTPS and a password, before it has a domain; each service of an app can have its own domain too.

### New
- **Instant address**: After its first deploy, every app answers at `<app>.<your-server-ip>.sslip.io` with HTTPS. A password guards it until you open it. Switch to `nip.io` if one is ever down. Web: **Instant address** on the app page. CLI: `ops instant`, `ops instant nip.io`, `ops instant open`. (#39)
- **Domains per service**: `shop.com` for `web` and `api.shop.com` for `api`, in one app. Set it in compose.yml under `x-ops.domains`, or with `ops domains add --service api api.shop.com`. (#32)
- **Uptime for every service**: Each domain of each service is checked every minute. (#32)

### Changed
- **`ops deploy`**: It ends with the address the app is live at. (#39)

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. Your servers update themselves. A server behind a Cloudflare Tunnel gets no instant address, because it needs ports 80 and 443 open.

## v1.0.0-beta.16

November 4, 2026

**In short:** One page tells you whether everything is OK, and ⌘K takes you anywhere.

### New
- **Overview**: The first page of a workspace. It says "All good." when it is. If not, it shows what needs you: a server offline, a failed deploy, a backup that stopped, a domain down, a full disk. Each comes with the way to fix it. (#43)
- **`ops status`**: The same in your terminal. It exits 1 when something needs you, for scripts and CI. Also the TUI `:status`, the API and MCP `get_status`. (#43)
- **⌘K**: Jump to any app, server, bucket or page. Deploy, restart or roll back from the keyboard. `?` shows every shortcut. (#44)

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. Your servers update themselves.

## v1.0.0-beta.15

November 4, 2026

**In short:** 30 open-source apps on your server in one click, any version, updates with a backup first: Umami, n8n, Grafana, Nextcloud, Vaultwarden, WordPress and more.

### New
- **App catalog**: Browse at `/apps`. Install from the Apps page, with `ops catalog install umami --server web-1`, the TUI, the API or MCP. ops makes the secrets, sets HTTPS on your domain and backs up its Postgres or SQLite.
- **Every version**: Pick any release, newest first with its date. ops fetches them from Docker Hub and GitHub once an hour.
- **Updates**: "Umami 3.5.0 is out" shows on the app page. Run `ops update <app>`. A snapshot comes first. An `update.available` alert tells you once per release.
- **RSS for the changelog**: `/changelog.xml`, and a dot in the account menu when there is something new.

### Changed
- **A calmer navbar**: Pricing, Docs, Changelog, and Apps on its own. Roadmap moved to the footer. Get started is the one way in.
- **The app sidebar**: No app list and no shortcut letters. Docs, Support and the changelog are in the account menu.
- **Health checks**: A redirect counts as up. A slow first start gets two minutes.

### Fixed
- **Docs on a phone**: A long page title no longer runs under the search.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. Your servers update themselves.

## v1.0.0-beta.14

November 4, 2026

**In short:** Self-host ops on one server with one command, and see in one table on the home page how fresh your backups are.

### New
- **One server. One command.**: `curl -fsSL https://raw.githubusercontent.com/axadrn/ops/main/controlplane/deploy/install.sh | sh -s -- --domain ops.example.com --email you@example.com` installs Docker, the hub and the daemon. It serves ops on your domain with a Let's Encrypt certificate. It prints your sign-in link.
- **Three ways to run ops**: Hosted, one server, or two servers.

### Changed
- **Self-hosted without email or a bucket**: A self-hosted hub starts without them. Sign-in links go to its log. `docker compose -f /opt/ops/compose.yml exec controlplane ./main sign-in-link` prints one. Add email and a bucket any time.

### Fixed
- **Apps that wait for their database**: A service that restarts once while its database starts no longer fails the deploy. ops now waits until it has run for 10 seconds without a restart, up to 30 seconds.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. Nothing changes for a hub on its own server.

## v1.0.0-beta.13

November 4, 2026

**In short:** You hear it when a backup stops, a restore check fails or a disk fills up, and servers clean up old images by themselves.

### New
- **Backup alerts**: A backup that stops working, or a daily restore check that fails, sends an alert by email, Slack, Discord, Telegram or webhook. It sends once, and again when it works. `ops alerts add …`, events `backup.failed`, `drill.failed`.
- **Disk alerts**: A server over 90% full sends an alert. Another comes when it is back under 85%. Event `disk.full`.
- **Disk cleanup**: After every deploy and once a day, servers remove images no release needs anymore, dangling images and build cache older than a week. Rollback images and volumes stay.

### Fixed
- **Restore check while a database is down**: It no longer fails just because the Postgres service is stopped.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. Your servers update themselves. Destinations that get every event also get the new ones.

## v1.0.0-beta.12

November 4, 2026

**In short:** Deploy any app without a Dockerfile: ops reads your repo and builds Node, Bun, Python, Ruby, PHP and more.

### New
- **No Dockerfile needed**: A repo without `compose.yml`, Dockerfile or Go module now builds with Railpack. ops finds the language, its version and the start command. It runs the app on `PORT` 8080. The deploy log says what it found, such as `Railpack: Node 22, start: npm run start`.
- **Build secrets stay secret**: Your env vars reach the build as secrets, never in the image.
- **Start command of your own**: Set `RAILPACK_START_CMD` with `ops env set`.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. Your servers update themselves.

## v1.0.0-beta.11

November 4, 2026

**In short:** `${VAR}` in compose.yml takes your env vars from ops, so a Postgres service gets its password; update if your compose uses variables.

### Fixed
- **Variables in compose.yml**: `${DB_PASSWORD}` and the like now take the app's env vars from ops, as a `.env` next to the file would. Before, they came out empty. A service such as Postgres did not start.
- **Deploys while a database is down**: A Postgres that does not run no longer blocks the deploy that could fix it. The deploy log says there was no snapshot, and why.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. Your servers update themselves. Then deploy the app again.

## v1.0.0-beta.10

November 4, 2026

**In short:** Postgres gets what SQLite has: every change backed up, full copies, a daily restore check and the data browser; plus a new home page.

### New
- **Postgres backups**: Every change goes to your bucket within a minute, in seconds when it's busy. Go back to any second of the last 7 days: `ops restore --at "2026-11-04 14:02"`.
- **Postgres snapshots**: A full copy every hour and before every deploy, restore and edit. `ops backup`, `ops restore <snapshot>`.
- **Checked every day**: ops restores the newest Postgres copy into a throwaway database and checks it, like SQLite.
- **Postgres in the data browser**: Tables, rows, schema, search, edit and delete by primary key, and read-only SQL. Web: the **Data** tab. CLI: `ops db`, `ops sql`.
- **Rows by primary key**: SQLite tables without a rowid can be edited too.

### Changed
- **Home page**: "Deploy anything. Lose nothing. Open source." The product shots change by themselves.
- **Reads stay reads**: SQL that changes data is refused up front in a read, with a hint to use `--write`.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. Your servers update themselves. Deploy an app once so ops finds its Postgres.

## v1.0.0-beta.9

November 4, 2026

**In short:** A new domain on a server without a Cloudflare Tunnel gets its HTTPS certificate again; update if you add domains.

### Fixed
- **HTTPS for new domains**: Since beta.1, a domain added on a server that serves ports 80 and 443 itself got no Let's Encrypt certificate. It showed a browser warning. It gets a certificate again on the next deploy. Servers behind a Cloudflare Tunnel were never affected.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. Your servers update themselves. Then deploy each app with a new domain once.

## v1.0.0-beta.8

November 4, 2026

**In short:** The app page puts Deploy from GitHub first; deploying from CI waits behind one click.

### Changed
- **Deploy from CI**: Deploying an image and the deploy hook now sit folded under **Deploy from CI** on the app page. The GitHub **Deploy** is the one you see. An app with a hook shows it open.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. Your servers update themselves.

## v1.0.0-beta.7

November 4, 2026

**In short:** Apps and servers are slim cards you drag as a whole, the version of ops is always in sight, and changing repos on github.com no longer ends on an error.

### New
- **Version in the sidebar**: The hub's version sits at the bottom of the sidebar and opens the changelog.
- **Update pending**: A server that is behind says so next to its version. It updates itself on its next connect.

### Changed
- **Apps and servers lists**: Every app and server is a slim card of its own, with its grip on the left. Both pages look the same.
- **List and grid switch**: Icons only.

### Fixed
- **GitHub repos changed on github.com**: Coming back to ops no longer shows "GitHub is not connected". The change was saved all along.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. Your servers update themselves.

## v1.0.0-beta.6

November 4, 2026

**In short:** Every server now updates itself, so metrics arrive everywhere; charts move to a file of their own to keep the database small, and the app tabs fit on a phone.

### Changed
- **Charts in their own file**: Metrics and hourly uptime live in `history.db` next to the database, without a backup. The database stays small and a restore stays fast. The charts start over once. Outages and uptime state stay.
- **Home page**: The live numbers show from 1,000 deploys on.

### Fixed
- **Daemons that never updated**: A daemon built from a commit instead of a release, such as one installed from `main`, now updates itself like any older one.
- **Metrics page**: It no longer tells you to update servers by hand. They update themselves.
- **App tabs on a phone**: Overview, Data, Backups, Uptime and Metrics no longer push the page wider than the screen. Swipe them.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. Your servers update themselves.

## v1.0.0-beta.5

November 4, 2026

**In short:** Alerts go to Slack, Discord, Telegram and webhooks, every server and app has live charts, and each app can back up to its own bucket.

### New
- **Alerts where your team is**: Send alerts to Slack, Discord, Telegram or a signed webhook, as well as email. Each one has a test. Web: **Alerts**. CLI: `ops alerts add slack <name>`. Also the TUI settings, API and MCP. (#19)
- **Live metrics**: CPU, memory, disk and network of every server and app. Live for the last hour and back 30 days, with each deploy marked. Web: the **Metrics** tab. CLI: `ops metrics shop`. TUI: `m`. API and MCP too. (#20)
- **More than one bucket**: Give each app its own bucket for uploads and backups, say one per client. Web: **Buckets**. CLI: `ops buckets add`, `ops buckets use`. (#15)

### Changed
- **Buckets**: The bucket you had is now the default one. Older backups stay where they were. They restore from there when an app moves. (#15)
- **Request and error counts**: Per app, these are not in the metrics yet. Response times are on the Uptime tab.

### Upgrade
Self-hosted: **Update now**, or `sh update.sh`. Your servers update themselves. Until they do, metrics and per-app buckets wait.

## v1.0.0-beta.4

November 3, 2026

**In short:** ops watches your sites every minute and mails you when one goes down, puts apps and servers in your order, and updates itself and your servers.

### New
- **Uptime checks. Built in.**: ops checks every domain of every app from outside once a minute, from the first deploy on, with nothing to set up. The app's **Uptime** tab shows 24 hours, 7 and 30 days, the certificate and the last outages. Also `ops uptime`, the TUI (`u` on an app), API and MCP. (#18)
- **Your own order**: Drag apps and servers where you want them, or use `ops apps move blog top`, or `K` / `J` in the TUI. Everyone in the workspace sees the same order everywhere. (#14)
- **List or grid**: Switch how the Apps and Servers pages look. ops remembers it for you. (#14)
- **Update now**: A self-hosted ops shows when a release is out, with its notes. It updates in one click. If the new version does not start, the old one comes back. Also `ops update`. (#8)
- **Servers update themselves**: Each one moves to the hub's version, one server at a time and never during a deploy. Turn it off with `ops servers auto-update off`. (#8)
- **Email alerts**: Owners and admins get a mail when a site goes down or comes back, a server goes offline or a deploy fails. Turn it off for you with `ops alerts off`.

### Changed
- **Activity**: A server going offline and coming back now shows there. So does every site that goes down and comes back. (#18)
- **Self-hosted gets releases only**: `update.sh` takes the newest release, not every build in between.
- **A copy of the database before every upgrade**: ops writes `backup-before-<version>.db` next to it before it changes the schema. (#8)

### Fixed
- **Signing in with GitHub finds your account**: It uses any verified email on your GitHub account, not only the primary one. It no longer makes a new empty account. (#24)

### Upgrade
Self-hosted: run `git pull` in the repo, then `sh update.sh` once. It also starts the updater. From then on, use **Update now**.

## v1.0.0-beta.3

November 3, 2026

**In short:** Vim keys in the terminal, env vars as one `.env` file, and a dead server can finally go.

### New
- **Vim keys in the TUI**: `j` `k`, `gg` `G`, `/` to search, `:` for commands, `?` for help. Logs scroll, and `G` follows the end again. (#11)
- **Env vars as one `.env` text**: Paste or edit them all at once. Web: **Fields | Text**. CLI: `ops env push`. TUI: `e`, then `edit`. API `PUT /api/v1/apps/{app}/env`, MCP `replace_env`. ops shows what changes and asks first. (#9)

### Changed
- **TUI keys moved**: They make room for vim. GitHub `g` → `gh`, logs `l` → `L`, rename `n` → `cw`, deploy hook `h` / `H` → `:hook` / `:hook off`. (#11)
- **Admin is only on the hosted hub**: Self-hosted, you manage people under **Team**. `ADMIN_EMAILS` only says who may sign up.
- **Free forever is what you tick**: Hosted Admin only. Admin shows each user's plan: trial, trial ended, free forever or paying. It turns free forever on or off.

### Fixed
- **A dead server can be removed**: Offline, it goes with its apps. They stay on the machine if it comes back. Online, its apps still go first. (#21)

### Removed
- **The waitlist**: Sign-up is open. The first start deletes the `waitlist` table with its addresses. Whoever is in keeps their plan.

### Upgrade
Self-hosted: pull the new image and restart. Your servers need no update.

## v1.0.0-beta.2

November 2, 2026

**In short:** Sign in with GitHub in one click, and the first page asks only your name and your workspace.

### New
- **Sign in with GitHub first**: "Continue with GitHub" is the main way in. The email link stays below it. A password is optional in the settings. (#24)
- **One short first page**: Your name and your workspace name. From GitHub both are filled in, so it's one click. Invited people only give their name. (#24)
- **API**: `POST /api/v1/auth/onboarding` takes an optional `workspace_name`. (#24)

### Fixed
- **"Continue with GitHub" only shows when GitHub sign-in is set up**: It never leads to a GitHub error page.

### Upgrade
Self-hosted: pull the new image and restart. For GitHub sign-in set `GITHUB_CLIENT_ID` and `GITHUB_CLIENT_SECRET`. A GitHub App's client ID and secret work, with "Email addresses: read-only" and `<your url>/auth/github/callback` as a redirect URI.

## v1.0.0-beta.1

November 2, 2026

**In short:** ops is out, as a paid beta: deploy your apps to your own servers, and keep every change of their SQLite database in your own bucket. Hosted is $29 a month or $249 a year per workspace, 30 days free, no card.

### New
- **Deploy**: From your repo, a GitHub branch or commit, or an image from CI. Every push to GitHub can deploy by itself. The commit shows the deploy status. A failed deploy brings the last good one back.
- **Backups**: Every SQLite change goes into your bucket. A snapshot before every change ops makes. Restore to any second. A restore check every day.
- **Data**: Browse tables, edit rows and run SQL on the live database.
- **Domains**: HTTPS, a canonical domain, and a password in front if you want one.
- **Security**: Cloudflare Tunnel instead of open ports. SSH only over Tailscale. A firewall, and a rules file on your server. The daemon dials out, and ops holds no key to your servers.
- **Teams and the activity log**: Roles, invitations, and who changed what, to the second.
- **Every surface**: Web, CLI, terminal UI, API and MCP.
- **Self-hosting**: Every feature, free, under AGPL.

### Upgrade
New install: see [getting started](https://ops.goilerplate.com/docs/getting-started). What comes next is on the [roadmap](https://ops.goilerplate.com/docs/roadmap).


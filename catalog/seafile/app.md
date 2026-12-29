---
name: Seafile
pitch: File sync and share. Dropbox on your server.
category: Productivity
website: https://www.seafile.com
source: github.com/haiwen/seafile
license: AGPL-3.0
image: seafileltd/seafile-mc
database: mysql
login: "Sign in as admin@example.com with the password you set as ADMIN_PASSWORD."
---

Sync folders across your devices, share them with links or your team, and keep versions of every file. It runs on MariaDB and Redis next to it. It needs its domain: its links point to it. Give it 2 GB of memory.

Set `files: true` in `moin.yml` and run `moin app deploy`, so your synced files in `./data/seafile` are backed up alongside the database.

To sign in with your own address, set `INIT_SEAFILE_ADMIN_EMAIL` with `moin env set` before the first deploy. Seafile reads it only once.

Seafile needs its host name without `https://`. If you move it to another domain, set the new name with `moin env set APP_DOMAIN` and run `moin app deploy`.

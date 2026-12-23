---
title: "Backups"
description: "SQLite, Postgres, MySQL, MariaDB, MongoDB, and ClickHouse. Post-quantum encrypted. Restored and read every day."
group: "Run"
order: 2
---

A backup you never restored is a hope. Every day moin restores one into a throwaway database and reads it before it leaves your server.

## What moin backs up

Databases only (found automatically, no config needed):

- **SQLite** — every SQLite file in mounted folders like `./data`
- **Postgres** — every database in Postgres images
- **MySQL & MariaDB** — the database named by `MYSQL_DATABASE` or `MARIADB_DATABASE`
- **MongoDB** — every database in official `mongo` images
- **ClickHouse** — every database in `clickhouse/clickhouse-server` or `clickhouse` images
- **Not Redis/Valkey** — caches and queues aren't backed up

Copy-paste compose lines: [Databases](/docs/databases).

## The bucket

Point moin at any S3-compatible bucket you own (Cloudflare R2, AWS S3, Backblaze B2, Hetzner, MinIO). Backups go straight from your server to your bucket.

```bash
moin backup set --server my-server --bucket backups
```

moin asks for the endpoint, access key, and secret key (never in shell history), writes a test file, tests whether the bucket is [locked](#lock-your-bucket), and shows your backup key once.

In scripts (secret on stdin, existing public key):

```bash
echo "$SECRET_KEY" | moin backup set --server my-server --endpoint https://s3.example.com --bucket backups --access-key <access-key> --public-key age1pq1…
```

- Optional flags: `--region` (default `us-east-1`), `--path` (folder prefix). Omit `--endpoint` for AWS S3.
- Stored root-only in `/etc/moin/config.yml`. [Server config](/docs/config#bucket)
- Without a bucket or [moin cloud](#backups-to-moin-cloud), nothing is backed up and moin flags every database app with `!`.

## Lock your bucket

An attacker who gets root on your server gets its bucket key. A **bucket lock** (Object Lock / Compliance mode) prevents anyone—even the server or you—from deleting or overwriting backups before retention ends.

Match the lock duration to your retention (default: **7 days**). moin checks the lock automatically and prints `✓ Locked` or `! Not locked` (using a tiny `moin-lock-check` file).

- **Cloudflare R2**: In Bucket, Settings, Bucket lock rules, click Add rule (empty prefix, 7 days).
- **AWS S3**: New bucket with Versioning and Object Lock enabled. Under Properties, set Compliance to 7 days, plus a Lifecycle rule to expire noncurrent versions after 1 day.
- **Backblaze B2**: New private bucket with Object Lock enabled. Set Compliance to 7 days, plus a Lifecycle rule to keep prior versions 1 day.
- **MinIO**: `mc mb --with-lock local/backups && mc retention set --default compliance 7d local/backups`.

Re-run `moin backup --server my-server` to verify `✓ Locked`.

## Backups to moin cloud

No bucket yet, or want a second un-deletable copy? Connect a trial or paid [moin cloud](/docs/cloud#a-backup-your-server-cant-delete) workspace:

```bash
moin cloud connect --server my-server
moin backup set --server my-server --new-key
```

- With a bucket, backups go to **both** (bucket and moin cloud). Without a bucket, they go to **moin cloud** only.
- Encrypted on the server for your backup key (moin cloud cannot read them) and verified by the daily check before upload.
- Append-only: your server can PUT once, never read, list, or delete. Kept 14 days.

## Encryption

Every backup is encrypted on the server before it leaves using [age](https://age-encryption.org) with post-quantum hybrid keys (ChaCha20-Poly1305, key sealed with ML-KEM-768 + X25519).

Each backup opens with either:

- **The server's key** (`/etc/moin/backup.key`, root-only) — used for daily checks and same-server restores.
- **Your backup key** (`AGE-SECRET-KEY-PQ-1…`) — generated on your laptop and shown once. The server stores only the public half (`age1pq1…`).

If the server is gone, only **your** backup key opens the backups. Save it in your password manager. [What moin encrypts](/docs/security#what-moin-encrypts-and-with-what)

## Your backup key

When you run `moin backup set --bucket`, moin displays your private key once and asks you to paste it back. It downloads a fresh encrypted backup and opens it on your laptop to prove you saved it.

- Confirm later: `moin backup confirm --server my-server` (or `--key-file key.txt` / `--key-file -`).
- Rotate: `moin backup set --server my-server --new-key` (old backups still need the old key).
- Reuse across servers: `moin backup set --server staging --public-key age1pq1…`.
- Your private key is only sent over stdin for a restore that needs it—never written to the server.

## See your backups

```bash
moin backup --app my-app --server my-server
```

Shows where backups live (bucket, moin cloud, or both), bucket lock status, backup key status, the newest 10 backups (`--json` lists all), the last 10 restore checks, and which backup is marked `✓ checked`. Each backup row lists WHERE as bucket or moin cloud.

Run `moin backup` alone to inspect every app on every server.

## How often

Default: every `1h`, kept `7d` (the 3 newest and the last checked backup always stay).

```bash
moin backup set --app my-app --server my-server --every 15m --keep 30d
```

- `--every`: at least `5m` (`15m`, `1h`, `1d`).
- `--keep`: at least `1d` (`7d`, `30d`).
- Applies within a minute with no restart. [Server config](/docs/config#backups)

## How a backup is made

```text
SQLite:     VACUUM INTO temp ─▶ gzip ─▶ age
Postgres:   pg_dump -Fc ─▶ age
MySQL:      mysqldump / mariadb-dump ─▶ gzip ─▶ age
MongoDB:    mongodump --archive --gzip ─▶ age
ClickHouse: BACKUP zip ─▶ age
Then:       first backup of the day is restored and read ─▶ bucket / moin cloud
```

All dumps run inside the database container so passwords never leave it. ClickHouse needs temporary space for one backup in its `backups` folder; SQLite needs space for one temp copy.

Take a manual backup anytime (before a risky migration, say):

```bash
moin backup add --app my-app --server my-server
```

Every `moin app deploy` also takes a backup first (`--no-backup` skips it).

## The daily check

On the first backup of each day, moin decrypts it and restores it into a throwaway mirror container (same image, entrypoint, and command; no network, no live data, no secrets), reads every page or row, drops the mirror, and only then uploads the verified bytes.

- Needs Postgres 10+ (older versions back up without checks).
- If a mirror needs custom mounted config files and can't start, moin warns it couldn't check and still uploads.
- If a check fails: the backup is **not** uploaded, moin alerts you, moin shows `! today's backup is not proven`, and it retries every hour until one passes.

## Restore

```bash
moin backup restore --app my-app --server my-server --to 20261127T130000Z-482913
```

- `--to` accepts a backup ID, a UTC timestamp (`2026-11-27T14:07`), `undo-…`, or `before-sql`. Omit it in a terminal for a picker.
- `--db <name>` picks one database when an app has several. `--yes` confirms in scripts.
- SQLite and Postgres build beside the live database and swap atomically; MySQL, MariaDB, MongoDB, and ClickHouse stop the app, dump an undo, and reload (rolling back automatically if load fails).
- MongoDB keeps `admin` and `config`; ClickHouse keeps its system databases.

## Undo a restore

Every restore saves the previous database as `undo-…` (stored on the server, kept for your `--keep` window):

```bash
moin backup restore --app my-app --server my-server --to undo-20261127T150000Z-382601
```

## Look at your data

Query SQLite, Postgres, MySQL, or MariaDB with nothing extra to install:

```bash
moin app sql --app my-app --server my-server --tables
moin app sql "SELECT id, email FROM users ORDER BY id DESC" --app my-app --server my-server
```

- Read-only by default (200 rows max; use `--limit 1000` or `--json`).
- Add `--write` to modify data: moin prints the query, asks confirmation (`--yes` in scripts), takes a backup first (`--no-backup` skips), and runs in a transaction. Undo with `--to before-sql`. (Note: MySQL/MariaDB commit DDL like `ALTER`/`DROP` immediately.)

## When the server is gone

Deploy your app on a fresh server, point it at the same bucket (or moin cloud), and restore with `--from <old-server>`:

```bash
moin server add root@198.51.100.4 --name new
cd my-app
moin app deploy --app my-app --server new
moin backup set --server new --bucket backups --public-key age1pq1…
moin backup --app my-app --server new --from my-server
moin backup restore --app my-app --server new --from my-server --to <backup>
```

moin asks for your backup key (`--key-file key.txt` or `--key-file -` in scripts).

## Download a backup

```bash
moin backup download --app my-app --server my-server --backup 20261127T140000Z-118204
```

Streams the encrypted backup from your bucket over SSH and decrypts it **on your laptop** (your key never leaves your computer). Options: `--db <name>`, `--out file` (or `--out -` for stdout), `--key-file`.

## Your backups without moin

Backups live at `<path>/<server>/<app>/<database>/backups/` in your bucket. Open any file with age 1.3+:

```bash
age -d -i key.txt 20261127T140000Z-118204.db.gz.age | gunzip > my-app.db
age -d -i key.txt 20261127T140000Z-118204.dump.age > my-app.dump
age -d -i key.txt 20261127T140000Z-118204.sql.gz.age | gunzip > my-app.sql
age -d -i key.txt 20261127T140000Z-118204.archive.gz.age > my-app.archive.gz
age -d -i key.txt 20261127T140000Z-118204.zip.age > my-app.zip
```

## Limits

- **MongoDB** dumps collection-by-collection (not point-in-time across collections).
- **ClickHouse** replicated clusters are not supported yet (single-node is).

## If it breaks

- **Server crashes mid-restore.** Atomic swap keeps data intact; the daemon finishes or rolls back on restart.
- **Disk full.** moin checks free space before starting backups, checks, or restores.
- **Backup key lost and server gone.** Nobody can open the backups—not even us. Keep it in your password manager.

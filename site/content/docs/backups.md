---
title: "Backups"
nav: "Backups"
description: "Databases and app files. Locked before upload. Restored and read every day."
group: "Docs"
order: 4
---

A backup you never tested is only a hope. Every day moin restores one into an empty database and reads it before it leaves your server.

```text
┌───────────┐  ┌───────────┐  ┌──────────┐  ┌─────────────┐
│ Databases │─▶│ Lock with │─▶│ Test     │─▶│ Bucket or   │
│ (default) │  │ your key  │  │ restore  │  │ moin cloud  │
└───────────┘  └───────────┘  └──────────┘  └─────────────┘
┌───────────┐  ┌───────────┐  ┌──────────┐  ┌─────────────┐
│ App files │─▶│ Lock with │─▶│ Check    │─▶│ Your bucket │
│ (opt-in)  │  │ your key  │  │ archive  │  │ only        │
└───────────┘  └───────────┘  └──────────┘  └─────────────┘
```

## The bucket

A bucket is S3 storage you rent (Cloudflare R2, AWS S3, Backblaze B2, Hetzner, or MinIO). Backups go straight from your server to your bucket.

```bash
moin backup set --server my-server --bucket backups
```

moin asks for the endpoint, access key, and secret key without saving them in shell history, tests the bucket, checks whether it is [locked](#lock-your-bucket), and shows your backup key once if the server has none yet.

In scripts, pass the secret on stdin with an existing public key:

```bash
echo "$SECRET_KEY" | moin backup set --server my-server --endpoint https://s3.example.com --bucket backups --access-key <access-key> --public-key age1pq1…
```

Optional flags: `--region` (default `us-east-1`) and `--path` (folder prefix). Omit `--endpoint` for AWS S3. Credentials live root-only in `/etc/moin/config.yml`.

No bucket, or want a second backup your server can't delete? Connect [moin cloud](/docs/cloud#a-backup-your-server-cant-delete):

```bash
moin cloud connect --server my-server
moin backup set --server my-server --new-key
```

Without a bucket or moin cloud, nothing is backed up and moin flags every database app with `!`.

### How often

Default is every `1h`, kept for `7d`. The 3 newest backups and the last checked backup always stay.

```bash
moin backup set --app my-app --server my-server --every 15m --keep 30d
```

`--every` accepts at least `5m` (`15m`, `1h`, `1d`) and `--keep` accepts at least `1d` (`7d`, `30d`). Changes apply within a minute with no restart.

## App files

Databases back up by default. Uploaded files, assets, and named Docker volumes are opt-in per app:

```bash
moin backup files on --app my-app --server my-server
moin backup files off --app my-app --server my-server
```

Restore app files the same way as a database, using `--db files`:

```bash
moin backup restore --app my-app --server my-server --db files --to <backup>
```

- **Saved:** bind-mounted folders inside the app (like `./uploads`) and named Docker volumes on app services.
- **Skipped:** database service volumes, SQLite files (`.db`, `-wal`, `-shm`, `-journal`), `:ro` mounts, `tmpfs`, single-file mounts, host folders outside the app (`mounts:`), and escaping symlinks.
- **Where & checked:** goes to your bucket only (never moin cloud) as `.tar.gz.age` on your app's schedule, verified daily by opening the archive and reading every entry.

Restoring app files empties those folders and volumes first (leaving SQLite files untouched and saving an undo copy).

## Databases

### What moin backs up

moin finds databases in your apps automatically with no extra config:

- **SQLite:** `.db` files in mounted folders like `./data`
- **Postgres:** `postgres`, `postgis/postgis`, `pgvector/pgvector`, `timescale/timescaledb`, `bitnami/postgresql`
- **MySQL / MariaDB:** `mysql`, `mariadb`, `bitnami/mysql`, `bitnami/mariadb` (with `MYSQL_DATABASE` or `MARIADB_DATABASE`)
- **MongoDB:** `mongo`, `bitnami/mongodb`
- **ClickHouse:** `clickhouse/clickhouse-server`, `clickhouse`, `bitnami/clickhouse`

Redis and Valkey aren't backed up. With a bucket, moin also backs up its own `state.db` history every hour under `<path>/<server>/_state/backups/` for 7 days (keeping the 3 newest).

Paste a snippet into `compose.yml`, set passwords with `moin env set`, and deploy. Always pin the major version (like `postgres:17`), never `latest`.

```yaml
services:
  web:
    build: .
    environment:
      DATABASE_URL: postgres://app:${DB_PASSWORD}@db:5432/app
    depends_on: [db]
  db:
    image: postgres:17
    environment:
      POSTGRES_USER: app
      POSTGRES_PASSWORD: ${DB_PASSWORD}
      POSTGRES_DB: app
    volumes:
      - db:/var/lib/postgresql/data
volumes:
  db:
```

| Engine | Pinned image | Env vars | Volume | Notes |
| --- | --- | --- | --- | --- |
| SQLite | none | none | `./data:/data` | Found automatically in mounted folders |
| MySQL / MariaDB | `mysql:8` or `mariadb:11` | `MYSQL_ROOT_PASSWORD`, `MYSQL_DATABASE`, `MYSQL_USER`, `MYSQL_PASSWORD` (`MARIADB_*` also works) | `/var/lib/mysql` | Set root password with `moin env set` too |
| MongoDB | `mongo:8` | `MONGO_INITDB_ROOT_USERNAME`, `MONGO_INITDB_ROOT_PASSWORD` | `/data/db` | Backs up all DBs; replica sets add `--oplog` for point-in-time dumps |
| ClickHouse | `clickhouse/clickhouse-server:25.8` | `CLICKHOUSE_USER`, `CLICKHOUSE_PASSWORD`, `CLICKHOUSE_DB` | `/var/lib/clickhouse` | HTTP on `db:8123`; `ReplicatedMergeTree` checks run an embedded Keeper |

## Restore

```bash
moin backup restore --app my-app --server my-server --to 20261127T130000Z-482913
```

`--to` takes a backup ID, a UTC time (`2026-11-27T14:07`), `undo-…`, or `before-sql`. Omit it in a terminal to pick from a list. Use `--db <name>` when an app has multiple databases (`--db files` for app files) and `--yes` in scripts.

SQLite and Postgres build beside the live database and switch in one step. MySQL, MariaDB, MongoDB, and ClickHouse stop the app briefly, save an undo copy, and reload. If a restore fails or the server crashes mid-restore, moin puts your old data back.

### Undo a restore

Every restore saves the old data as `undo-…` on the server for your `--keep` window:

```bash
moin backup restore --app my-app --server my-server --to undo-20261127T150000Z-382601
```

### Download a backup

```bash
moin backup download --app my-app --server my-server --backup 20261127T140000Z-118204
```

Streams over SSH and decrypts on your laptop so your key never leaves it. Optional: `--db <name>`, `--out file` (or `--out -`), and `--key-file`.

### When the server is gone

Set your app's env vars, deploy on a fresh server, connect the same bucket (or moin cloud), and restore with `--from <old-server>`:

```bash
moin server add root@198.51.100.4 --name new
cd my-app
moin env set --file .env --app my-app --server new
moin app deploy --app my-app --server new
moin backup set --server new --bucket backups --public-key age1pq1…
moin backup --app my-app --server new --from my-server
moin backup restore --app my-app --server new --from my-server --to <backup>
```

Skip `moin env set` if your app uses no env vars (or paste them from your password manager with `--file -`). moin asks for your backup key (`--key-file key.txt` or `--key-file -` in scripts).

## Lock your bucket

If someone breaks into your server, they get its bucket key. Object Lock in Compliance mode stops them (and you) from deleting or overwriting backups until the lock expires.

Lock for your `--keep` window (7 days by default). moin checks automatically with a tiny `moin-lock-check` file and prints `✓ Locked` or `! Not locked`.

- **Cloudflare R2:** Bucket → Settings → Bucket lock rules → add a rule with an empty prefix for 7 days.
- **AWS S3 / Backblaze B2:** enable Object Lock on bucket creation, set Compliance to 7 days, and expire noncurrent versions after 1 day.
- **MinIO:** `mc mb --with-lock local/backups && mc retention set --default compliance 7d local/backups`

Verify with `moin backup --server my-server`.

## Your backup key

When you run `moin backup set --bucket`, moin shows your key once (if the server has none yet), asks you to paste it back, and decrypts a fresh backup on your laptop to prove it works. Save it in your password manager.

- **Test later:** `moin backup confirm --server my-server` (or `--key-file key.txt` / `--key-file -`).
- **Rotate:** `moin backup set --server my-server --new-key` (old backups still need the old key).
- **Reuse across servers:** pass `--public-key age1pq1…`. Your private key travels only over stdin when restoring and is never written to the server.

### Encryption

Every backup is encrypted before leaving your server with [age](https://age-encryption.org) post-quantum hybrid keys (ChaCha20-Poly1305, sealed with ML-KEM-768 and X25519).

Two keys open each backup: the server's key (`/etc/moin/backup.key`, root-only) for daily checks and same-server restores, and your key (`AGE-SECRET-KEY-PQ-1…`), whose public half (`age1pq1…`) lives on the server. If you lose both the server and your key, nobody can open the backups. See [What moin encrypts](/docs/security#what-moin-encrypts-and-with-what).

## See your backups

```bash
moin backup --app my-app --server my-server
```

Shows where backups live (bucket, moin cloud, or both), lock status, key status, the newest 10 backups (`--json` lists all), the last 10 restore checks, and which backup is `✓ checked`. Run `moin backup` alone to check every app on every server.

### The daily check

moin restores the first backup of each day into an empty throwaway container (same image, no network, no live data, no secrets) and reads every page or row before uploading. Postgres checks need Postgres 10+.

If the check fails, the backup isn't uploaded: you get an alert, moin marks `! today's backup is not proven`, and it retries every hour until one passes.

## Under the hood

### How a backup is made

```text
SQLite      VACUUM INTO temp ─▶ gzip ─▶ age
Postgres    pg_dump -Fc ─▶ age
MySQL       mysqldump / mariadb-dump ─▶ gzip ─▶ age
MongoDB     mongodump --archive --gzip ─▶ age
ClickHouse  BACKUP zip ─▶ age
App files   tar ─▶ gzip ─▶ age

First backup each day:
  restore & read in empty container ─▶ bucket / moin cloud
```

Database passwords never leave their container; dumps run inside the container. Take a manual backup anytime:

```bash
moin backup add --app my-app --server my-server
```

When your server has a bucket, each later deploy backs up your databases first (`--no-backup` skips it). moin checks free disk space before starting backups, checks, or restores.

### Your backups without moin

Backups live at `<path>/<server>/<app>/<database>/backups/` in your bucket. Open any backup with age 1.3+:

```bash
age -d -i key.txt <id>.db.gz.age | gunzip > my-app.db
age -d -i key.txt <id>.dump.age > my-app.dump
age -d -i key.txt <id>.sql.gz.age | gunzip > my-app.sql
age -d -i key.txt <id>.archive.gz.age > my-app.archive.gz
age -d -i key.txt <id>.zip.age > my-app.zip
age -d -i key.txt <id>.tar.gz.age | tar -xz
age -d -i key.txt <id>.sqlite.gz.age | gunzip > state.db   # server history in _state/backups/
```

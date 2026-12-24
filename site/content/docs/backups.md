---
title: "Backups"
nav: "Backups"
description: "SQLite, Postgres, MySQL, MariaDB, MongoDB, and ClickHouse. Post-quantum encrypted. Restored and read every day."
group: "Docs"
order: 4
---

A backup you never restored is a hope. Every day moin restores one into a throwaway database and reads it before it leaves your server.

## What moin backs up

moin finds databases automatically inside your apps with no extra config:

- SQLite files in mounted folders like `./data`
- Postgres (including `postgis/postgis`, `pgvector/pgvector`, and `timescale/timescaledb`)
- MySQL and MariaDB (`MYSQL_DATABASE` or `MARIADB_DATABASE`)
- MongoDB (official `mongo` images)
- ClickHouse (`clickhouse/clickhouse-server` or `clickhouse` images)

Caches and queues such as Redis and Valkey are not backed up. Copy-paste snippets are in [Databases](#databases) below.

## The bucket

Point moin at any S3-compatible bucket you own (Cloudflare R2, AWS S3, Backblaze B2, Hetzner, MinIO). Backups travel straight from your server to your bucket.

```bash
moin backup set --server my-server --bucket backups
```

moin asks for your endpoint, access key, and secret key without echoing them into shell history. It writes a test file, checks whether the bucket is [locked](#lock-your-bucket), and shows your backup key once.

In scripts, pass the secret on stdin alongside an existing public key:

```bash
echo "$SECRET_KEY" | moin backup set --server my-server --endpoint https://s3.example.com --bucket backups --access-key <access-key> --public-key age1pq1…
```

Optional flags are `--region` (default `us-east-1`) and `--path` (folder prefix). Omit `--endpoint` for AWS S3. Credentials are stored root-only in `/etc/moin/config.yml`.

Without a bucket or [moin cloud](#backups-to-moin-cloud), nothing is backed up and moin flags every database app with `!`.

## Lock your bucket

An attacker who gets root on your server gets its bucket key. A bucket lock (Object Lock in Compliance mode) stops anyone, including the server or you, from deleting or overwriting backups before retention ends.

Match the lock duration to your retention (default: 7 days). moin checks the lock automatically using a tiny `moin-lock-check` file and prints `✓ Locked` or `! Not locked`.

On Cloudflare R2, open Bucket, Settings, Bucket lock rules and add a rule with an empty prefix for 7 days. On AWS S3 or Backblaze B2, create a bucket with Object Lock enabled, set Compliance to 7 days, and add a lifecycle rule to expire noncurrent versions after 1 day.

On MinIO, run:

```bash
mc mb --with-lock local/backups
mc retention set --default compliance 7d local/backups
```

Run `moin backup --server my-server` to verify `✓ Locked`.

## Backups to moin cloud

If you have no bucket yet, or want a second copy your server cannot delete, connect a trial or paid [moin cloud](/docs/cloud#a-backup-your-server-cant-delete) workspace:

```bash
moin cloud connect --server my-server
moin backup set --server my-server --new-key
```

With a bucket configured, backups go to both your bucket and moin cloud. Without a bucket, they go to moin cloud only.

Every copy is encrypted on the server for your backup key and checked by the daily restore before upload. Uploads are append-only: your server can PUT once and can never read, list, or delete them. Copies stay 14 days.

## Encryption

Every backup is encrypted on the server before it leaves using [age](https://age-encryption.org) with post-quantum hybrid keys (ChaCha20-Poly1305, sealed with ML-KEM-768 and X25519).

Each backup opens with either the server's key (`/etc/moin/backup.key`, root-only) for daily checks and same-server restores, or your backup key (`AGE-SECRET-KEY-PQ-1…`), generated on your laptop and shown once. The server stores only your public half (`age1pq1…`).

If the server is gone, only your backup key opens the backups. Save it in your password manager. See [What moin encrypts](/docs/security#what-moin-encrypts-and-with-what).

## Your backup key

When you run `moin backup set --bucket`, moin displays your private key once and asks you to paste it back. It downloads a fresh encrypted backup and opens it on your laptop to prove you saved it.

To confirm later, run `moin backup confirm --server my-server` (or pass `--key-file key.txt` / `--key-file -`). To rotate, run `moin backup set --server my-server --new-key`; old backups still need the old key.

To reuse one key across servers, pass `--public-key age1pq1…`. Your private key is only sent over stdin when a restore needs it and is never written to the server.

## See your backups

```bash
moin backup --app my-app --server my-server
```

This shows where backups live (bucket, moin cloud, or both), bucket lock status, backup key status, the newest 10 backups (`--json` lists all), the last 10 restore checks, and which backup is marked `✓ checked`. Run `moin backup` alone to inspect every app on every server.

## How often

By default, moin backs up every `1h` and keeps copies for `7d`. The 3 newest backups and the last checked backup always stay.

```bash
moin backup set --app my-app --server my-server --every 15m --keep 30d
```

`--every` accepts at least `5m` (`15m`, `1h`, `1d`) and `--keep` accepts at least `1d` (`7d`, `30d`). Changes apply within a minute with no restart.

## How a backup is made

```text
SQLite:     VACUUM INTO temp ─▶ gzip ─▶ age
Postgres:   pg_dump -Fc ─▶ age
MySQL:      mysqldump / mariadb-dump ─▶ gzip ─▶ age
MongoDB:    mongodump --archive --gzip ─▶ age
ClickHouse: BACKUP zip ─▶ age
Then:       first backup of the day is restored and read ─▶ bucket / moin cloud
```

All dumps run inside the database container so passwords never leave it. ClickHouse needs space for one temp backup in its `backups` folder, and SQLite needs space for one temp copy.

Take a manual backup anytime before a risky migration:

```bash
moin backup add --app my-app --server my-server
```

Every `moin app deploy` also takes a backup first (`--no-backup` skips it).

## The daily check

On the first backup of each day, moin decrypts the file and restores it into a throwaway mirror container using the same image, entrypoint, and command, with no network, no live data, and no secrets. It reads every page or row, drops the mirror, and only then uploads the verified bytes.

Postgres checks require Postgres 10 or newer. If a mirror needs custom mounted config files and cannot start, moin warns and still uploads.

If a check fails, the backup is not uploaded. moin alerts you, marks `! today's backup is not proven`, and retries every hour until one passes.

## Doing it by hand

If you are curious what moin runs under the hood for Postgres and SQLite, the safe manual commands are simple.

For Postgres, take a consistent custom-format dump with `pg_dump -Fc`, then load it into a throwaway container of the same major version and query a known table:

```bash
docker compose exec -T db pg_dump -U app -Fc app > app.dump
docker run -d --name restore-test -e POSTGRES_PASSWORD=test postgres:17
until docker exec restore-test pg_isready -U postgres; do sleep 1; done
docker exec -i restore-test pg_restore -U postgres -d postgres --create < app.dump
docker exec restore-test psql -U postgres -d app -c "select count(*) from users"
docker rm -f restore-test
```

For SQLite, never `cp` a live database file while the app writes to it. Use `.backup`, then run `PRAGMA integrity_check` and read a row:

```bash
sqlite3 data/app.db ".backup data/app-backup.db"
sqlite3 data/app-backup.db "PRAGMA integrity_check"
sqlite3 data/app-backup.db "select count(*) from users"
```

Off-server copies then go to S3, R2, or B2, and the restore test runs on a schedule every day so schema changes or full disks never catch you off guard.

## Databases

Paste a snippet into your `compose.yml`, set the password with `moin env set`, and deploy. Always pin the major version (such as `postgres:17`), never `latest`.

### Postgres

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

Also works with `postgis/postgis`, `pgvector/pgvector`, and `timescale/timescaledb`. Query it with `moin app sql`.

### MySQL and MariaDB

```yaml
services:
  web:
    build: .
    environment:
      DATABASE_URL: mysql://app:${DB_PASSWORD}@db:3306/app
    depends_on: [db]
  db:
    image: mysql:8
    environment:
      MYSQL_ROOT_PASSWORD: ${DB_ROOT_PASSWORD}
      MYSQL_DATABASE: app
      MYSQL_USER: app
      MYSQL_PASSWORD: ${DB_PASSWORD}
    volumes:
      - db:/var/lib/mysql
volumes:
  db:
```

For MariaDB, swap the image to `mariadb:11`. Both `MYSQL_*` and `MARIADB_*` env names work. Set `DB_ROOT_PASSWORD` with `moin env set` too.

### MongoDB

```yaml
services:
  web:
    build: .
    environment:
      DATABASE_URL: mongodb://root:${DB_PASSWORD}@db:27017/app?authSource=admin
    depends_on: [db]
  db:
    image: mongo:8
    environment:
      MONGO_INITDB_ROOT_USERNAME: root
      MONGO_INITDB_ROOT_PASSWORD: ${DB_PASSWORD}
    volumes:
      - db:/data/db
volumes:
  db:
```

moin backs up every database in the service. Open a shell with `moin app exec --app my-app --server my-server --service db -- mongosh -u root -p`.

### ClickHouse

```yaml
services:
  web:
    build: .
    environment:
      DATABASE_URL: clickhouse://app:${DB_PASSWORD}@db:9000/app
    depends_on: [db]
  db:
    image: clickhouse/clickhouse-server:25.8
    environment:
      CLICKHOUSE_USER: app
      CLICKHOUSE_PASSWORD: ${DB_PASSWORD}
      CLICKHOUSE_DB: app
    volumes:
      - db:/var/lib/clickhouse
volumes:
  db:
```

HTTP clients use `http://db:8123`. Single-node ClickHouse is supported; replicated clusters are not yet.

### SQLite

No extra service is needed. Put your SQLite file in a mounted folder like `./data:/data` and moin finds and backs it up automatically.

## Restore

```bash
moin backup restore --app my-app --server my-server --to 20261127T130000Z-482913
```

`--to` accepts a backup ID, a UTC timestamp (`2026-11-27T14:07`), `undo-…`, or `before-sql`. Omit it in a terminal to pick from a list. Use `--db <name>` when an app has several databases and `--yes` in scripts.

SQLite and Postgres build beside the live database and swap atomically. MySQL, MariaDB, MongoDB, and ClickHouse stop the app, dump an undo copy, and reload, rolling back automatically if loading fails. MongoDB keeps `admin` and `config`; ClickHouse keeps its system databases.

## Undo a restore

Every restore saves the previous database as `undo-…` on the server for your `--keep` window:

```bash
moin backup restore --app my-app --server my-server --to undo-20261127T150000Z-382601
```

## Look at your data

Query SQLite, Postgres, MySQL, or MariaDB with nothing extra to install:

```bash
moin app sql --app my-app --server my-server --tables
moin app sql "SELECT id, email FROM users ORDER BY id DESC" --app my-app --server my-server
```

Queries are read-only by default (200 rows max; use `--limit 1000` or `--json`). Add `--write` to modify data: moin prints the query, asks for confirmation (`--yes` in scripts), takes a backup first (`--no-backup` skips), and runs in a transaction. Undo it with `--to before-sql`.

Note that MySQL and MariaDB commit DDL such as `ALTER` and `DROP` immediately.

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

This streams the encrypted backup over SSH and decrypts it on your laptop so your key never leaves your computer. Optional flags are `--db <name>`, `--out file` (or `--out -`), and `--key-file`.

## Your backups without moin

Backups live at `<path>/<server>/<app>/<database>/backups/` in your bucket. Open any file with age 1.3 or newer:

```bash
age -d -i key.txt 20261127T140000Z-118204.db.gz.age | gunzip > my-app.db
age -d -i key.txt 20261127T140000Z-118204.dump.age > my-app.dump
age -d -i key.txt 20261127T140000Z-118204.sql.gz.age | gunzip > my-app.sql
age -d -i key.txt 20261127T140000Z-118204.archive.gz.age > my-app.archive.gz
age -d -i key.txt 20261127T140000Z-118204.zip.age > my-app.zip
```

## Limits

MongoDB dumps collection by collection rather than point-in-time across collections. ClickHouse supports single-node setups only; replicated clusters are not supported yet.

## If it breaks

If the server crashes mid-restore, the atomic swap keeps your data intact and the daemon finishes or rolls back on restart. moin checks free disk space before starting backups, checks, or restores.

If your backup key is lost and the server is gone, nobody can open the backups—not even us. Keep it in your password manager.

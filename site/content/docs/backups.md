---
title: "Backups"
nav: "Backups"
description: "Automatic encrypted backups for PostgreSQL, SQLite, MySQL, MariaDB, MongoDB, ClickHouse, and opt-in app files to S3 (Cloudflare R2, AWS S3, Backblaze B2, Hetzner Object Storage), restore-tested every day."
group: "Docs"
order: 4
---

An untested backup is a guess. Every day, moin restores your newest backup into an empty throwaway container and reads it back before trusting it.

```text
┌───────────────────┐  ┌──────────────┐  ┌──────────────────┐  ┌──────────────────┐
│ Databases         │─▶│ Encrypt with │─▶│ Daily throwaway  │─▶│ Your S3 bucket   │
│ (auto-detected)   │  │ age (PQ)     │  │ container test   │  │ or moin cloud R2 │
└───────────────────┘  └──────────────┘  └──────────────────┘  └──────────────────┘
┌───────────────────┐  ┌──────────────┐  ┌──────────────────┐  ┌──────────────────┐
│ App files         │─▶│ Encrypt with │─▶│ Daily archive    │─▶│ Your S3 bucket   │
│ (files: true)     │  │ age (PQ)     │  │ integrity read   │  │ only             │
└───────────────────┘  └──────────────┘  └──────────────────┘  └──────────────────┘
```

## S3 bucket

Connect any S3-compatible bucket (Cloudflare R2, AWS S3, Backblaze B2, Hetzner Object Storage, or MinIO). Backups upload straight from your Linux VPS to your bucket.

```bash
moin backup set --server prod-1 --bucket my-backups
```

moin prompts for the S3 endpoint, access key, and secret key without storing them in shell history, tests write access, checks whether Object Lock is active ([Lock your bucket](#lock-your-bucket)), and generates your post-quantum `age` backup key if the server has none yet.

In scripts, pass the secret key on stdin alongside an existing public key:

```bash
echo "$SECRET_KEY" | moin backup set --server prod-1 \
  --endpoint https://<account>.r2.cloudflarestorage.com \
  --region auto \
  --bucket my-backups \
  --access-key "$ACCESS_KEY" \
  --public-key age1pq1…
```

Omit `--endpoint` for AWS S3 (`--region` defaults to `us-east-1`; optional `--path` sets a folder prefix). Credentials are stored root-only (`0600`) in `/etc/moin/config.yml`.

Want locked off-site database backups without configuring your own S3 bucket, or as a second un-deletable copy? Connect [moin cloud](/docs/cloud#a-backup-your-server-cant-delete):

```bash
moin cloud connect --server prod-1
moin backup set --server prod-1 --new-key
```

Without an S3 bucket or `moin cloud`, nothing is backed up and moin flags every database app with `!`.

### How often

Defaults are every `1h`, kept for `7d` (the 3 newest backups and the last verified backup are always retained). Override per app in `moin.yml` and run `moin app deploy`:

```yaml
app: shop
server: prod-1
backups: 15m   # hourly, daily, off, or a span >= 5m (e.g. 15m, 6h)
keep: 30d      # retention >= 1d (e.g. 7d, 30d)
files: true    # opt-in app files & volumes to your S3 bucket
```

## Databases

### Persistence vs. backups

moin separates state into two distinct layers:

1. **Persistence (Docker volumes):** Containers are ephemeral, so any data that must survive deploys needs an explicit Docker volume (bind mount or named volume) under `volumes:` in `compose.yml`. Deploys without `compose.yml` (`Dockerfile`, `--image`, or Railpack) are strictly stateless with zero hidden mounts.
2. **Backups (moin on top):** moin automatically backs up and daily test-restores database services in `compose.yml` (PostgreSQL, MySQL, MariaDB, MongoDB, ClickHouse) plus any SQLite database inside mounted `compose.yml` volumes (detected by reading the first 100 bytes for the exact `"SQLite format 3\0"` header and a valid page size). Setting `files: true` in `moin.yml` backs up all other files in your mounted volumes and bind mounts to your S3 bucket.

### How moin detects databases

moin uses two deterministic rules with zero magic annotations:

1. **Compose image allowlist:** Any service in `compose.yml` running an official image for **PostgreSQL**, **MySQL**, **MariaDB**, **MongoDB**, or **ClickHouse** is automatically backed up using its native dump tool inside the container.
2. **100-byte SQLite header check:** moin scans every mounted volume declared in `compose.yml` (bind mounts and named Docker volumes) and checks the first 100 bytes of each regular file for the `"SQLite format 3\0"` magic header and a valid page size. Declare your volume explicitly in `compose.yml` so SQLite files survive deploys and are backed up deterministically.

### Supported engines

| Engine | Detected images / files | Native dump tool | Notes |
| --- | --- | --- | --- |
| **PostgreSQL** | `postgres`, `postgis/postgis`, `pgvector/pgvector`, `timescale/timescaledb*`, `bitnami/postgresql` | `pg_dump -Fc` | Pin major version (e.g. `postgres:17`); daily restore checks require Postgres 10+ |
| **SQLite** | Any regular file matching the 100-byte `"SQLite format 3"` header in a mounted volume | `VACUUM INTO` + gzip | Mount the database directory under `volumes:` in `compose.yml` |
| **MySQL / MariaDB** | `mysql`, `mariadb`, `bitnami/mysql`, `bitnami/mariadb` | `mysqldump` / `mariadb-dump` + gzip | Requires `MYSQL_DATABASE` or `MARIADB_DATABASE` and root password env var |
| **MongoDB** | `mongo`, `bitnami/mongodb` | `mongodump --archive --gzip` | Dumps all databases; replica sets automatically add `--oplog` |
| **ClickHouse** | `clickhouse`, `clickhouse/clickhouse-server`, `bitnami/clickhouse` | `BACKUP ALL` zip | `ReplicatedMergeTree` restore checks run an embedded Keeper |

Redis and Valkey caches are not backed up. When an S3 bucket is configured, moin also backs up its own `/var/lib/moin/state.db` audit history every hour under `<path>/<server>/_state/backups/` (kept 7 days, minimum 3 copies).

## App files

Databases back up automatically. To back up uploaded files, media, and non-database Docker volumes for an app, set `files: true` in `moin.yml` and deploy:

```yaml
app: ghost
server: prod-1
files: true
```

Restore app files with `--db files`:

```bash
moin backup restore --app ghost --server prod-1 --db files --to <backup>
```

- **Included:** bind-mounted directories inside the app (like `./uploads` or `./data/content`) and named Docker volumes on app services.
- **Excluded:** database service volumes, SQLite files (`.db`, `-wal`, `-shm`, `-journal`, backed up separately via `VACUUM INTO`), `:ro` mounts, `tmpfs`, single-file mounts, host folders in `mounts:`, and escaping symlinks.
- **Storage & check:** uploaded to your S3 bucket only (never `moin cloud`) as `.tar.gz.age` on your app's schedule, verified daily by decrypting and reading every tar entry. Restoring clears target folders/volumes first while leaving SQLite files untouched and saving an undo copy.

## Restore

```bash
moin backup restore --app shop --server prod-1 --to 20261127T130000Z-482913
```

`--to` accepts a backup ID, a UTC timestamp (`2026-11-27T14:07`), or an `undo-…` ID. Omit `--to` in a terminal to pick interactively. Pass `--db <name>` when an app has multiple databases (`--db files` for app files), and `--yes` in scripts.

SQLite and PostgreSQL restore into a staging target beside the live database and switch atomically. MySQL, MariaDB, MongoDB, and ClickHouse pause the app briefly, save an undo copy, and reload. If a restore fails or the server crashes mid-restore, moin restores your previous data automatically.

### Undo a restore

Every restore writes an `undo-…` snapshot on the server retained for your `keep:` window:

```bash
moin backup restore --app shop --server prod-1 --to undo-20261127T150000Z-382601
```

### Download a backup

```bash
moin backup download --app shop --server prod-1 --backup 20261127T140000Z-118204
```

Streams the encrypted archive over SSH and decrypts on your computer so your private `age` key never touches the server. Optional flags: `--db <name>`, `--out <file|->`, and `--key-file`.

### When the server is gone

Add a fresh VPS, set app env vars, deploy from your repository, attach the same S3 bucket (or `moin cloud`), and restore using `--from <old-server>`:

```bash
moin server add root@198.51.100.4 --name prod-2
cd shop
moin env set --file prod.env --app shop --server prod-2
moin app deploy --server prod-2
moin backup set --server prod-2 --bucket my-backups --public-key age1pq1…
moin backup --app shop --server prod-2 --from prod-1
moin backup restore --app shop --server prod-2 --from prod-1 --to <backup>
```

moin prompts for your private `age` backup key (or pass `--key-file key.txt` / `--key-file -` in scripts).

## Lock your bucket

If an attacker compromises your VPS, they get the S3 credentials in `/etc/moin/config.yml`. S3 Object Lock in Compliance mode prevents even root (or you) from deleting or overwriting backups before the lock expires.

Set the lock duration to match your `keep:` window (7 days by default). moin tests lock enforcement using a tiny `moin-lock-check` object and prints `✓ Locked` or `! Not locked` in `moin backup --server prod-1`.

- **Cloudflare R2:** Bucket → Settings → Bucket lock rules → add a rule with an empty prefix for 7 days.
- **AWS S3 / Backblaze B2:** enable Object Lock at bucket creation, set Compliance retention to 7 days, and expire noncurrent versions after 1 day.
- **Hetzner Object Storage / MinIO:** enable Object Lock with a 7-day Compliance default retention rule (`mc mb --with-lock local/backups && mc retention set --default compliance 7d local/backups`).

## Your backup key

When you run `moin backup set --bucket`, moin generates a backup key on your computer, displays it once, asks you to paste it back, and decrypts a backup locally to verify it. Store it in your password manager.

- **Verify later:** `moin backup confirm --server prod-1` (supports `--key-file key.txt` or `--key-file -`).
- **Rotate:** `moin backup set --server prod-1 --new-key` (older backups still require the older key).
- **Share across servers:** pass `--public-key age1pq1…`. Your private key only streams over stdin during cross-server restores and is never written to the server.

### Encryption

Every backup is encrypted on the server before upload using [age](https://age-encryption.org) post-quantum hybrid encryption (ChaCha20-Poly1305 sealed with ML-KEM-768 + X25519).

Each backup is sealed to two recipients: the server's key (`/etc/moin/backup.key`, root-only) for daily restore checks and same-server restores, and your key (`AGE-SECRET-KEY-PQ-1…`), whose public half (`age1pq1…`) lives in `/etc/moin/config.yml`. Losing both the server and your private key makes backups permanently unreadable. See [What moin encrypts](/docs/security#what-moin-encrypts-and-with-what).

## Daily restore checks

```bash
moin backup --app shop --server prod-1
```

Shows storage destinations, Object Lock status, backup key status, the 10 newest backups (`--json` lists all), the last 10 daily restore checks, and which backup is `✓ checked`.

Once a day, `moin-daemon` restores the newest backup into a fresh, isolated throwaway container (same database image, no network, no live volumes, no app secrets) and reads every page or table before uploading. If the restore check fails, the broken backup is not uploaded, an alert fires, moin marks `! today's backup is not proven`, and it retries hourly until a check passes.

## Under the hood

```text
SQLite      VACUUM INTO temp ─▶ gzip ─▶ age
PostgreSQL  pg_dump -Fc ─▶ age
MySQL       mysqldump / mariadb-dump ─▶ gzip ─▶ age
MongoDB     mongodump --archive --gzip ─▶ age
ClickHouse  BACKUP ALL zip ─▶ age
App files   tar ─▶ gzip ─▶ age
```

Database credentials never leave their container; dumps execute via `docker exec`. Trigger an on-demand backup anytime with `moin backup add --app shop --server prod-1`. Existing apps also back up automatically before each deploy (`--no-backup` skips). moin verifies free disk space before every backup, restore check, and restore.

### Your backups without moin

Backups live at `<path>/<server>/<app>/<database>/backups/` in your S3 bucket. Decrypt any file independently with `age` 1.3+:

```bash
age -d -i key.txt <id>.db.gz.age | gunzip > app.db
age -d -i key.txt <id>.dump.age > app.dump
age -d -i key.txt <id>.sql.gz.age | gunzip > app.sql
age -d -i key.txt <id>.archive.gz.age > app.archive.gz
age -d -i key.txt <id>.zip.age > app.zip
age -d -i key.txt <id>.tar.gz.age | tar -xz
age -d -i key.txt <id>.sqlite.gz.age | gunzip > state.db   # server audit history in _state/backups/
```

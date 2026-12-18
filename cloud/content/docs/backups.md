---
title: "Backups"
description: "SQLite, Postgres, MySQL, MariaDB, MongoDB, ClickHouse and Redis. Encrypted, in your bucket or moin cloud. Every day one copy is restored and read."
group: "Servers and data"
order: 1
---

A backup you never restored is a hope. So every day moin restores one for real, and reads it, before it leaves the server.

## What moin backs up

Databases, not files.

- **SQLite**: every database file in a folder the app mounts, like `./data`.
- **Postgres**: every database in a service that runs a Postgres image. No password, no change to your `compose.yml`.
- **MySQL and MariaDB**: the database `MYSQL_DATABASE` or `MARIADB_DATABASE` names, in a service that runs the official `mysql` or `mariadb` image. No change to your `compose.yml`.
- **MongoDB**: every database in a service that runs the official `mongo` image. No change to your `compose.yml`.
- **ClickHouse**: every database in a service that runs the `clickhouse/clickhouse-server` or `clickhouse` image. No change to your `compose.yml`.
- **Redis and Valkey**: a service that runs the official `redis` or `valkey/valkey` image and mounts a volume at `/data`. That volume says it keeps data. Without it the Redis is a cache: it is empty after every deploy anyway, so moin does not back it up. `moin backups --app my-app --server my-server` lists it as `cache, not backed up`.

moin finds them by itself, also a database your app makes long after the deploy.

## The bucket

The copies go into a bucket you own, at any S3-compatible provider: Cloudflare R2, AWS S3, Backblaze B2, Hetzner and others. Never through us.

```bash
moin backups set --server my-server --bucket backups
```

moin asks for the endpoint, the access key and the secret key. The secret never lands in your shell history. The server writes a test file into the bucket. Only when that works does it keep the bucket. Then it tries to delete the file again, to see whether your bucket is [locked](#lock-your-bucket):

```text
✓ my-server backs up to backups. The first copies come within a minute
  See them with moin backups --server my-server
✓ Locked: a hacked server can't delete your copies.
```

Right after, moin shows your backup key, once, and asks you to paste it back. [Your backup key](#your-backup-key)

- In a script, pass `--endpoint`, `--bucket` and `--access-key`, and the secret key on stdin:

  ```bash
  echo "$SECRET_KEY" | moin backups set --server my-server --endpoint https://s3.example.com --bucket backups --access-key <access key>
  ```

  A script never sees a new backup key. Give the server one you have in the same call: add `--public-key age1pq1…`.

- `--region` is the bucket's region, default `us-east-1`. `--path` is a folder in the bucket. Leave `--endpoint` out for AWS S3.
- The key lives on the server, in `/etc/moin/config.yml`, readable only by root. [Server config](/docs/config#bucket)
- `moin backups --server my-server` shows what is set on top, never the secret. It checks the lock again, and `--json` says `"locked": true`.

Without a bucket and without [moin cloud](#copies-to-moin-cloud), moin copies nothing. `moin backups --server my-server` says so: `my-server has no bucket yet, and moin cloud does not keep its copies. Nothing is backed up.` And `moin` shows a `!` line for each app with a database: `my-app: no backup yet.`

`moin backups --server my-server` says on top where the copies go, your bucket, moin cloud or both, and when the daily check last restored a copy of every database:

```text
my-server
The copies of my-server go to moin cloud. It has no bucket of its own.
✓ The daily check last restored a copy of every database 3h ago.
✓ Every copy is encrypted for your backup key, which you confirmed: age1pq1…
```

## Lock your bucket

A hacker who takes your server has its keys to the bucket. With them, they could delete your copies too. A lock stops that. A locked bucket keeps every new file for some days, and nobody can delete it before. Not the server, not a hacker, not you.

moin checks it for you. Without a lock, `moin backups set --bucket` and `moin backups --server my-server` say:

```text
! Not locked: a hacked server could delete your copies.
  Turn on a lock: https://moin.run/docs/backups#lock-your-bucket
```

That is a hint, not an error. Your backups work either way. `moin` shows it as a grey line: `my-server: the bucket is not locked.`

Lock for 7 days. That is how long moin keeps a copy. Keep an app's copies longer with [`moin backups set`](#how-often)? Lock for as long, not longer.

Turn the lock on at your provider, below. Then run `moin backups --server my-server`. It checks again:

```text
✓ Locked: a hacked server can't delete your copies.
```

- The check leaves a small file in the bucket: `<path>/<server>/moin-lock-check`. Each check writes the same one. A bucket that refuses to overwrite it gets one more per check, with the time in its name. Each goes away when its lock ends.
- A lock means what it says. Nobody can delete a file before its days are up, also the provider's support. That is the point.
- Keys that may write but not delete are no lock. They can still write over a copy. So moin says Not locked.

### Cloudflare R2

1. Open the [Cloudflare dashboard](https://dash.cloudflare.com), then R2 Object Storage.
2. Click your bucket, then the Settings tab.
3. Find Bucket lock rules and click Add rule.
4. Name it `moin`. Leave the prefix empty. Retention: 7 days.
5. Click Save changes.

### AWS S3

A lock needs a new bucket.

1. Open the S3 console and click Create bucket.
2. Give it a name. Under Bucket Versioning, pick Enable.
3. Under Object Lock, pick Enable, and tick the box that you understand.
4. Click Create bucket.
5. Open the new bucket, then Properties. Under Object Lock, click Edit.
6. Default retention: Enable. Mode: Compliance. 7 days. Save changes.
7. Then Management, Create lifecycle rule. Apply it to all objects. Tick Permanently delete noncurrent versions of objects, after 1 day. Save. Without it, deleted copies stay hidden in the bucket and cost money.

Then `moin backups set --server my-server --bucket <name>` with the new bucket.

### Backblaze B2

1. Open Buckets and click Create a Bucket.
2. Give it a name. Files: Private. Object Lock: Enable.
3. Click Create a Bucket.
4. On the new bucket, click Object Lock. Default retention: Compliance, 7 days. Update.
5. Click Lifecycle Settings. Pick Keep prior versions for this number of days: 1. Update.

### MinIO

Make a new bucket with a lock, then give it 7 days, with MinIO's `mc` tool:

```bash
mc mb --with-lock local/backups
mc retention set --default compliance 7d local/backups
```

## Copies to moin cloud

No bucket of your own? With a paid [moin cloud](/docs/cloud#a-copy-your-server-cant-delete) workspace, the copies go there. With a bucket, they go to both.

```bash
moin watcher connect --server my-server
moin backups set --server my-server --new-key
```

- **What goes**: every scheduled copy of every database, on the [schedule](#how-often).
- **Encrypted with your key**: on the server, for the server's key and [your backup key](#your-backup-key). moin cloud can't read a copy. A restore from moin cloud needs your key, so make it first: `moin backups set --server my-server --new-key`.
- **Proven first**: the first copy of each day is restored and read on your server before it leaves. A copy that does not restore is not uploaded. [The daily check](#the-daily-check)
- **Out of reach**: your server can add a copy there. It can never read, list or delete one. Each stays 14 days.
- **Restore**: `moin backups --app my-app --server my-server` lists them beside the copies in your bucket, WHERE says `moin cloud`. `moin backups restore --app my-app --server my-server --to <copy>` puts one back, also on a new server. [Restore from moin cloud](/docs/cloud#a-copy-your-server-cant-delete)

Without a bucket there is no copy before a deploy, and no `moin backups add`: it copies into your bucket. `moin backups` and `moin backups restore` work with the copies in moin cloud too, and `moin backups confirm` confirms your key with a fresh copy.

## Encryption

Every copy is encrypted on the server before it leaves, with [age](https://age-encryption.org) and post-quantum keys. Your bucket only ever holds encrypted copies.

A post-quantum key is two keys in one: ML-KEM-768, made to hold against a quantum computer, and X25519, the classic one. To open a copy without the key, someone has to break both. So a copy taken today stays closed, even for someone who keeps it until such a computer exists.

Each copy opens with either of two keys:

- **The server's key.** The server makes it before its first copy, in `/etc/moin/backup.key`, root only. The daily check and a restore open the copies with it.
- **Your backup key.** It is made on your laptop and shown to you once. The server only gets its public half, `age1pq1…`. With it, the server can write copies for you, but never read one.

When the server is gone, its key is gone with it. Then only your key opens its copies. So keep it in your password manager.

Everything else moin encrypts: [What moin encrypts, and with what](/docs/security#what-moin-encrypts-and-with-what).

### Keys from before

Before post-quantum keys, both keys were X25519 alone: your key started with `AGE-SECRET-KEY-1`, its public half with `age1`. moin now opens only copies made with post-quantum keys.

- `moin update --server my-server` makes your new key with you, on a terminal, right after the update. It is shown once, and you paste it back, as below. Paste the old one by mistake and moin says so: `that is your old key. moin needs the new one, it starts with AGE-SECRET-KEY-PQ-1`. In the few seconds between the update and your new key, a copy is for the server's key alone.
- In a script, give it one you have: `moin update --server my-server --public-key age1pq1…`. Without either, it stops before anything changes. The same line runs again as it is: a server that has the key just updates.
- The server's own key is new too. Its old one is gone, so moin no longer opens a copy from before. Take a fresh backup right after the update: `moin backups add --app my-app --server my-server`.
- A copy from before opens only by hand, with your old key and the `age` tool: `age -d -i old-key.txt <copy>`, as in [your copies without moin](#your-copies-without-moin). Keep your old key until those copies expire.

## Your backup key

`moin backups set --bucket` makes it for a server that has none yet, on a terminal:

```text
Your backup key for my-server. It is shown once.
Every copy is encrypted before it leaves the server. When the server is gone,
only this key reads the copies. Keep it in your password manager.

  AGE-SECRET-KEY-PQ-1…

✓ Paste your backup key, to confirm that you have it: hidden
✓ Your key opens every copy of my-server
```

To confirm it, moin takes a fresh copy of the server's smallest database. It fetches that copy as it lies in the bucket, and opens and reads it on your laptop, with the key you pasted. A server without a bucket, whose copies go to moin cloud, sends the fresh copy straight, encrypted as it would leave. Only then does the server note that you have the key.

- Until you confirm it, `moin` shows a `!` line: `my-server: your backup key is not confirmed.` Confirm it later with `moin backups confirm --server my-server`. `--key-file key.txt` reads the key from a file, `--key-file -` from stdin.
- `moin backups --server my-server` says on top whether every copy is encrypted for a key you confirmed, and shows its public half.
- `moin backups set --server my-server --new-key` makes a new key. The copies made so far only open with the old one, so it asks first.
- A new key is shown only on a terminal, never in a script's log. Without one, moin stops.
- One key for several servers: `moin backups set --server staging --public-key age1pq1…` with the public half of the key you have. `moin backups --server production` shows it.
- Your key goes to the server only for a restore that needs it, on stdin, never on a command line. The server uses it for that restore and writes it nowhere.

## See your backups

```bash
moin backups --app my-app --server my-server
```

On top, where the copies of the server go, and your backup key. Then every database of the app, its copies, the last 10 restore checks, and which copy the last check proved: it says `✓ checked`, or `checked` off a terminal. WHERE says where a copy lies: `bucket` or `moin cloud`. After a [rename](#a-new-name), a copy from before says `bucket · shop-server/`: it lies in the folder of the old name.

`moin backups` alone shows every app on every server, each under its name and server. `--app` and `--server` narrow it: `moin backups --server my-server` shows the apps of one server.

```text
my-server
BUCKET    ENDPOINT                 REGION   PATH   ACCESS KEY
backups   https://s3.example.com   auto     moin   AKIA…
✓ Locked: a hacked server can't delete your copies.
✓ Every copy is encrypted for your backup key, which you confirmed: age1pq1…

my-app on my-server
A copy every 1h, each kept 7d.

/data/my-app.db
  ✓ Checked 3h ago: the copy marked checked restored and read fine

COPY                      WHERE    TAKEN    SIZE
20261127T140000Z-118204   bucket   7m ago   2.1 MB
20261127T130000Z-482913   bucket   1h ago   2.1 MB   ✓ checked

CHECKED   COPY                      RESULT
3h ago    20261127T130000Z-482913   ✓ restored
27h ago   20261126T130000Z-730551   ✓ restored

  Go back to one with moin backups restore --app my-app --server my-server --to <copy>
```

A SQLite database is named by its path in the container. Every other database by its service, like `postgres-db`, `mysql-db`, `mongo-db`, `clickhouse-events` or `redis-queue`.

It lists the newest 10 copies. `--json` lists them all. A copy from before every copy was encrypted says `not encrypted` next to its size, until it expires.

## How often

A copy every hour, each kept for 7 days. The three newest copies always stay, and so does the copy the last check restored. `moin backups --app my-app --server my-server` shows the schedule under the app's name. Each app has its own. Set another one:

```bash
moin backups set --app my-app --server my-server --every 15m --keep 30d
```

- `--every` takes a copy that often: 5 minutes at least, like `15m`, `1h` or `1d`.
- `--keep` keeps each copy that long: 1 day at least, like `7d` or `30d`.
- Give one of them, and the other stays as it is.
- It counts within a minute. Nothing restarts.

It lands in the server's [config](/docs/config#backups), next to the comments you wrote there:

```yaml
backups:
  apps:
    my-app:
      every: 15m
      keep: 30d
```

## How a copy is made

```text
SQLite:   VACUUM INTO a temp file ─▶ gzip ─▶ age ─▶ a file on the server
Postgres: pg_dump ─▶ age ─▶ a file on the server
MySQL:    mysqldump or mariadb-dump ─▶ gzip ─▶ age ─▶ a file on the server
MongoDB:  mongodump, gzipped ─▶ age ─▶ a file on the server
ClickHouse: BACKUP into a zip ─▶ age ─▶ a file on the server
Redis:    redis-cli --rdb ─▶ gzip ─▶ age ─▶ a file on the server
Then:     the first copy of the day is restored and read ─▶ your bucket, moin cloud
```

Each makes a clean copy while your app keeps running.

- **SQLite** needs room on the disk for one copy, for a moment. moin looks first.
- **Postgres** copies run inside your Postgres container, so no password leaves it. Every database in it gets its own copies.
- **MySQL and MariaDB** copies run inside your database container too, with the dump tool of your own image. One consistent state, with routines, triggers and events. moin logs in as root with the `MYSQL_ROOT_PASSWORD` or `MARIADB_ROOT_PASSWORD` of the service. It reads the password inside the container, so it never leaves it.
- **MongoDB** copies run inside your MongoDB container, with the `mongodump` of your own image. One copy holds every database of the service. moin logs in with the `MONGO_INITDB_ROOT_USERNAME` and `MONGO_INITDB_ROOT_PASSWORD` of the service, if it has them. The password never leaves the container. MongoDB dumps one collection after the other, so writes during a copy can land in one collection and miss another.
- **ClickHouse** copies are made by ClickHouse's own `BACKUP`. One copy holds every database of the service. ClickHouse writes the zip into the `backups` folder of its data first, so its disk needs room for one copy, for a moment. moin reads the zip out and removes it. The official image allows that folder as it comes. A config of your own that sets `backups` must keep `<allowed_path>backups</allowed_path>`. moin logs in with the `CLICKHOUSE_USER` and `CLICKHOUSE_PASSWORD` of the service, if it has them. Tables that only point somewhere else, like Kafka or MySQL tables, come back as tables without data. Replicated tables need their Keeper, so their check fails.
- **Redis and Valkey** copies are the dump Redis sends a replica, fetched with the `redis-cli` of your own image. It works with dumps, with an append only file and with both. The dump lies in `/data` for a moment, so that volume needs room for one copy. A Redis with a password: moin reads it from `--requirepass` in the `command` of the service. A password in a config file it cannot see, so set `REDISCLI_AUTH` in the `environment` of the service then.

A copy on the spot, before something risky:

```bash
moin backups add --app my-app --server my-server
```

```text
copying /data/my-app.db
✓ Copied /data/my-app.db of my-app: 20261127T140000Z-118204
```

Every deploy takes one too, just before the new release touches the data. If that copy fails, the deploy stops, so the way back is never missing. `moin deploy` with `--no-copy` deploys all the same. A rollback goes on without it.

## The daily check

The first copy of each day is checked before it leaves the server. moin opens it with the server's key and restores it into a throwaway database on your server. It reads every page or every row. Then it drops it. Only then does the copy go up, the very bytes that were read.

For Postgres, MySQL, MariaDB, MongoDB, ClickHouse and Redis the check runs a mirror of your service. It is a container of its own on your server. It has the same image as yours. It runs the same `entrypoint:` and `command:`, like `postgres -c shared_preload_libraries=pgaudit`. moin asks Docker for them. So the mirror is set up like your live database. It has no network. It has none of your data and none of your `environment:`. Where the image wants a password, the mirror gets one of its own. A MongoDB that runs as a replica set, like `mongod --replSet rs0`: its mirror sets itself up as the one member. The check never touches your live database. moin removes the mirror when it is done.

A mirror that does not start stops the check at once. One that needs a file of your service, like a config file you mount, does not start. Then the check says it could not check. The copy still goes up.

Of your Postgres, the check only reads its roles, without their passwords: a copy uses them but does not hold them. The check needs Postgres 10 or newer. Older ones are backed up, not checked.

So "backed up" means: copied, restored and read. The check needs room on the disk for one more copy, for a while.

A database copied less often than once a day: on the days between, moin restores its newest copy from your bucket. The copy before a deploy and one from `moin backups add` go up right away, without the check.

If it fails:

- That copy is not uploaded.
- You get an alert: `<app>: the restore check of <database> failed`.
- `moin backups --app my-app --server my-server` shows it with a ✗, and the last copy that did restore.
- `moin` shows it with a `!`: `my-app: today's backup is not proven. Last proven copy: Nov 26 14:00 UTC.`
- The next copy, an hour later, is checked before it leaves too, until one restores.

## Restore

```bash
moin backups restore --app my-app --server my-server --to 20261127T130000Z-482913
```

`--to` names what to go back to, always: a copy from `moin backups --app my-app --server my-server`, or a time in UTC like `--to 2026-11-27T14:07`. Then moin takes the newest copy at or before it. Without `--to`, moin lists the newest copies and stops, with the command to type:

```text
✗ moin backups restore needs --to. Type: moin backups restore --app my-app --server my-server --to <copy>. The newest copies of my-app on my-server:
  20261127T140000Z-118204  bucket  /data/my-app.db  7m ago
  20261127T130000Z-482913  bucket  /data/my-app.db  1h ago
```

An app with several databases: `--db <name>` names one.

A restore never changes your data in place:

1. moin builds the database beside the live one. Your app keeps running.
2. It stops the app for one quick switch, and starts it again.
3. It keeps the database from before, as the undo.

MySQL, MariaDB, MongoDB, ClickHouse and Redis cannot switch a database in one step. So there moin stops the app, keeps the live database as the undo, a dump on the server, and loads the copy. If the load fails, the undo goes back in and your data is as it was.

A MongoDB restore replaces every database of the service but `admin` and `config`. So the users of your MongoDB stay as they are. A ClickHouse restore replaces every database of the service but ClickHouse's own. A Redis restore starts a second Redis with the copy next to yours and has yours take all its data, as a replica does. Your Redis keeps running and writes its own files.

A restore replaces live data, so moin asks first. Scripts pass `--yes`.

```text
✓ Put the data of my-app back to 20261127T130000Z-482913? The app stops for a moment. yes
restoring /data/my-app.db to 20261127T130000Z-482913
✓ /data/my-app.db of my-app is back at 20261127T130000Z-482913
  Undo it with moin backups restore --app my-app --server my-server --to undo-20261127T150000Z-382601
```

## Undo a restore

```bash
moin backups restore --app my-app --server my-server --to undo-20261127T150000Z-382601
```

Every restore keeps the data from right before it. `moin backups --app my-app --server my-server` lists it as `undo-…`, `before a restore`, with WHERE `server`. Going back to it is a restore too, so you can undo the undo.

An undo stays as long as the copies do: 7 days, unless [`moin backups set --keep`](#how-often) says otherwise.

## Look at your data

```bash
moin sql --app my-app --server my-server --tables
moin sql "SELECT id, email FROM users ORDER BY id DESC" --app my-app --server my-server
```

```text
id   email
42   ada@example.com
41   NULL
```

- It asks the database your app runs on: SQLite, Postgres, MySQL or MariaDB. Nothing to install, no port to open. moin reads a SQLite file itself. Postgres and MySQL are asked by the client in their own container.
- It only reads. A statement that would change something fails, and says so.
- 200 rows come back at most. `--limit 1000` takes more. A long value is cut in the table. `--json` prints all of it.
- An app with several databases: moin asks which one, or `--db <name>` names it, as `moin backups --app my-app --server my-server` lists them.

To change data, add `--write`:

```bash
moin sql "UPDATE users SET plan = 'pro' WHERE id = 42" --app my-app --server my-server --write
```

```text
  UPDATE users SET plan = 'pro' WHERE id = 42
✓ Run this on my-app? moin takes a copy of the database first. yes
copying postgres-db
running the statement
✓ 1 row changed in postgres-db of my-app
  Undo it with moin backups restore --app my-app --server my-server --to before-sql
```

1. moin shows the statement and asks. Scripts pass `--yes`.
2. It takes a copy of the database into your bucket, like `moin backups add`.
3. It runs the statement in one transaction. If it fails, nothing changed. One exception: MySQL and MariaDB keep a `CREATE`, `ALTER` or `DROP` right away.
4. `moin backups restore --app my-app --server my-server --to before-sql` goes back to the copy from before your last write. It is a restore: what the app wrote since goes too.

A server without a bucket has no place for the copy. Set one, or write without a copy: `--no-copy`.

## When the server is gone

Your copies are in your bucket, and your backup key opens them. Add a new server, here `new`, and deploy the app there:

```bash
moin servers add root@198.51.100.4 --name new
cd my-app
moin deploy --app my-app --server new
moin backups set --server new --bucket backups
moin backups --app my-app --server new --from my-server
moin backups restore --app my-app --server new --from my-server --to <copy>
```

- `moin backups set --server new --bucket backups` takes the same bucket. Give it the key of your other server with `moin backups set --server new --public-key age1pq1…`, or take a new one.
- `--from my-server` reads the copies the server `my-server` made, under its name: in the bucket, and in moin cloud.
- The new server's own key can't open the old copies, so moin asks for your backup key. `--key-file key.txt` reads it from a file, `--key-file -` from stdin.
- In a script, add `--key-file` and `--yes`.

With [moin cloud](/docs/cloud#a-copy-your-server-cant-delete), the same commands show and restore the copy your server could not delete. Its WHERE is `moin cloud`, and it always asks for your backup key.

## Download a copy

```bash
moin backups download --app my-app --server my-server --copy 20261127T140000Z-118204
```

The copy comes to your laptop as a file you can open: `my-app-20261127T140000Z-118204.db`.

- `--copy` names the copy, always: one from `moin backups`. Without it, moin lists the newest copies and stops, like a restore.
- The server sends the copy as it lies in the bucket, encrypted, over SSH. Your backup key opens it on your laptop. It never goes to the server, and no link is made.
- What you get: a SQLite file, a Postgres dump (`.dump`, for `pg_restore`), a gzipped MySQL dump (`.sql.gz`), a gzipped MongoDB archive (`.archive.gz`), a ClickHouse zip (`.zip`), or a gzipped Redis snapshot (`.rdb.gz`).
- The copy names its database. `--db <name>` narrows it to one.
- `--out file` names the file. `--out -` writes it to stdout.
- moin asks for your backup key and does not show it. `--key-file key.txt` reads it from a file, `--key-file -` from stdin.
- Only copies in the bucket download.

## A new name

```bash
moin servers rename web-2 --server shop-server
```

A bucket can't rename a folder, and a locked copy can't move. So nothing moves:

- New copies go to the folder of the new name, `<path>/web-2/`.
- The copies from before stay in `<path>/shop-server/`. They expire on the app's schedule, like every copy. Until then `moin backups` lists them, and restore and download take them.
- The old name goes to `former_names` in the server's [config](/docs/config). When its folder has no copy left, moin takes it out.

## Your copies without moin

The copies of a database are in `<path>/<server>/<app>/<database>/copies/` in your bucket. Each is an [age](https://age-encryption.org) file. Put your backup key in a file, `key.txt`, and open a copy with the `age` tool, version 1.3 or newer:

```bash
age -d -i key.txt 20261127T140000Z-118204.db.gz.age | gunzip > my-app.db
age -d -i key.txt 20261127T140000Z-118204.dump.age > my-app.dump
age -d -i key.txt 20261127T140000Z-118204.sql.gz.age | gunzip > my-app.sql
age -d -i key.txt 20261127T140000Z-118204.archive.gz.age > my-app.archive.gz
age -d -i key.txt 20261127T140000Z-118204.zip.age > my-app.zip
age -d -i key.txt 20261127T140000Z-118204.rdb.gz.age | gunzip > dump.rdb
```

A SQLite copy, `.db.gz.age`, is then a file for `sqlite3`. A Postgres copy, `.dump.age`, is a `pg_dump -Fc`: `pg_restore` puts it into any Postgres. A MySQL or MariaDB copy, `.sql.gz.age`, is plain SQL: `mysql` or `mariadb` loads it. A MongoDB copy, `.archive.gz.age`, is an archive of `mongodump`: `mongorestore --archive=my-app.archive.gz --gzip` loads it. A ClickHouse copy, `.zip.age`, is a zip of `BACKUP`: put it in the `backups` folder of a ClickHouse and run `RESTORE ALL FROM File('my-app.zip')`. A Redis copy, `.rdb.gz.age`, is a `dump.rdb`: a Redis without an append only file loads it from its data folder when it starts. You need no moin for any of them.

## Limits

- **MongoDB copies are not one point in time across collections.** MongoDB dumps one collection after the other. A write during the copy can land in one collection and miss another. For most apps that is fine.
- **ClickHouse clusters with replicated tables are not supported yet.** A single ClickHouse server is.
- **A Redis password that is only in a config file is not found.** Put it in the `command` of the service, as `--requirepass`, or set `REDISCLI_AUTH` in its `environment`.

## If it breaks

- **The server dies during a restore.** The switch is one step, so the database is whole either way. When the daemon starts again, it finishes or rolls back, and tells you.
- **The disk is too full.** moin checks for room before a copy, a check or a restore, and says so instead of starting.
- **The server is gone.** Your copies are in your bucket, and your backup key opens them. [When the server is gone](#when-the-server-is-gone)
- **The backup key is lost, and the server is gone.** Then nobody can open the copies, not even us. Keep the key in your password manager.

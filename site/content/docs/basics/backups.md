---
title: "What a backup is"
nav: "Backups"
description: "A backup you never restored is a hope. The 3-2-1 idea in plain words. What moin does: a check every day. Your own key. A backup at moin cloud."
group: "Basics"
order: 11
---

A backup is a copy of your data somewhere else that brings it back when the original breaks. A copy that does not come back is no backup.

```text
┌─────────┐   ┌────────────┐   ┌───────────────────────────┐
│ Your    │──▶│ Database   │──▶│ Volume (live data)        │
│ app     │   │            │   │ stays on your server      │
└─────────┘   └─────┬──────┘   └───────────────────────────┘
                    │
                    │ hourly, tested every day
                    ▼
              ┌────────────────────────────────────────────┐
              │ Locked backup (off your server)            │
              │ encrypted copy in bucket or moin cloud     │
              └────────────────────────────────────────────┘
```

## Test it

Backups fail quietly: an empty file, a half-written backup file, a missing password, or the wrong database. You only notice on the day you need it.

A backup is only real after you restore it and read what came back.

## The 3-2-1 idea

```text
3 copies of your data
2 different kinds of places
1 of them far away
```

- **3 copies:** your live data plus two backups, in case one copy breaks.
- **2 kinds of places:** not two folders on one disk, for example a disk and an online storage bucket (like S3 or R2).
- **1 far away:** another provider, so a lost account or dead server does not take everything.

## What goes wrong

- **Wrong rows deleted:** an hourly backup from an hour ago saves you.
- **Bad deploy:** restore the backup from right before it.
- **Dead disk or lost server:** needs a copy off that server.
- **Hacked server:** needs a copy the server cannot delete.

Provider snapshots live at the same provider and are hard to verify. They do not replace tested database backups.

## What moin does

moin finds SQLite, Postgres, MySQL, MariaDB, MongoDB, and ClickHouse databases and backs them up every hour.

```bash
moin backup set --server my-server --bucket backups
```

Use an S3-compatible bucket at another provider. Full details: [Backups](/docs/backups).

By default, moin backs up databases. To back up uploaded files and app volumes to your bucket too, turn it on per app with `moin backup files on --app my-app --server my-server`.

Every day, moin proves a backup works:

1. moin takes the first backup of the day.
2. It restores it into a throwaway database on your server.
3. It reads every page or row.
4. It deletes the throwaway database.

If a check fails, moin alerts you and prints a `!` line.

```bash
moin backup --app my-app --server my-server
```

```text
/data/my-app.db
  ✓ Checked 3h ago. It restored and read fine.
```

## Your key

Every backup is encrypted on the server before upload. Two keys open it:

- **The server's key:** used for daily restore checks.
- **Your backup key:** shown once when you set the bucket. Save it in your password manager.

If the server is gone, only your key opens the backups. moin makes you paste it back once and tests it against a real backup on your computer.

## Locked copies

A hacked server holds its bucket key and could delete backups unless they are locked.

[moin cloud](/docs/cloud#a-backup-your-server-cant-delete) keeps a locked backup your server can add to but never delete. It is encrypted for your key, so nobody else can read it.

## Restore

```bash
moin backup restore --app my-app --server my-server --to <backup>
```

Pick a backup from `moin backup`. SQLite and Postgres restore beside the live database, swap in one step, and keep the old data as an undo. MySQL, MariaDB, MongoDB, and ClickHouse pause the app briefly. [Restore](/docs/backups#restore)

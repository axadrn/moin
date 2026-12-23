---
title: "Databases"
description: "Copy-paste compose lines for Postgres, MySQL, MariaDB, MongoDB and ClickHouse. moin finds each one and backs it up."
group: "Apps"
order: 3
---

Your app needs a database. Copy its lines into your `compose.yml`. moin finds the database by its image and backs it up on a [schedule](/docs/backups#how-often). No change for moin.

Set the password first, then deploy:

```bash
moin env set DB_PASSWORD --app my-app --server my-server
moin app deploy --app my-app --server my-server
```

moin asks for the value and never shows it. `${DB_PASSWORD}` takes it in `compose.yml`. [Env vars](/docs/deploy#env-vars)

Pin the major version, like `postgres:17`. A new major version needs an upgrade of the data. A tag like `latest` would bring one on any deploy.

## Postgres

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

- moin backs up every database of the service. Also one your app makes later.
- `postgis/postgis`, `pgvector/pgvector` and `timescale/timescaledb` work the same.
- `moin app sql` reads it. [Look at your data](/docs/backups#look-at-your-data)

## MySQL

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

- Set `DB_ROOT_PASSWORD` too: `moin env set DB_ROOT_PASSWORD --app my-app --server my-server`. moin logs in as root.
- moin backs up the database `MYSQL_DATABASE` names. Without it, there is no backup.
- `moin app sql` reads it.

## MariaDB

The same lines as MySQL, with `image: mariadb:11`. The `MYSQL_` names work. So do `MARIADB_ROOT_PASSWORD` and `MARIADB_DATABASE`.

## MongoDB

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

- moin backs up every database of the service in one backup.
- `moin app sql` reads SQLite, Postgres and MySQL only. Use the shell of MongoDB: `moin app exec --app my-app --server my-server --service db -- mongosh -u root -p`.
- Writes during a backup can land in one collection and miss another. [Limits](/docs/backups#limits)

## ClickHouse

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

- Port 9000 is ClickHouse's own protocol. A client over HTTP takes `http://db:8123`.
- moin backs up every database of the service in one backup. Its disk needs room for one backup, for a moment.
- `moin app sql` reads SQLite, Postgres and MySQL only. Use the client of ClickHouse: `moin app exec --app my-app --server my-server --service db -- clickhouse-client`.
- One ClickHouse server, no cluster with replicated tables. [Limits](/docs/backups#limits)

## SQLite

No service. Put the file in a folder the app mounts, like `./data:/data`. moin backs up every SQLite file in it. [Deploy](/docs/deploy#what-moin-reads-from-composeyml)

## Not Redis or Valkey

moin does not back them up. They hold a cache or a queue, which your app fills again. [What moin backs up](/docs/backups#what-moin-backs-up)

## See the backups

```bash
moin backup --app my-app --server my-server
```

It lists each database moin found, and its backups. No bucket yet? [The bucket](/docs/backups#the-bucket)

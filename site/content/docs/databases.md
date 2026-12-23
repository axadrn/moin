---
title: "Databases"
description: "Copy-paste compose.yml snippets for Postgres, MySQL, MariaDB, MongoDB, and ClickHouse. moin finds and backs up each automatically."
group: "Run"
order: 3
---

Paste a snippet into your `compose.yml`, set the password, and deploy. moin detects the database by image and backs it up automatically. [Backups](/docs/backups)

```bash
moin env set DB_PASSWORD --app my-app --server my-server
moin app deploy --app my-app --server my-server
```

Always pin the major version (like `postgres:17`), never `latest`.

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

Also works with `postgis/postgis`, `pgvector/pgvector`, and `timescale/timescaledb`. Query with `moin app sql`.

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

Set `DB_ROOT_PASSWORD` too (`moin env set DB_ROOT_PASSWORD --app my-app --server my-server`). moin backs up `MYSQL_DATABASE`. Query with `moin app sql`.

## MariaDB

Same as MySQL with `image: mariadb:11`. Both `MYSQL_*` and `MARIADB_*` env names work.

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

Backs up every database in the service. Shell: `moin app exec --app my-app --server my-server --service db -- mongosh -u root -p`. [Limits](/docs/backups#limits)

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

HTTP clients use `http://db:8123`. Shell: `moin app exec --app my-app --server my-server --service db -- clickhouse-client`. Single-node only. [Limits](/docs/backups#limits)

## SQLite

No database service needed. Store the file in a mounted folder like `./data:/data` and moin finds and backs it up automatically.

## Not Redis or Valkey

Caches and queues aren't backed up. [What moin backs up](/docs/backups#what-moin-backs-up)

## Verify

```bash
moin backup --app my-app --server my-server
```

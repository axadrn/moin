---
title: "Switch to moin"
nav: "Switch to moin"
description: "Move an app from Coolify, Dokploy, Kamal, CapRover, or Dokku to moin: env vars, database, files, and domain."
group: "Docs"
order: 5
---

Use a new server. Your old tool and moin both need ports 80 and 443, and a moin deploy stops when another program holds them. The old app stays as it is until the new one works.

In the examples, `old` is your old server, `new` is your new one, and `<container>` is a name from `docker ps` on the old server.

## 1. Deploy on the new server

```bash
moin server add root@new --name prod-1
cd shop
moin init
```

Keep your `Dockerfile` or Compose file, or pick [another build](/docs/deploy#which-build). Leave the domains empty for now: you get a free `sslip.io` address. If your database was a separate service in the old tool, [add it to `compose.yml`](/docs/deploy#compose-with-postgres) and commit that. Use `expose` instead of `ports`.

Copy the env values:

```bash
ssh root@old "docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' <container>" > prod.env
```

Keep `prod.env` out of Git. Delete the lines that are not yours, like `PATH`. Change `DATABASE_URL` to the new database. Then:

```bash
moin env set --file prod.env --app shop --server prod-1
git add moin.yml && git commit -m "add moin.yml"
moin app deploy
```

If moin offers to close public SSH, say no until the move is done.

## 2. Copy the data

Stop the old app first, so nothing writes anymore. Keep its database running.

**Postgres**, with user `app`, database `app`, and service `db`. Use the same major version on both servers:

```bash
ssh root@old docker exec <container> pg_dump -U app -Fc app > shop.dump
moin app exec --app shop --server prod-1 --service db -- pg_restore --clean --if-exists --no-owner --no-acl -U app -d app < shop.dump
```

**MySQL**. For MariaDB, use `mariadb-dump`, `mariadb`, and `MARIADB_ROOT_PASSWORD`:

```bash
ssh root@old 'docker exec <container> sh -c "MYSQL_PWD=\$MYSQL_ROOT_PASSWORD mysqldump -uroot --single-transaction app"' > shop.sql
moin app exec --app shop --server prod-1 --service db -- sh -c 'MYSQL_PWD=$MYSQL_ROOT_PASSWORD mysql -uroot app' < shop.sql
```

**Files and SQLite**. The first command shows the folders on the old server. The third one replaces everything in the new folder:

```bash
ssh root@old "docker inspect -f '{{range .Mounts}}{{println .Source .Destination}}{{end}}' <container>"
moin app stop --app shop --server prod-1
ssh root@old tar -C <old-folder> -cz . | ssh root@new 'cd /var/lib/moin/apps/shop/volumes/data && find . -mindepth 1 -delete && tar --numeric-owner -xz'
moin app start --app shop --server prod-1
```

`volumes/data` belongs to `./data` in your [volumes](/docs/apps#volumes). A named volume `data` is in `/var/lib/docker/volumes/shop_data/_data`.

Now run `moin app restart --app shop --server prod-1` and test the app on its free address.

## 3. Move the domain

1. Write your domain into `moin.yml`, commit, and run `moin app deploy`.
2. Point the `A` record at the new server. The certificate comes by itself.
3. [Turn on backups](/docs/getting-started#5-turn-on-backups) and run `moin backup add --app shop --server prod-1`.
4. Turn the old server off when `moin backup --app shop --server prod-1` shows `✓ checked`. The check runs once a day.

## Where your old tool keeps things

| Tool | Env values | Build | Data |
| --- | --- | --- | --- |
| Coolify | [Environment Variables → Developer view](https://coolify.io/docs/applications/configuration/environment-variables), as `.env` lines | [Dockerfile, Compose, or Railpack](https://coolify.io/docs/applications/builds/overview). Nixpacks: use `railpack` | [Docker volumes](https://coolify.io/docs/core/persistent-storage/storage-mounts/volume-mounts), the name starts with the resource UUID |
| Dokploy | [Environment tab](https://docs.dokploy.com/docs/core/applications) | [Dockerfile or Railpack](https://docs.dokploy.com/docs/core/applications/build-type), or Compose. Nixpacks: use `railpack` | [Docker volumes, or the `../files` folder](https://docs.dokploy.com/docs/core/docker-compose) of a Compose app |
| Kamal | [`env` in `config/deploy.yml`, and `.kamal/secrets`](https://kamal-deploy.org/docs/configuration/environment-variables/). [`kamal secrets print`](https://kamal-deploy.org/docs/commands/secrets/) shows them | [Dockerfile](https://kamal-deploy.org/docs/configuration/builders/) | [`directories` and `volumes`](https://kamal-deploy.org/docs/configuration/accessories/) in `config/deploy.yml` |
| CapRover | [In the app's service configuration](https://caprover.com/docs/applications). Use `docker inspect` as above | [The Dockerfile named in `captain-definition`](https://caprover.com/docs/deployments/captain-definition) | [Persistent Directories](https://caprover.com/docs/data-persistence) in the app's settings |
| Dokku | [`dokku config:export shop`](https://dokku.com/docs/configuration/environment-variables/) | [Dockerfile](https://dokku.com/docs/deployment/builders/dockerfiles/). Buildpacks: use `railpack` | [`dokku storage:list shop`](https://dokku.com/docs/advanced-usage/persistent-storage/) |

**No Git repo?** Make a folder, run `git init`, and save and commit your Compose file there. For a single image, pick `image` as the source in `moin init`. The [catalog](/docs/catalog) has ready files for many open-source apps.

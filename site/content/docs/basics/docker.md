---
title: "Docker and compose"
nav: "Docker"
description: "Image and container and volume and compose.yml in one page. How your app runs on the server. How moin builds an app that has no Dockerfile."
group: "Basics"
order: 6
---

Docker packs your app and everything it needs (runtime, libraries, settings) into one box that runs the same on every Linux server.

## Four words

```text
┌───────────────┐   ┌────────────────┐   ┌─────────────────┐
│ Image         │──▶│ Container      │──▶│ Volume          │
│ built from    │   │ running app    │   │ your data       │
│ Dockerfile    │   │ replaced on    │   │ stays across    │
│ (recipe)      │   │ every deploy   │   │ every deploy    │
└───────────────┘   └────────────────┘   └─────────────────┘
```

- **Dockerfile:** the recipe to build your app.
- **Image:** the frozen box built from that recipe.
- **Container:** a running image, replaced on every deploy.
- **Volume:** a folder that outlives containers (SQLite files, Postgres data, uploads).

Anything written outside a volume disappears on the next deploy.

## Dockerfile

```dockerfile
FROM node:24-slim
WORKDIR /app
COPY package*.json ./
RUN npm ci
COPY . .
CMD ["npm", "start"]
```

`FROM` picks a starting image; `CMD` runs when the container starts.

## compose.yml

Compose describes multi-container apps (like an app and a database) in one file:

```yaml
services:
  web:
    build: .
    expose: ["3000"]
    environment:
      DATABASE_URL: postgres://postgres:${POSTGRES_PASSWORD}@db:5432/postgres
    depends_on: [db]
  db:
    image: postgres:17
    environment:
      POSTGRES_PASSWORD: ${POSTGRES_PASSWORD}
    volumes:
      - pgdata:/var/lib/postgresql/data
volumes:
  pgdata:
```

- Services reach each other by name (`db:5432`).
- `pgdata` keeps Postgres data across deploys.
- `${POSTGRES_PASSWORD}` comes from `moin env set POSTGRES_PASSWORD --app my-app --server my-server`.

Never put `ports` on `db`, or it opens to the internet. [Ports and the firewall](/docs/basics/ports#docker-skips-ufw)

## With moin

You do not need Docker on your computer. moin installs it on the server and builds your committed code in this order:

1. **`compose.yml`** (`compose.yaml`, `docker-compose.yml`, `docker-compose.yaml`): used as is.
2. **`Dockerfile`:** built as one `web` service.
3. **Neither:** built with [Railpack](https://railpack.com), which detects Go, Node, Bun, Python, Ruby, PHP, and more.

```bash
moin app deploy --app my-app --server my-server
```

```text
→ Railpack: node 24.11.1, start: npm run start
```

Without a compose file, moin sets `PORT` (`8080`, or your Dockerfile's `EXPOSE` port) and mounts `DATA_DIR=/data` as a volume so SQLite files are kept and backed up.

## Compose rules

moin reads only standard Docker fields: the traffic service (the only service, the only `build` service, or `web`), its port (`ports` or `expose`), and its `volumes`. No moin labels or extra config files. [What moin reads from compose.yml](/docs/deploy#what-moin-reads-from-composeyml)

## Look inside

On the server, run `docker ps` or `docker logs <container>`. From your computer, use moin instead:

```bash
moin app logs --app my-app --server my-server
moin app exec --app my-app --server my-server -- sh
```

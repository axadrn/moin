---
title: "Deploy"
nav: "Deploy"
description: "One moin.yml says where and when your app runs. One line says how: Railpack, Dockerfile, Docker Compose, or an image from your CI."
group: "Docs"
order: 3
---

Every app has one file: `moin.yml`. It says where and when the app runs, and one `from:` says where it comes from.

```bash
moin init              # asks for everything
git add moin.yml && git commit -m "add moin.yml"
moin app deploy
```

If something fails, the old version stays live.

## Which build

If it runs in Docker, it runs on moin. Write one `from:`:

| Your app | Write |
| --- | --- |
| needs a database, a worker, or another service | `from:` with `compose: compose.yml` |
| is built by your CI | `from:` with `image: ghcr.io/you/shop:${MOIN_COMMIT}` |
| has a `Dockerfile` | `from:` with `dockerfile: Dockerfile` |
| is anything else: Node.js, Bun, Deno, Python, PHP, Go, Ruby, Java, Rust, .NET, Elixir, Vite, React, static HTML | `from: railpack` |

moin never guesses and never falls back to another one. If a file or a line is missing, the deploy stops and names it.

## Examples

### Railpack

No Dockerfile needed. [Railpack](https://railpack.com) finds the language and builds the image on your server. The app must listen on `$PORT`.

```yaml
app: notes
server: prod-1
from: railpack
volumes:
  - ./data:/app/data   # this folder survives every deploy
domains:
  - notes.example.com
backups: daily
keep: 7d
files: true
follow: off
```

Keep the language version in your repo, so every build uses the same one. If it is missing, the deploy stops and shows the lines to add.

### Dockerfile

```yaml
app: api
server: prod-1
from:
  dockerfile: Dockerfile
volumes: []            # stores nothing
domains:
  - api.example.com
backups: off
follow: off
```

moin sends traffic to the port in `EXPOSE`, else `8080`, and sets `PORT` to it.

### Compose with Postgres

`compose.yml` is a normal Compose file:

```yaml
services:
  web:
    build: .
    expose: ["8080"]
    environment:
      DATABASE_URL: postgres://app:${DB_PASSWORD}@db:5432/app
    depends_on: [db]
  db:
    image: postgres:17
    environment:
      POSTGRES_USER: app
      POSTGRES_PASSWORD: ${DB_PASSWORD}
    volumes:
      - db:/var/lib/postgresql/data
volumes:
  db:
```

`moin.yml` points to it. Volumes stay in `compose.yml`:

```yaml
app: shop
server: prod-1
from:
  compose: compose.yml
domains:
  - shop.example.com
backups: hourly
keep: 30d
files: false
follow: off
```

Set the password once, then commit and deploy:

```bash
openssl rand -hex 32 | moin env set DB_PASSWORD --app shop --server prod-1
```

Traffic goes to the only service, else the only one with `build:`, else `web`. Use `expose`, not `ports`: `ports` opens the port to the internet without HTTPS.

### Image from your CI

Your CI tests, builds, and pushes the image. Your server pulls it:

```yaml
app: shop
server: prod-1
from:
  image: ghcr.io/you/shop:${MOIN_COMMIT}
volumes: []
domains:
  - shop.example.com
backups: off
follow:
  repo: git@github.com:you/shop.git
  branch: main
```

`${MOIN_COMMIT}` is the full commit ID, like `${{ github.sha }}` in GitHub Actions. It works in `compose.yml` too. The server waits until the image is there, and the old version keeps running. After 30 minutes you get one alert. For the first deploy, the image must be there already.

When your CI builds the image only on a release tag and names it after the tag, use `${MOIN_TAG}` with `follow: tag: v*`:

```yaml
app: shop
server: prod-1
from:
  image: ghcr.io/you/shop:${MOIN_TAG}
volumes: []
domains:
  - shop.example.com
backups: off
follow:
  repo: git@github.com:you/shop.git
  tag: v*
```

`${MOIN_TAG}` is the git tag that triggered the deploy, like `v1.2.0`, and it works in `compose.yml` too. The server waits for that image the same way.

Any other tag works too, like `ghcr.io/you/shop:staging`, `:latest`, or a fixed version like `ghost:6.10`. The server pulls it when it deploys and records the digest. It never looks in the registry on its own, so a new image under the same tag changes nothing until the next deploy. For a private registry, run `moin registry add ghcr.io you --server prod-1` once.

## Every field

Every line that applies must be there, even when the answer is no.

| Field | When | What it says |
| --- | --- | --- |
| `app` | always | The name on the server: `a-z`, `0-9`, `-` |
| `server` | always | A server from `moin server` |
| `from` | always | `railpack`, or a block with one of the three below |
| `from.dockerfile` | choice | The Dockerfile to build, like `Dockerfile` |
| `from.image` | choice | The image to run, like `ghcr.io/you/shop:${MOIN_COMMIT}` |
| `from.compose` | choice | The Compose file to start, like `compose.yml` |
| `volumes` | not with `compose` | Folders that survive a deploy, or `[]`. [Volumes](/docs/apps#volumes) |
| `domains` | always | Your domains, or `[]` for a free address. [Domains](/docs/apps#domains) |
| `backups` | always | `hourly`, `daily`, a span like `15m`, or `off` |
| `keep` | with backups | How long backups stay, like `7d` |
| `files` | with backups | `true` also backs up uploads. Databases are always in |
| `follow` | always | When it deploys: `off`, a branch, or a tag |
| `service_domains` | optional | Domains for another service of `compose.yml` |
| `networks` | optional | [Private networks](/docs/apps#private-networks) with other apps |

`from` is `railpack`, or a block with one of `dockerfile`, `image`, or `compose`. All paths start at the folder of `moin.yml`. Secrets never go in here: use [`moin env set`](/docs/apps#env-vars).

## Auto-deploy

`follow` says when your server deploys by itself:

```yaml
follow: off   # only when you run moin app deploy
```

```yaml
follow:
  repo: git@github.com:you/shop.git
  branch: main   # every push to main
```

```yaml
follow:
  repo: git@github.com:you/shop.git
  tag: v*   # every new version, like v1.2.0
```

Push your commit, and its tag if you follow tags. Then run `moin app deploy` once. Public repos need no login. For a private repo, run `moin git add github.com --server prod-1` once with a read-only token; the whole server uses it for every app on that host. If your host wants another username than `x-access-token`, enter `username:token`. From then on the server looks for new commits every 5 seconds. No webhook, no SSH key in your CI.

- A deploy is always one commit. Code, `compose.yml`, `moin.yml`, and the image named in it come from that commit.
- An app in a subfolder deploys only when that folder changes.
- Changed the repo, branch, or tag in `follow`? Run `moin app deploy` once more. The server never switches by itself.
- With `tag`, the highest version wins. Prereleases like `v2.0.0-rc.1` are ignored, and a deleted or moved tag changes nothing.
- A failed deploy sends one alert. Push a fix, or run `moin app deploy` to try the same commit again.

## Environments

One app, many environments. Add a `moin.staging.yml`, `moin.dev.yml`, or `moin.test.yml`. Each gets its own domain, database, and secrets. Same code, same repo.

```bash
moin init --file moin.staging.yml
```

| How you work | Staging follows | Live follows |
| --- | --- | --- |
| Small | none | `branch: main` |
| Recommended | `branch: main` | `tag: v*` |
| With a dev branch | `branch: dev` | `branch: main` |
| With a staging branch | `branch: staging` | `branch: main` |

`moin app deploy` finds every `moin.yml` and `moin.*.yml` in your folder and the folders below. With more than one it asks which. In scripts, pass `--all` or `--file moin.staging.yml`.

## Many apps in one repo

Give each app a folder with its own `moin.yml`:

```text
my-server/
├── shop/     moin.yml  compose.yml
├── blog/     moin.yml  Dockerfile
└── umami/    moin.yml  compose.yml    ← moin init --catalog umami
```

Do two apps share code? Put `moin.web.yml` and `moin.api.yml` at the root of the repo, both with `from:` and one `dockerfile:` line, like `apps/web/Dockerfile` and `apps/api/Dockerfile`.

Now your whole server is in Git. To build it again on a new one:

1. `moin server add root@<ip> --name <server>`
2. `moin env set --file <file> --app <app> --server <server>` for every app. Secrets are not in Git and not in backups.
3. `moin app deploy --all`
4. [Restore the backup](/docs/backups#when-the-server-is-gone) of every app.

## Add a database later

Your app runs with `railpack` and now needs Postgres:

1. Add a `Dockerfile`. Your framework's docs have one.
2. Add a `compose.yml` like [the one above](#compose-with-postgres). Copy the lines under `volumes` from `moin.yml` into the `web` service. Add `env_file: .env` there, so it keeps every value from `moin env`, and `PORT: 8080` under `environment`.
3. In `moin.yml`, delete `volumes` and replace `from: railpack` with `from:` and `compose: compose.yml`.
4. Set the password with `moin env set`, commit, and deploy.

Your files stay: the same line in `volumes` is the same folder on the server.

To start it on your computer, put local settings like `ports` in a `compose.override.yml` and run `docker compose up`. moin ignores that file.

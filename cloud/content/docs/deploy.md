---
title: "Deploy"
description: "Deploy from your folder, from CI or from a registry. Every deploy and its log. Roll back. Env vars. Domains. Logs. One-off commands. Run it elsewhere."
group: "Apps"
order: 1
---

A deploy puts one version of your app on your server. Each deploy makes a release with a number: v1, v2, v3.

Commands about an app name the app and its server: `moin app logs --app my-app --server my-server`. moin never guesses either from your folder. Leave one out on a terminal and moin asks. In a script it prints the command to type, with what you can pick from. [CLI](/docs/cli#name-the-app-and-its-server)

## Six ways to deploy

| You have | Command | Who builds |
| --- | --- | --- |
| A commit in your folder | `moin app deploy --app my-app --server my-server` | the server |
| A branch on GitHub or GitLab | `moin follow add --repo <url> --branch main --app my-app --server my-server` | the server, on each new commit |
| An image in your registry | `moin app deploy --app my-app --server my-server --image ghcr.io/you/my-app:1.4` | your CI. The server pulls it |
| A tag your CI pushes | `moin follow add --image ghcr.io/you/my-app:main --app my-app --server my-server` | your CI. The server pulls each new image |
| An app from the [catalog](/docs/catalog) | `moin app deploy --app umami --server my-server --catalog umami` | nobody. The image is ready |
| An image on your laptop | `moin app deploy --app my-app --server my-server --image my-app:dev` | your laptop. moin sends it over SSH |

Every way ends the same: a release with a number, its log, a rollback, and a copy of the databases just before it.

## Deploy your code

In your app's folder:

```bash
moin app deploy --app my-app --server my-server
```

```text
my-app · 3f2a9c1 → my-server
✓ sending the source
✓ detected compose, service web on port 3000
✓ building  9s
✓ starting  12s
✓ database /data/my-app.db (/var/lib/moin/apps/my-app/volumes/data/my-app.db)
✓ waiting for the certificate  8s
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
  SQLite found. See its backups: moin backup --app my-app --server my-server
  Nobody watches my-server yet. If it dies at 3 a.m., your users tell you first.
  moin cloud connect --server my-server   30 days free. No card.
```

moin sends the last commit of the folder to `my-server`, over SSH. The server builds it and starts it as `my-app`. `--app` names the app, never the folder. A name is lowercase letters, digits and dashes.

Forgot `--app` or `--server`? On a terminal, `moin app deploy` asks, like Vercel:

```text
✓ Which server? my-server
? Which app?
▌ + New app
  shop      ● running
```

- `+ New app` asks for its name. The name of your folder is typed in already. Change it, or press `enter`. With `--image`, it is the last part of the image. With `--catalog`, the catalog app's name.
- `+ New app` stays in the list while you type. Type a name no app has, press `enter`, and that name is typed in for the new app.
- Pick an app in the list, and the deploy updates it: `✓ Which app? shop`.
- Type the name of an app that is there already, and moin asks whether to update it. `y` updates it. moin never does that silently.
- At the end moin shows the whole command: `moin app deploy --app my-app --server my-server`. [When you leave out --server or --app](/docs/cli#when-you-leave-out---server-or---app)

Every step shows a spinner while it runs, then a tick and how long it took. The output of Docker and of the build shows dimmed under the step. It goes away when the step is done, and stays when the step fails.

An app is live when your browser trusts its address. On a new address, moin first waits for its HTTPS certificate from Let's Encrypt: `waiting for the certificate`. That takes a few seconds, a minute at most. Still none after a minute? The deploy is done all the same and says `No certificate yet for https://my-app.example.com. It comes by itself once its DNS points at this server.` With `--json`, those addresses are in `certificate_pending`. The next deploy does not wait for them again: it waits only for addresses the deploy before did not have.

The proxy renews each certificate by itself, 30 days before it runs out. Not renewed two weeks before? The server [alerts](/docs/cloud#alerts) and `moin` shows it. Most often the domain no longer points at the server.

`my-server` is a server you added with `moin server add`, which installs Docker and moin there. A server without moin stops the deploy and says so. [Get started](/docs/getting-started)

The next time is the same command: it replaces the release that runs. On two servers, like staging and production, each deploy names one: `moin app deploy --app my-app --server production`.

- Changes you did not commit stay on your laptop. moin says so: `Changes that are not committed stay here: moin sends 3f2a9c1.` Commit first.
- A commit you did not push deploys too. On a branch that tracks a remote, moin says so: `! 3f2a9c1 is not on origin yet. Deploying it anyway.` With `--json`, the result says `"pushed": false`.
- The source may be 200 MB at most.
- With a `Dockerfile` or a `compose.yml`, the server builds from those.
- Without either, moin builds the app with [Railpack](https://railpack.com). Node, Bun, Python, Ruby, PHP and Go work like that.
- The server builds. Your laptop needs no Docker, and you need no registry.
- An app that ran before gets a copy of its databases just before the new release starts. If that copy fails, the deploy stops and says why. `--no-copy` deploys all the same. [Backups](/docs/backups#how-a-copy-is-made)

### Deploy from a folder of a monorepo

One repo. Many apps. Each in its own folder, like `apps/web` and `apps/admin`. Go into the app's folder and deploy from there:

```bash
cd apps/web
moin app deploy --app web --server my-server
```

- moin sends only this folder. Not the rest of the repo.
- The server builds what is in it, with its `Dockerfile` or `compose.yml`.
- Files outside the folder, like a shared `packages/`, are not sent.
- The server keeps which folder each deploy came from. The next deploy must come from the same folder. [A deploy only moves forward](#a-deploy-only-moves-forward)

### A deploy only moves forward

Before moin sends your folder, it asks the server two things: which commit runs live, and which folder of the repo it came from. Your folder must have that commit: the new one builds on it. When it does not, moin stops before it sends anything:

```text
my-app · 9e8d7c6 → my-server
✗ my-server runs 3f2a9c1 of my-app, deployed 2h ago. This folder does not have it: another app's code, an older copy, or history that was rewritten (rebase, squash, amend). git pull, or deploy the right folder. If you rewrote it on purpose: `moin app deploy --app my-app --server my-server --force`
```

- `git pull` brings the live commit into your folder. Then deploy again.
- `--force` replaces the app anyway, like after you rewrote the history of your branch. `--yes` never does.
- A shallow clone, like the one CI makes by default, may not have the live commit either. Fetch the full history: `git fetch --unshallow`.
- `--image` sends your folder's `compose.yml` and settings, so it is checked too. `--catalog` sends nothing from your folder: it is not checked.
- An app that runs a catalog app or an image without a commit is replaced by no folder: `my-app on my-server runs the catalog app umami. Deploying this folder replaces it`. `--force` replaces it.
- A new app, and a server with a moin from before this check, have nothing to check.
- The folder must be the same too. All apps of a monorepo share one history, so the commit alone can't tell them apart. The folder can:

```text
✗ admin on my-server was deployed from apps/admin. This folder is apps/web. cd to apps/admin, or: `moin app deploy --app admin --server my-server --force`
```

- A deploy from before moin kept the folder has none. Then only the commit is checked. The next deploy keeps the folder.
- Two apps from the same folder, like a staging and a production app, share it all. The check lets both deploy. That is on purpose.
- An app that [follows a branch](#deploy-from-ci) takes no deploy from a folder, not even with `--force`: `my-app follows main on my-server. Push to deploy, or stop following first: moin follow rm --app my-app --server my-server`.

## What moin reads from compose.yml

`compose.yml` is plain Docker. moin reads Docker's own fields, nothing else. `compose.yaml`, `docker-compose.yml` and `docker-compose.yaml` work too.

```yaml
services:
  web:
    build: .
    expose: ["8080"]
    volumes:
      - ./data:/data
```

- **The service that gets the traffic**: the only one, else the only one moin builds, else the one named `web`.
- **Its port**: from `ports` or `expose`. Else its env `PORT`, then `EXPOSE` in the `Dockerfile`, then 8080.
- **`ports` opens the internet**: `ports: ["8000:8000"]` lets anyone reach port 8000 of the server, past the proxy, without HTTPS or a [password](#password). The deploy and `moin` say so, with a `!` line for each port. Use `expose: ["8000"]` instead, the proxy needs nothing more. Or bind it to the server, `127.0.0.1:8000:8000`. Behind the firewall of `moin server secure`, only your tailnet reaches it.
- **When it is ready**: its `healthcheck`, if it has one. It must also run 10 seconds without a restart.
- **Its data**: `volumes`. moin keeps them outside each deploy, so a new deploy finds the same data.
- **Not Traefik labels**: a `traefik.` label does nothing. The proxy reads only the routes moin writes, from your [domains](#domains).

An app stays in its own room. It may mount its own folders, like `./data`, and its own named volumes. A setting that reaches beyond the app, like `privileged: true` or a mount of the Docker socket, is refused, and the deploy says why. The server's [config](/docs/config#mounts-and-server_access) can allow more.

Each app has its own network. The proxy joins the network of each service with a domain. So one app reaches another through the proxy: on its domain, with HTTPS and its password. Or straight, on a network you put both on: [Several apps on one server](#several-apps-on-one-server).

- **`moin-proxy` is the proxy's own network.** An app can't join it.
- **No other names where the proxy is.** On a network the proxy joins, `aliases` are refused. So is a service name or a `hostname` that ends like a container's, such as `web-1`. Else one app could catch another app's traffic.

## Deploy an image from your registry

```bash
moin app deploy --app my-app --server my-server --image ghcr.io/you/my-app:1.4
```

```text
my-app · 3f2a9c1 with image ghcr.io/you/my-app:1.4 → my-server
✓ pulling image ghcr.io/you/my-app:1.4 on my-server  2s
✓ sending the source
✓ detected compose, service web on port 8080
✓ building
✓ starting  8s
✓ my-app v4 is live: https://my-app.example.com
```

The server pulls the image and runs it. It builds nothing.

- Run it in the app's folder, a git repository with a commit. The `compose.yml` and the settings come from your commit, as in any deploy. The image replaces the build of the service that gets the traffic.
- No `compose.yml` in the commit? The image runs as the one service `web`, on the port the image exposes, else 8080. A commit with only a README is enough.
- moin keeps each image by its content, not by its tag. A new `1.4` never changes a release that runs, and a rollback finds the old image.
- Use an image built for the server's CPU: `linux/amd64` for most servers, `linux/arm64` for ARM ones.

### Private registries

A public image needs nothing. For a private one, log the server in once:

```bash
moin registry add ghcr.io you --server my-server
```

```text
✓ Token of you at ghcr.io: hidden
✓ my-server pulls from ghcr.io as you now
  The token is on my-server only, in root's Docker config.
```

- moin asks for the token and does not show it. In a script, pipe it in: `echo "$TOKEN" | moin registry add ghcr.io you --server my-server`. It is never a flag.
- Give the token read access only. On GitHub: a personal access token with `read:packages`.
- The server asks the registry right away. A wrong token is refused, and nothing is kept.
- It is a plain `docker login` as root. The login lives in `/root/.docker/config.json` on the server, for root only. Your laptop keeps nothing.
- Builds on the server use it too, like a `FROM` of a private image.
- `moin registry --server my-server` lists the registries and the users, never a token. `moin registry rm ghcr.io --server my-server` logs the server out.
- For Docker Hub the registry is `docker.io`.

## Deploy an image from your laptop

```bash
moin app deploy --app my-app --server my-server --image my-app:dev
```

moin sends the image you built on your laptop. The server builds nothing. This one needs Docker on your laptop.

The image on your laptop is what gets deployed. The server pulls it only when the registry has the very same one. Built `ghcr.io/you/my-app:1.4` again and did not push it? moin sends your new one.

## Deploy from CI

The server pulls. CI needs no key to your server.

```bash
moin follow add --repo git@github.com:you/my-app.git --branch main --app my-app --server my-server
```

```text
→ adding a read-only deploy key to you/my-app with gh
✓ my-app follows main. It deploys 3f2a9c1 within a minute, then each new commit
  Whoever can push to main deploys to my-server. A deploy that fails alerts.
```

- The server makes a deploy key, `/var/lib/moin/apps/my-app/deploy.key`. Only its public half leaves the server.
- With `gh` logged in, moin adds it to the GitHub repo by itself. Else it prints the key, and you add it as a deploy key with write access off. Then moin asks `Is it added?`. Press `y`, and it reads the branch. Say no, and the server follows all the same: it tries again every minute, and alerts once while it can't read the repo. `moin follow rm` stops it.
- Every minute the server asks the repo for the newest commit of the branch. A new one is cloned and deployed like a deploy from your laptop.
- Write out the repo and the branch, both. There is no default branch, and nothing is read from your folder.
- The repo goes over SSH, and only over SSH. An `https://` address becomes its SSH address. An address with a password or a token in it stops, without showing it: the server pulls with its own deploy key. git on the server may use no other way, so a repo address can't run a command or read a file there.
- Each commit is tried once. A deploy that fails alerts once, with the command that shows its log, like `moin app history v7 --app my-app --server my-server`. The next good one says it is over.
- `moin follow` shows what each app follows, and the last problem.
- `moin follow rm --app my-app --server my-server` stops it and removes the key from the server. It asks first. Remove the key from the repo too.

Whoever can push to that branch can deploy, so pick the branch with care.

## Deploy after your tests pass

A branch deploys every commit, green or not. To deploy only what passed, let CI build the image and let the server follow its tag:

```bash
moin follow add --image ghcr.io/you/my-app:main --app my-app --server my-server
```

```text
✓ my-app follows ghcr.io/you/my-app:main. It deploys 3f2a9c1e0b4d within a minute, then each new image under that tag
  Whoever can push to ghcr.io/you/my-app:main deploys to my-server. A deploy that fails alerts.
```

In CI, after the tests, build and push. With GitHub Actions:

```yaml
- run: go test ./...
- uses: docker/login-action@v3
  with:
    registry: ghcr.io
    username: ${{ github.actor }}
    password: ${{ secrets.GITHUB_TOKEN }}
- uses: docker/build-push-action@v6
  with:
    push: true
    tags: ghcr.io/you/my-app:main
```

- CI holds no key to your server. It pushes an image, as it does anyway. The server only goes out, to the registry.
- Every minute the server asks the registry whether the tag has a new image, with a HEAD request that Docker Hub does not count as a pull. Only a new one is pulled and deployed.
- Each image is tried once. A deploy that fails alerts once, and the next good one says it is over. The release before it keeps running.
- The app must be deployed once before it follows. The `compose.yml` and the settings stay those of your last `moin app deploy`. To change them, deploy from your laptop again.
- A private image needs the server's login first: [Private registries](#private-registries).
- An app follows a branch or an image, not both. `moin follow rm --app my-app --server my-server` stops it.

Whoever can push to that tag can deploy, so guard the registry like the server.

## Every deploy

```bash
moin app history --app my-app --server my-server
```

```text
my-app on my-server
DEPLOY   WHEN     FROM             STATE      TOOK     WHAT
v7       2m ago   follow           ✗ failed   41s      3f2a9c1 Add image upload
v6       1h ago   rollback to v4   ● live     12s      my-app:main 0a1b2c3
v5       3h ago   laptop           ok         1m 38s   e4d5f6a Fix the login form
v4       1d ago   follow           ok         25s      my-app:main 0a1b2c3
  Why it failed: moin app history v7 --app my-app --server my-server
```

- FROM says where it came from: `laptop`, `follow`, `catalog`, a rollback, or `apply` for a restart, a start or new env and domains.
- WHAT is the code it runs: the commit and the first line of its message, the image with the start of its ID, or the catalog app. A long line is cut to fit the terminal.
- `moin app history v7 --app my-app --server my-server` prints what v7 printed, line by line, also when nobody watched it, like a deploy of a branch the server follows, or one whose SSH connection broke.
- `moin app history` alone shows the deploys of every app on every server. `--app` and `--server` narrow it.
- `--json` prints a list, one entry per app with its server and its deploys, or with `v7` the record and its log. The record also names the copies of the databases taken just before.
- Each deploy keeps the last MB of its log, on the server, next to its release. A failed one keeps its log as long as the releases around it stay.
- Releases from before beta.39 show `no record`.

## Roll back

```bash
moin app rollback --app my-app --server my-server
```

moin asks which release, the cursor on the one before the live one. `enter` takes it. In a script: `--to v3`, or nothing for the one before.

```text
? Go back to which deploy?
  v4  1m ago  e4d5f6a Fix the login form  ● live
▌ v2  1m ago  3f2a9c1 Add image upload  the one before
  v1  2m ago  0a1b2c3 First version
↑↓ move · enter pick · esc stop
```

Once picked, the question shrinks to one line, and the rollback runs:

```text
✓ Go back to which deploy? v2
✓ rolling back my-app
✓ rolling back to v2
✓ starting  22s
✓ my-app runs v2 again, as v5
```

A rollback is a new release: v2 runs again, as v5. It runs with the env vars and domains as they are now. It brings back the code, not the data. For the data, see [Restore](/docs/backups#restore).

Every deploy keeps the image of every service, by its content, not by its tag. So a rollback brings back exactly what ran, also your `postgres:17` or `ghcr.io/you/api:main`, even when that tag has moved since. A restart runs the same images too. A new deploy takes each tag as it is on the server. Add `pull_policy: always` to a service, and each deploy pulls its newest image first.

## Restart. Stop. Start.

```bash
moin app restart --app my-app --server my-server
moin app stop --app my-app --server my-server
moin app start --app my-app --server my-server
```

A restart starts the live release again, with the env vars, domains and networks as they are now. `moin app start` does the same for a stopped app. A stopped app stays stopped, also after a reboot, and keeps its data.

You stopped it on purpose, so nothing alerts. moin cloud shows it grey, not as a problem. `moin app start` or a deploy ends that.

`moin app` lists every app on every server, with its live release.

## Remove an app

```bash
moin app rm --app my-app --server my-server
```

```text
✓ Remove my-app from my-server? Its containers, images, env and domains go. Its volumes and its copies stay. yes
✓ removing my-app  3s
✓ my-app is gone from my-server. Its volumes stay there, with its data: a new deploy of my-app finds them
```

- It asks first. In a script, add `--yes`.
- Its containers, images, releases, env vars and domains go. So does what it follows, with its deploy key.
- It leaves its [networks](#several-apps-on-one-server). It names them when it asks. A network no app is on any more goes, and it says so.
- Its volumes stay, with the data. Deploy an app of the same name again and it finds them.
- Its copies in the bucket stay too. No new ones are made.

## Env vars

Settings and secrets of your app, like `DATABASE_URL`.

```bash
moin env --app my-app --server my-server
moin env set API_KEY --app my-app --server my-server
moin env set --file prod.env --app my-app --server my-server
moin env rm API_KEY --app my-app --server my-server
```

- `moin env --app my-app --server my-server` lists the names, never the values.
- `moin env set API_KEY --app my-app --server my-server` sets one. moin asks for the value and does not show it. In a script, pipe it in: `echo "$API_KEY" | moin env set API_KEY --app my-app --server my-server`. The value is never an argument, where your shell history would keep it.
- `moin env set --file prod.env --app my-app --server my-server` sets each name of the file. `--file -` reads it from stdin. The names not in the file stay. It shows the names it sets, never a value, and asks first. In a script, add `--yes`.
- `moin env rm API_KEY --app my-app --server my-server` removes one. It asks first. In a script, add `--yes`.
- A running app restarts with the new env.
- moin never prints a value, and never writes one to a file on your laptop. Keep your own copy where you keep secrets, like a password manager.

The env works before the first deploy too. An app that needs `DATABASE_URL` to start gets it first:

```bash
moin env set DATABASE_URL --app my-app --server my-server
moin app deploy --app my-app --server my-server
```

This works before the first deploy too. The first deploy starts with the env.

They live in `/var/lib/moin/apps/<app>/app.env` on the server, readable only by root. They never pass through anything but your SSH connection.

In `compose.yml`, `${NAME}` takes the value from there. Each service gets only what its `compose.yml` names, as in plain Docker Compose:

```yaml
services:
  web:
    build: .
    environment:
      STRIPE_KEY: ${STRIPE_KEY}
      DATABASE_URL: postgres://app:${DB_PASSWORD}@db/app
  worker:
    build: .
    environment:
      - STRIPE_KEY
  db:
    image: postgres:17
    environment:
      POSTGRES_PASSWORD: ${DB_PASSWORD}
```

- `STRIPE_KEY: ${STRIPE_KEY}` and the short `- STRIPE_KEY` both take the value from the env.
- A service that names nothing gets nothing. Here `db` never sees `STRIPE_KEY`.
- A `.env` in your repo fills `${NAME}` too. Where both have a name, the env of `moin env` wins.
- `env_file: .env` gives a service that file of your repo, as it is in your commit.
- An app without its own `compose.yml` runs as one service, `web`. It gets every env var. Only `PORT` and `DATA_DIR` stay what moin sets.
- The main service of a [catalog](/docs/catalog) app gets every env var too, like its SMTP settings.

A `compose.yml` with `env_file: .env`, where `.env` is kept out of git, fails the deploy before anything starts. moin says to send the values with `moin env set --file .env --app my-app --server my-server`, and to name each one in the service's `environment` instead.

## Domains

Every app gets an address right after the first deploy: `https://my-app.203-0-113-7.sslip.io`. It carries the server's IP, so it needs no DNS.

A server behind NAT gets none, like on AWS EC2, Google Cloud or Azure. It does not see its own public IP. There, add your own domain right away.

Add your own domain:

```bash
moin domain add my-app.example.com --app my-app --server my-server
```

```text
✓ starting my-app with its domains  4s
✓ my-app answers on https://my-app.example.com
  Point the DNS of my-app.example.com to my-server: an A record to 203.0.113.7. The certificate follows by itself.
```

Where you bought the domain, add an A record: the domain to your server's IPv4 address. If the server has IPv6, add an AAAA record too. HTTPS comes by itself, from Let's Encrypt, once the DNS points at the server.

```bash
moin domain --app my-app --server my-server
moin domain rm www.my-app.example.com --app my-app --server my-server
```

`moin domain --app my-app --server my-server` lists them. `moin domain rm` asks first, because visitors there get no answer. In a script, add `--yes`.

Add `example.com` and `www.example.com` both, and www redirects to `example.com` for good. The path and the query stay. `example.com` serves the app.

### Another service

A domain reaches the main service: the one moin found in your compose file. Another service can get one too, like an API next to the web app:

```bash
moin domain add api.my-app.example.com --app my-app --server my-server --service api
```

The domain goes to that service, on its own port: the first of its `ports` or `expose`, else its env `PORT`, else 8080. `moin domain` shows which service each domain reaches. `moin domain rm` takes it off like any other.

## Several apps on one server

Each app is alone on the server. To let two apps talk, put both on a network. Like an API and its database, deployed as two apps:

```bash
moin network add shop --app shop-api --server my-server
moin network add shop --app shop-db --server my-server
```

```text
✓ Made the network shop on my-server
✓ shop-api is on shop, its service web. The apps there reach it as shop-api
✓ shop-db is on shop, its service db. The apps there reach it as shop-db
```

Now `shop-api` reaches the database at `shop-db:5432`. Any other app can't.

- **What**: a network connects apps on one server. You pick its name, like `shop`.
- **Where**: it is a setting of the app, like its domains. Not a line in your `compose.yml`. The app keeps it on every deploy, rollback and restart.
- **What happens**: the app's containers join right away. Nothing restarts. moin makes the network when its first app joins, and removes it when its last app leaves. It says both. A stopped app joins when it starts.
- **Its name there**: without `--service`, the main service joins and answers to the app's name, like `shop-db`. Another service joins with `--service`, and answers to the app's name and its own, like `shop-api-worker` for `--service worker`. The output names the service that joined. No other name works there, so `web` or `db` of one app never answers for another.
- **Everything else stays**: the service is still on its own app's network too. Its domains still work.

```bash
moin network --server my-server
moin network rm shop --app shop-db --server my-server
```

`moin network` lists each network with its apps and their names. `moin network rm` takes the app off. When it is the last app there, the network goes with it, so it asks first. In a script, add `--yes`.

```text
✓ shop-db is the last app on shop. Take it off and remove the network shop? yes
✓ shop-db is off shop, its service db
✓ Removed the network shop: no app is on it
```

- **One server**: a network lives on one server. Apps on two servers talk over their [domains](#domains).
- **Your compose file stays out**: `networks` with `external: true` in a `compose.yml` is refused. So is a `hostname` or a `container_name` on a service on a network, other than its name there.
- **The proxy stays out**: it never joins one of these networks. Visitors reach an app only on its domains.
- **Every app on it reaches every port of the others**: put only the apps on it that need each other. The database password still guards the database. A [password](#password) of the app does not: it guards only its domains.
- **Backups stay with the app that runs the database**: `shop-db` has the copies, also of what `shop-api` wrote there.
- **Names like the apps' own**: lowercase letters, digits and dashes. `default`, `bridge`, `host`, `none` and `moin-proxy` are taken.

## Password

Keep visitors out of an app, like a staging site or an admin tool without a login of its own:

```bash
moin password set --app my-app --server my-server
```

```text
✓ Password for my-app: hidden
✓ Once more: hidden
✓ starting my-app with its password  4s
✓ my-app asks every visitor for a password now. The user is moin
```

- The browser asks for a user and the password, on every address of the app: its domains and its instant address.
- The user is `moin`. `--user ada` names another.
- moin asks for the password and does not show it. A script pipes it in: `echo "$PASSWORD" | moin password set --app my-app --server my-server`. It never goes on the command line.
- The server keeps a bcrypt hash of it, in a file only root reads. Never the password.
- Run it again for a new password. The app restarts, without a build.
- `moin password` shows which apps ask for a password, and the user. Never the password. `moin app` shows `password on` next to the app too.

```bash
moin password rm --app my-app --server my-server
```

Everyone gets in again. It asks first.

Webhooks and API clients of the app need the password too. They send it as HTTP basic auth, like `https://moin:<password>@my-app.example.com/hook`. One that cannot, like the webhook of a payment provider, gets a 401. So does a client that sends its own `Authorization` header, like a bearer token: that header holds the password now.

[moin cloud](/docs/cloud#alerts) counts the 401 as up: the app answered.

## Logs

```bash
moin app logs --app my-app --server my-server
moin app logs --app my-app --server my-server --follow
moin app logs --app my-app --server my-server --tail 1000
```

The last 200 lines of the app. `--follow` prints new ones as they come, until Ctrl-C.

`moin app logs --app my-app --server my-server --json` prints them as a list, each with its time, its container and the line. It takes no `--follow`.

Logs never fill the disk. Each service keeps three files of 10 MB, the oldest goes. A service with its own `logging:` keeps it, with the `json-file` or `local` driver. Another driver would send the logs off the server, so it needs `server_access: true` in the [config](/docs/config).

## Run a command

A one-off command in the app's container, like a migration:

```bash
moin app exec --app my-app --server my-server -- bin/rails db:migrate
```

Everything after `--` is the command. It runs once and prints what it prints. On a terminal it gets a terminal, so a shell works: `moin app exec --app my-app --server my-server -- sh`. moin exits with the command's exit code.

It runs in the app's main service. Another one: `moin app exec --app my-app --server my-server --service db -- psql -U postgres`.

## Run it elsewhere

`moin app compose` prints the compose file moin runs for the app: your services, plus the proxy that serves your domains with HTTPS. It is your way out. Nothing in it needs moin.

```bash
moin app compose --app my-app --server my-server > compose.yml
```

- It holds no value of your env. Every `${NAME}` stays as you wrote it. The settings the deploy filled in show the value they ran with: `image`, `ports`, `expose`, `volumes`, `user`, the env `PORT` and the paths of a `build`.
- Before the server sends it, it checks the file for every env value of 6 characters or more. A file that holds one stays on the server.
- It is the file of the live deploy. `--json` gives the app, the release and the file.
- In the terminal UI, `C` shows it in your `$PAGER`.

To run the app on any server with Docker:

1. Save it as `compose.yml` in a folder, next to your repo's files when it builds from them.
2. Put a `.env` next to it with your env vars, from where you keep them, and the values of the `.env` in your repo if it has one. Docker fills `${NAME}` from it. The main service of an app without its own `compose.yml`, or from the catalog, reads it too.
3. Point your domains at the new server.
4. Run `docker compose up -d`. It needs Docker Compose 2.23.1 or newer, for the routes in `configs`.

The proxy takes ports 80 and 443 and gets the certificates from Let's Encrypt, as on your server. It does that also when your server gets its traffic through a [Cloudflare Tunnel](/docs/basics/cloudflare-tunnel).

Each file brings its own proxy. It is on the network of the services it routes to, `default`. Its routes are in the file too, under `configs`.

For several apps on one server, keep the proxy of one file:

1. From each other file, move the routes over: the entry under `configs`, and its line in the proxy's `configs`.
2. Delete the proxy of that file.
3. Let the proxy you kept into that app. Its network is the app's name and `_default`, like `shop_default`. Add it to the proxy's `networks`. Add it to the `networks` at the end of the file too, with `external: true`.

The apps stay apart. Only the proxy reaches each of them.

The file has no [networks](#several-apps-on-one-server) of moin's: they are a setting of the app on the server. To keep two apps talking elsewhere, make a network with `docker network create shop`. Add it to the service's `networks` with an alias, like `aliases: [shop-db]`, and at the end of the file with `external: true`.

What changed on the way out:

- **Source**: the folder of the file is your repo, `.`. A service moin built has `build: .` again.
- **Data**: the folders moin kept outside each release are where your `compose.yml` put them, like `./data`. Copy the data there first. Named volumes keep their names.
- **Instant address**: it stays with moin. It names your server's IP, so the file routes only your domains.
- **Password**: it stays with moin. Its file is on your server, so the file lets everyone in.
- **Railpack apps**: their build plan is not in your repo. The file keeps the image moin built, which is only on your server. Run `railpack build .` in your repo there and put the image's name in the file, or push the image to a registry.

## If it breaks

- **The build fails.** moin shows the build output. The live release keeps running. `moin app history v7 --app my-app --server my-server` shows it again later.
- **The new release does not come up.** moin starts the release before it again, and shows the app's last logs. `moin app logs --app my-app --server my-server` shows more.
- **A bad deploy is live.** `moin app rollback --app my-app --server my-server`.
- **Port 80 of this server is taken.** Another web server, like nginx, Apache or Caddy, came with the server. moin says so before it starts its proxy. Stop it, like `systemctl disable --now nginx`, then deploy again.
- **`✗ start: …`.** The line after `start:` is Docker's own reason, like a port that another app publishes already.

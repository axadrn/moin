---
title: "Run your app"
nav: "Run your app"
description: "Env vars, domains, volumes, private networks, rollbacks, logs, and what happens on every deploy."
group: "Docs"
order: 4
---

Your app is [deployed](/docs/deploy). This is how you run it. Everything here also works in the TUI (`moin`) and in `moin web`.

## Env vars

Env vars live on your server, not in Git:

```bash
moin env --app shop --server prod-1
moin env set API_KEY --app shop --server prod-1
moin env set --file prod.env --app shop --server prod-1
moin env rm API_KEY --app shop --server prod-1
```

moin asks for the value without showing it, and never prints it again. Keep a copy in your password manager: env vars are not in backups.

- **`railpack`, `dockerfile`, `image`:** the app gets every value.
- **`compose`:** it works like a `.env` file next to `compose.yml`. `${NAME}` gets that value, and `env_file: .env` gets all of them.

If `compose.yml` names a variable that has no value, the deploy stops and tells you which.

### Pending changes

A new env var or password waits until you restart. So you can change several and restart once:

```bash
moin app restart --app shop --server prod-1
```

## Domains

Write them in `moin.yml` and deploy:

```yaml
domains:
  - example.com
  - www.example.com
service_domains:
  api:
    - api.example.com
```

Point the `A` record of each domain at your server's IP. Traefik gets the Let's Encrypt certificate and renews it.

- The first domain is the main one. If `example.com` and `www.example.com` are both in the list, the second redirects to the first.
- With `domains: []` you get `https://<app>.<ip>.sslip.io`. Behind NAT, like on AWS, use a real domain.

### Password

Put a login in front of a staging or internal app:

```bash
moin password set --app shop --server prod-1
moin password rm --app shop --server prod-1
```

The user is `moin`, or pick one with `--user ada`. Then restart the app.

## Volumes

A container starts empty on every deploy. A volume is a folder that stays:

```yaml
volumes:
  - ./data:/app/data
```

Left is the folder on your server, right is the folder in the container. Keep that folder out of Git. With `from:` and `compose:`, the line goes into the service in `compose.yml`.

| Kind | Looks like | On your server |
| --- | --- | --- |
| Folder | `./data:/app/data` | `/var/lib/moin/apps/<app>/volumes/data` |
| Named volume | `db:/var/lib/postgresql/data` | Docker's own storage |

Use a folder, unless an image asks for a named volume. Both can be [backed up](/docs/backups).

## Private networks

Every app has its own Docker network. To let two apps on one server talk, write the same network into both `moin.yml` files and deploy both:

```yaml
networks:
  - internal
```

Each app answers to its name. `shop` reaches the app `stats` at `http://stats:8080`.

## Rollbacks

```bash
moin app rollback --app shop --server prod-1
moin app rollback --to v3 --app shop --server prod-1
```

moin keeps the last 5 versions. A rollback runs the exact same images again, with today's env vars and domains. It does not change your database. For that, see [Restore](/docs/backups#restore).

### Every deploy

```bash
moin app history --app shop --server prod-1
moin app history v7 --app shop --server prod-1
```

The first lists every deploy, the second prints the log of one.

## Logs and commands

```bash
moin app logs --follow --app shop --server prod-1
moin app exec --app shop --server prod-1 -- bin/rails db:migrate
moin app exec --app shop --server prod-1 --service db -- psql -U app
```

## Stop, remove, or export

```bash
moin app stop --app shop --server prod-1
moin app start --app shop --server prod-1
moin app rm --app shop --server prod-1
moin app compose --app shop --server prod-1 > compose.yml
```

A stopped app stays stopped after a reboot. `rm` keeps the volumes and the backups. `compose` prints a plain Compose file, so you can leave moin at any time. A Railpack app also needs its image from the server.

## How a deploy works

`moin app deploy` sends your last commit over SSH. Files you did not commit stay on your computer. The server builds it, backs up the databases, and swaps the container:

```text
┌─────────┐  ┌──────────┐  ┌──────────────┐
│ v1 live │─▶│ start v2 │─▶│ check health │
└─────────┘  └──────────┘  └──────┬───────┘
                                  │
             ┌──── healthy ───────┴── fails ──┐
             ▼                                ▼
┌──────────────────────────┐       ┌───────────────────┐
│ switch Traefik to v2     │       │ remove broken v2  │
│ drain requests, stop v1  │       │ v1 stays live     │
└──────────────────────────┘       └───────────────────┘
```

- **Healthy** means the Docker `HEALTHCHECK` passes, or the port answers for 10 seconds.
- **One deploy at a time.** Your server deploys one app after the other, by hand or by `follow`. The next one waits. Restarts and rollbacks do not wait.
- **Both versions run for a moment.** So a migration must work with the old code too.
- **Some changes restart in place:** shared networks, `ports`, `container_name`, and changes to a second service.
- **A deploy only moves forward.** If your folder does not have the commit that runs live, moin stops, so old code or another app never replaces it. After a rebase on purpose, pass `--force`.

Every command behind it is in [What moin runs](/docs/what-moin-runs#deploy-steps).

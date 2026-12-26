---
title: "How to deploy a Laravel app with SQLite to your own server"
nav: "Laravel + SQLite"
description: "From laravel new to a live app with HTTPS. SQLite in a volume. Backed up every hour. Checked every day. No Dockerfile to write."
group: "Guides"
order: 3
section: "Starters"
date: "2026-12-18"
---

Store Laravel's SQLite file in `/data` so it survives every deploy. You need a server set up with [Get started](/docs/getting-started).

## 1. Make the app

```bash
laravel new my-app --git
cd my-app
```

Pick SQLite. No `Dockerfile` needed. [Railpack](https://railpack.com) builds FrankenPHP + Vite and runs `php artisan migrate --force` on start.

## 2. Trust the proxy

In `bootstrap/app.php`, trust the proxy so URLs stay `https://`:

```php
->withMiddleware(function (Middleware $middleware): void {
    $middleware->trustProxies(at: '*');
})
```

Match `require.php` in `composer.json` to your local PHP (`php -v`), then commit:

```bash
composer require php:^8.4
git add -A
git commit -m "Deploy with moin"
```

## 3. Set the values

```bash
php artisan key:generate --show | moin env set APP_KEY --app my-app --server my-server
echo /data/database.sqlite | moin env set DB_DATABASE --app my-app --server my-server
```

## 4. Deploy

```bash
moin app deploy --app my-app --server my-server
```

```text
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
```

## Next

- **Add a domain:** [Domains](/docs/deploy#domains)
- **Go back a version:** [Roll back](/docs/deploy#roll-back) and [Logs](/docs/deploy#logs)
- **See your backups:** Hourly backups and daily restore checks for `/data/database.sqlite`. See [Backups](/docs/backups).

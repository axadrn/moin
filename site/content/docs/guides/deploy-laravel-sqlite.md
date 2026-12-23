---
title: "How to deploy a Laravel app with SQLite to your own server"
description: "From laravel new to a live app with HTTPS. SQLite in a volume. Backed up every day. No Dockerfile to write."
group: "Guides"
section: "Starters"
date: "2026-12-18"
---

A new Laravel app uses SQLite by default. On your server, that file must live where a new deploy finds it again.

You need a server with moin on it. [Get started](/docs/getting-started) sets one up in about two minutes.

## 1. Make the app

Laravel's own installer:

```bash
laravel new my-app --git
cd my-app
```

Pick SQLite when it asks. `--git` makes the folder a git repository, with a first commit. You write no `Dockerfile`. The server builds the app with [Railpack](https://railpack.com): FrankenPHP, your Vite assets, and `php artisan migrate --force` on every start.

## 2. Trust the proxy, name your PHP

moin's proxy ends HTTPS and passes the request on. Tell Laravel to trust it, so your links and assets stay on `https://`. In `bootstrap/app.php`:

```php
->withMiddleware(function (Middleware $middleware): void {
    $middleware->trustProxies(at: '*');
})
```

Only the proxy reaches the app. It publishes no port.

Railpack takes the PHP version from `require.php` in `composer.json`, the lowest one it allows. Make that the PHP of your computer, which `php -v` shows. For 8.4:

```bash
composer require php:^8.4
```

Commit both:

```bash
git add -A
git commit -m "Deploy with moin"
```

## 3. Set the key and the database path

`.env` stays on your computer. The server gets its own values:

```bash
php artisan key:generate --show | moin env set APP_KEY --app my-app --server my-server
echo /data/database.sqlite | moin env set DB_DATABASE --app my-app --server my-server
```

- `APP_KEY` encrypts sessions and cookies.
- `/data` is the folder moin keeps for the app, outside each deploy. Its path is also in `DATA_DIR`.

## 4. Deploy

```bash
moin app deploy --app my-app --server my-server
```

```text
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
```

The first start makes `/data/database.sqlite` and runs your migrations.

## What you have

- Laravel's welcome page on HTTPS, at an address that needs no DNS. Your own domain: `moin domain add my-app.example.com --app my-app --server my-server`.
- One SQLite file, found by moin on its own. Give the server a bucket once, and it is backed up every hour and one backup is restored every day: `moin backup set --server my-server --bucket backups`. [Backups](/docs/backups)
- The next deploy is the same command. A bad one goes back with `moin app rollback --app my-app --server my-server`.

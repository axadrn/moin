---
title: "How to deploy a Django app with SQLite to your own server"
description: "From django-admin startproject to a live app with HTTPS. SQLite in a volume. Backed up every day. Five lines of settings."
group: "Guides"
section: "Starters"
date: "2026-12-18"
---

A new Django project keeps its data in `db.sqlite3`. On your server, that file must live where a new deploy finds it again.

You need a server with moin on it. [Get started](/docs/getting-started) sets one up in about two minutes.

## 1. Make the app

Django's own command, in a fresh virtual environment:

```bash
mkdir my-app && cd my-app
python3 -m venv .venv
source .venv/bin/activate
python -m pip install django gunicorn
django-admin startproject mysite .
python -m pip freeze > requirements.txt
printf '.venv/\ndb.sqlite3\n' > .gitignore
git init
```

You write no `Dockerfile`. The server builds the app with [Railpack](https://railpack.com). It runs `python manage.py migrate` on every start, then Gunicorn on the port moin gives it.

## 2. Five lines for the server

moin sets `DATA_DIR` in the app's container. It is the folder that outlives each deploy. Add this to the end of `mysite/settings.py`:

```python
import os

if "DATA_DIR" in os.environ:
    DEBUG = False
    SECRET_KEY = os.environ["SECRET_KEY"]
    ALLOWED_HOSTS = ["*"]
    SECURE_PROXY_SSL_HEADER = ("HTTP_X_FORWARDED_PROTO", "https")
    DATABASES["default"]["NAME"] = Path(os.environ["DATA_DIR"]) / "db.sqlite3"
```

- On your computer nothing changes. `DATA_DIR` is not set there.
- `ALLOWED_HOSTS = ["*"]` is safe here: moin's proxy passes on only the domains of your app.
- `SECURE_PROXY_SSL_HEADER` tells Django the visitor came over HTTPS. Forms and the admin need it.

Commit it:

```bash
git add -A
git commit -m "Deploy with moin"
```

## 3. Set the secret key

```bash
python -c "import secrets; print(secrets.token_urlsafe(50))" | moin env set SECRET_KEY --app my-app --server my-server
```

moin never prints it. It lives on the server, readable only by root.

## 4. Deploy

```bash
moin app deploy --app my-app --server my-server
```

```text
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
```

The first start makes `/data/db.sqlite3` and runs your migrations.

## What you have

- Your app on HTTPS, at an address that needs no DNS. Your own domain: `moin domain add my-app.example.com --app my-app --server my-server`.
- A new project has only the admin, at `/admin/`. With `DEBUG` off, Django serves no static files, so the admin shows without styles. [Django's guide to static files in production](https://docs.djangoproject.com/en/stable/howto/static-files/deployment/) has the ways to serve them.
- One SQLite file, found by moin on its own. Give the server a bucket once, and it is backed up every hour and one backup is restored every day: `moin backup set --server my-server --bucket backups`. [Backups](/docs/backups)
- The next deploy is the same command. A bad one goes back with `moin app rollback --app my-app --server my-server`.

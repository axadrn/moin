---
title: "How to deploy a Django app with SQLite to your own server"
nav: "Django + SQLite"
description: "From django-admin startproject to a live app with HTTPS. SQLite in a volume. Backed up every hour. Checked every day. Five lines of settings."
group: "Guides"
order: 4
section: "Starters"
date: "2026-12-18"
---

Keep Django's `db.sqlite3` in `DATA_DIR` so it persists across deploys. You need a server set up with [Get started](/docs/getting-started).

## 1. Make the app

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

No `Dockerfile` needed. [Railpack](https://railpack.com) runs `python manage.py migrate` on start, then Gunicorn.

## 2. Edit settings

Append to `mysite/settings.py`:

```python
import os

if "DATA_DIR" in os.environ:
    DEBUG = False
    SECRET_KEY = os.environ["SECRET_KEY"]
    ALLOWED_HOSTS = ["*"]
    SECURE_PROXY_SSL_HEADER = ("HTTP_X_FORWARDED_PROTO", "https")
    DATABASES["default"]["NAME"] = Path(os.environ["DATA_DIR"]) / "db.sqlite3"
```

```bash
git add -A
git commit -m "Deploy with moin"
```

`ALLOWED_HOSTS = ["*"]` is safe because moin's proxy only forwards your app's domains. `SECURE_PROXY_SSL_HEADER` keeps forms and `/admin/` working over HTTPS.

## 3. Set the key

```bash
python -c "import secrets; print(secrets.token_urlsafe(50))" | \
  moin env set SECRET_KEY --app my-app --server my-server
```

## 4. Deploy

```bash
moin app deploy --app my-app --server my-server
```

```text
✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
```

For static files with `DEBUG = False` (such as `/admin/` styles), see [Django's static files guide](https://docs.djangoproject.com/en/stable/howto/static-files/deployment/).

## Next

- **Add a domain:** [Domains](/docs/deploy#domains)
- **Go back a version:** [Roll back](/docs/deploy#roll-back) and [Logs](/docs/deploy#logs)
- **See your backups:** Hourly backups and daily restore checks for `/data/db.sqlite3`. See [Backups](/docs/backups).

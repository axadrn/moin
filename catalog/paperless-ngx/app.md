---
name: Paperless-ngx
pitch: Scan it. Find it. Every paper document searchable.
category: Documents
website: "https://docs.paperless-ngx.com"
source: github.com/paperless-ngx/paperless-ngx
license: GPL-3.0
image: ghcr.io/paperless-ngx/paperless-ngx
database: postgres
login: "Sign in as admin with the password you set as ADMIN_PASSWORD."
logo: https://github.com/paperless-ngx/paperless-ngx/blob/HEAD/docs/assets/logo_leaf.svg
---

Drop in scans and PDFs: it reads the text, tags them and makes every letter, invoice and contract findable in a second. Its index lives in your own Postgres. Give it 2 GB of memory.

Set `files: true` in `moin.yml` and run `moin app deploy`, so your scans and PDFs in `./data/media` are backed up alongside the database.

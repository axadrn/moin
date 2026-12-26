---
name: Nextcloud
pitch: Your files. Your calendar and contacts. Like Google Drive on your server.
category: Documents
website: "https://nextcloud.com"
source: github.com/nextcloud/server
license: AGPL-3.0
image: nextcloud
database: postgres
login: "Sign in as admin with the password in ADMIN_PASSWORD, shown once when you install."
logo: https://github.com/nextcloud/server/blob/HEAD/core/img/favicon-touch.svg
---

Sync files to every device, share them with links, and keep calendars and contacts in one place. Its index lives in your own Postgres; your files stay in data on the server.

Turn on `moin backup files on` so your uploaded files are backed up alongside the database.

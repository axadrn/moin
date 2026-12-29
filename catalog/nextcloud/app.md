---
name: Nextcloud
pitch: Your files. Your calendar and contacts. Like Google Drive on your server.
category: Documents
website: "https://nextcloud.com"
source: github.com/nextcloud/server
license: AGPL-3.0
image: nextcloud
database: postgres
login: "Sign in as admin with the password you set as ADMIN_PASSWORD."
logo: https://github.com/nextcloud/server/blob/HEAD/core/img/favicon-touch.svg
---

Sync files to every device, share them with links, and keep calendars and contacts in one place. Its index lives in your own Postgres; your files stay in data on the server.

Set `files: true` in `moin.yml` and run `moin app deploy`, so your uploaded files in `./data/html` are backed up alongside the database.

Nextcloud upgrades one major version at a time. If you are more than one behind, set the tag in `compose.yml` to the next major version, like `nextcloud:33`, and deploy each one in order.

---
name: Twenty
pitch: The open CRM. Contacts. Companies. Deals. Your way.
category: Marketing
website: https://twenty.com
source: github.com/twentyhq/twenty
license: AGPL-3.0
image: twentycrm/twenty
database: postgres
login: "The first visit asks you to create your workspace."
logo: https://raw.githubusercontent.com/twentyhq/twenty/main/packages/twenty-front/public/images/icons/android/android-launchericon-512-512.png
---

Track people, companies and opportunities in a fast, modern CRM you can shape with your own objects and fields. Its data lives in Postgres, backed up by moin. It needs its domain: its links point to it. Give it 2 GB of memory.

Keep `ENCRYPTION_KEY` safe: it opens the tokens and secrets that Twenty stores encrypted in Postgres.

Set `files: true` in `moin.yml` and run `moin app deploy`, so uploaded files are backed up too.

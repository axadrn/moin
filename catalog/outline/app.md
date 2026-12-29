---
name: Outline
pitch: Your team's wiki. Fast and beautiful. Like Notion for docs.
category: Documents
website: https://www.getoutline.com
source: github.com/outline/outline
license: BSL-1.1
image: outlinewiki/outline
database: postgres
logo: https://simpleicons.org (CC0)
---

Write and organize your team's notes with Markdown, search everything, and edit together live. Docs live in Postgres, backed up by moin. It needs its domain: its links point to it.

Open it right after the deploy: the first visit creates the workspace and its admin. To sign in again later, you need Google, Slack, another [login provider](https://docs.getoutline.com/s/hosting/doc/authentication-7ViKRmRY5o), or [SMTP](https://docs.getoutline.com/s/hosting/doc/smtp-cqCJyZGMIB) for email links. Name each setting under `environment:` of `web` in `compose.yml`, like `GOOGLE_CLIENT_ID: ${GOOGLE_CLIENT_ID}`. Set the values with `moin env set`, commit, and run `moin app deploy`.

Set `files: true` in `moin.yml` and run `moin app deploy`, so uploaded images and attachments are backed up too.

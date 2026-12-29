---
name: Chatwoot
pitch: Customer chat and shared inbox for your team.
category: Communication
website: "https://www.chatwoot.com"
source: github.com/chatwoot/chatwoot
license: MIT
image: chatwoot/chatwoot
database: postgres
login: "The first visit asks you to create the admin and your account."
logo: https://github.com/chatwoot/chatwoot/blob/HEAD/public/brand-assets/logo.svg
---

Instead of Intercom. A chat widget for your site, plus email, WhatsApp and social messages in one shared inbox. Conversations live in Postgres, backed up by moin. It needs its domain: its links point to it. Give it 4 GB of memory.

Set `files: true` in `moin.yml` and run `moin app deploy`, so attachments in `./data/storage` are backed up too.

Invites and replies by email need SMTP. Name each [Chatwoot mail setting](https://developers.chatwoot.com/self-hosted/configuration/environment-variables) under `environment:` of `web` in `compose.yml`, like `SMTP_ADDRESS: ${SMTP_ADDRESS}`. The worker takes the same settings. Set the values with `moin env set`, commit, and run `moin app deploy`.

---
name: Postiz
pitch: Schedule posts to every social network from one calendar.
category: Marketing
website: "https://postiz.com"
source: github.com/gitroomhq/postiz-app
license: AGPL-3.0
image: ghcr.io/gitroomhq/postiz-app
database: postgres
logo: https://github.com/gitroomhq/postiz-app/blob/HEAD/apps/frontend/public/logo.svg
---

Plan and publish to X, LinkedIn, Instagram, Bluesky, Mastodon and more, with a calendar, teams and AI help. It needs its domain: its links and logins point to it. Posts live in Postgres, and Temporal sends them on time. Give it at least 2 GB of memory.

Most networks need their own API keys. See [which keys each network needs](https://docs.postiz.com/providers). Name each key under `environment:` of `web` in `compose.yml`, like `X_API_KEY: ${X_API_KEY}`. Set the values with `moin env set`, commit, and run `moin app deploy`.

Sign-up starts open so you can create your account. Once you are in, set `DISABLE_REGISTRATION` to `true` with `moin env set` and run `moin app restart`.

Set `files: true` in `moin.yml` and run `moin app deploy`, so your uploaded images and videos in `./data/uploads` are backed up too.

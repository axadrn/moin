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

Plan and publish to X, LinkedIn, Instagram, Bluesky, Mastodon and more, with a calendar, teams and AI help. It needs its domain. Each network needs its own API keys: set them as env vars after install, such as `X_API_KEY`, then run `moin app restart`. Which keys each network needs: [docs.postiz.com/providers](https://docs.postiz.com/providers). Its posts live in Postgres; Redis is only a cache.

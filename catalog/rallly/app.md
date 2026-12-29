---
name: Rallly
pitch: Find the best time for a meeting. Share a link, everyone votes.
category: Productivity
website: "https://rallly.co"
source: github.com/lukevella/rallly
license: AGPL-3.0
image: lukevella/rallly
database: postgres
login: "The first visit asks you to sign in with your email. Set up SMTP first: the sign-in mail needs it."
logo: https://github.com/lukevella/rallly/blob/HEAD/apps/landing/public/press/logos/rallly-logo-mark.svg
---

Instead of Doodle. Propose a few dates, share one link, and see who can come when. Polls, votes and comments live in Postgres, backed up by moin. It needs its domain: its links point to it. Rallly is free for one user account and asks for a paid license for more. Guests who vote do not count.

Signing in needs SMTP. Name `SMTP_HOST`, `SMTP_PORT`, `SMTP_SECURE`, `SMTP_USER`, `SMTP_PWD` and `NOREPLY_EMAIL` under `environment:` of `web` in `compose.yml`, like `SMTP_HOST: ${SMTP_HOST}`. Set the values with `moin env set`, commit, and run `moin app deploy`.

To become the admin, add `INITIAL_ADMIN_EMAIL: ${INITIAL_ADMIN_EMAIL}` the same way with your own address, sign in, and open `/control-panel`.

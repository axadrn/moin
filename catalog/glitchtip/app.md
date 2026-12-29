---
name: GlitchTip
pitch: Error tracking and uptime checks, compatible with Sentry's SDKs.
category: Developer tools
website: "https://glitchtip.com"
source: gitlab.com/glitchtip/glitchtip
license: MIT
image: glitchtip/glitchtip
database: postgres
login: "The first visit lets you register. The first account makes the organization."
logo: https://glitchtip.com/assets/logo-again.svg
---

Instead of Sentry. Point your app's Sentry SDK at it and see errors, stack traces and performance, plus uptime checks. Events live in Postgres, backed up by moin. It needs its domain: its links point to it.

Invites and alerts need SMTP. Add `EMAIL_URL: ${EMAIL_URL}` under `environment:` of `web` in `compose.yml`, set the value with `moin env set EMAIL_URL`, commit, and run `moin app deploy`.

Sign-up starts open so you can create your account. Once you are in, set `ENABLE_USER_REGISTRATION` to `false` with `moin env set` and run `moin app restart`.

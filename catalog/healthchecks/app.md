---
name: Healthchecks
pitch: Know when your cron jobs stop running.
category: Monitoring
website: https://healthchecks.io
source: github.com/healthchecks/healthchecks
license: BSD-3-Clause
image: healthchecks/healthchecks
database: postgres
logo: https://raw.githubusercontent.com/healthchecks/healthchecks/master/static/img/favicon.svg
---

Every job pings a URL when it runs. When a ping is late, Healthchecks tells you by email, Slack, Telegram and more. Checks and pings live in Postgres.

Create your account after the first deploy: run `moin app exec -- ./manage.py createsuperuser` and enter your email and a password. Sign-up is closed. To open it, set `REGISTRATION_OPEN` to `True` with `moin env set` and run `moin app restart`.

Email alerts, invites and sign-up need SMTP. Name `EMAIL_HOST`, `EMAIL_PORT`, `EMAIL_HOST_USER`, `EMAIL_HOST_PASSWORD` and `DEFAULT_FROM_EMAIL` under `environment:` of `web` in `compose.yml`, like `EMAIL_HOST: ${EMAIL_HOST}`. Set the values with `moin env set`, commit, and run `moin app deploy`.

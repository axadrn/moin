---
name: Infisical
pitch: Secrets for your team and your apps. Sync, rotate and audit them.
category: Security
website: "https://infisical.com"
source: github.com/Infisical/infisical
license: MIT
image: infisical/infisical
database: postgres
login: "The first visit to /admin/signup creates the admin."
logo: https://github.com/Infisical/infisical/blob/HEAD/frontend/public/images/gradientLogo.svg
---

Instead of Doppler, or HashiCorp Vault for teams. Keep env vars and secrets per project and environment, with access rules, versions and an audit log, and pull them into your apps with the CLI. Secrets live encrypted in Postgres, backed up by moin. Keep this app's `moin env` secrets safe too (especially `ENCRYPTION_KEY`): they hold the key that opens them. It needs its domain: its links point to it.

Invites by email need SMTP. Name each SMTP setting of Infisical under `environment:` of `web` in `compose.yml`, like `SMTP_HOST: ${SMTP_HOST}`. Set the values with `moin env set`, commit, and run `moin app deploy`.

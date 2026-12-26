---
name: Gatus
pitch: A status page and uptime checks. From one small file.
category: Monitoring
website: https://gatus.io
source: github.com/TwiN/gatus
license: Apache-2.0
image: twinproduction/gatus
database: sqlite
logo: https://raw.githubusercontent.com/TwiN/gatus/master/.github/assets/logo.png
---

Check your sites, APIs and ports, and show the results on a clean status page with history. Results live in its SQLite, backed up by moin.

To add your own checks without losing them on catalog updates, export `compose.yml` with `moin app compose`, mount your own `config.yaml`, and deploy it as your own app.

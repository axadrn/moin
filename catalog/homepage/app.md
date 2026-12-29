---
name: Homepage
pitch: A start page for all your apps and services.
category: Productivity
website: https://gethomepage.dev
source: github.com/gethomepage/homepage
license: GPL-3.0
image: ghcr.io/gethomepage/homepage
logo: https://simpleicons.org (CC0)
---

One page with a tile for every app you run, live widgets and quick search. Sign in with the password you set as ADMIN_PASSWORD.

Its settings are YAML files in `./data`, on the server in `/var/lib/moin/apps/<app>/volumes/data`. Set `files: true` in `moin.yml` and run `moin app deploy`, so they are backed up too.

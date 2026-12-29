---
name: Ghost
pitch: Publishing and newsletters. Paid members built in.
category: Websites
website: "https://ghost.org"
source: github.com/TryGhost/Ghost
license: MIT
image: ghost
database: mysql
logo: https://simpleicons.org/?q=ghost (CC0)
---

A fast, beautiful blog with newsletters, memberships and paid subscriptions. It needs its domain: its links point to it. Open /ghost on it to create the admin. Set `files: true` in `moin.yml` and run `moin app deploy`, so your uploaded images and themes in `./data/content` are backed up too.

Newsletters need SMTP. Name each [Ghost mail setting](https://docs.ghost.org/config#mail) under `environment:` of `web` in `compose.yml`, like `mail__transport: ${mail__transport}`. Set the values with `moin env set`, commit, and run `moin app deploy`.

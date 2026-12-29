---
name: Vaultwarden
pitch: Your own password manager. Every Bitwarden app works.
category: Security
website: https://github.com/dani-garcia/vaultwarden
source: github.com/dani-garcia/vaultwarden
license: AGPL-3.0
image: ghcr.io/dani-garcia/vaultwarden
database: sqlite
logo: https://github.com/dani-garcia/vaultwarden/blob/HEAD/resources/vaultwarden-icon.svg
---

A light server for the Bitwarden apps on your phone, computer and browser. Passwords, passkeys and shared vaults for your team, on your server. Give it a domain: the apps need HTTPS. You create your account on the first visit.

Sign-up starts open so you can create your account. Once you are in, set `SIGNUPS_ALLOWED` to `false` with `moin env set` and run `moin app restart`.

Set `files: true` in `moin.yml` and run `moin app deploy`, so attachments and keys in `./data` are backed up too.

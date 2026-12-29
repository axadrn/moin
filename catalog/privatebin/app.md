---
name: PrivateBin
pitch: Share text and files that even the server can't read.
category: Security
website: https://privatebin.info
source: github.com/PrivateBin/PrivateBin
license: Zlib
image: privatebin/nginx-fpm-alpine
logo: https://raw.githubusercontent.com/PrivateBin/PrivateBin/master/img/icon.svg
---

Paste a secret, get a link: your browser locks it before sending, so the server only ever stores scrambled text it cannot read. Links can vanish after one read or expire after a set time.

Saved pastes are files. Set `files: true` in `moin.yml` and run `moin app deploy` if you want them backed up too.

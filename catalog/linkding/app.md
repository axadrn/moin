---
name: linkding
pitch: Bookmarks you keep. Tagged. Searchable. Yours.
category: Productivity
website: "https://linkding.link"
source: github.com/sissbruecker/linkding
license: MIT
image: sissbruecker/linkding
database: sqlite
login: "Sign in as admin with the password you set as ADMIN_PASSWORD."
logo: https://github.com/sissbruecker/linkding/blob/HEAD/assets/logo.svg
---

Save links from the browser extension, tag them and find them again in a second. Everything is in SQLite on your server.

To keep a copy of a page, send it to linkding with the [SingleFile browser extension](https://linkding.link/archiving/). Set `files: true` in `moin.yml` and run `moin app deploy`, so these copies in `./data` are backed up too.

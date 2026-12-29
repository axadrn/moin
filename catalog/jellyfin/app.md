---
name: Jellyfin
pitch: Your movies and shows. Your music too. Like Netflix on your server.
category: Media
website: https://jellyfin.org
source: github.com/jellyfin/jellyfin
license: GPL-2.0
image: jellyfin/jellyfin
database: sqlite
login: "A setup wizard creates the admin on first visit."
logo: https://simpleicons.org (CC0)
---

Stream your media library to the browser, phones and TVs, with users, watch progress and subtitles. Its library lives in SQLite, which moin backs up; put your media in `/var/lib/moin/apps/<app>/volumes/data/media` on the server.

`files: true` in `moin.yml` also copies your media to your S3 bucket.

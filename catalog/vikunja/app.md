---
name: Vikunja
pitch: To-dos and projects. Lists. Boards. A timeline.
category: Productivity
website: "https://vikunja.io"
source: github.com/go-vikunja/vikunja
license: AGPL-3.0
image: vikunja/vikunja
database: sqlite
logo: https://github.com/go-vikunja/vikunja/blob/HEAD/frontend/originalMedia/images/logo.svg
---

Plan your work in lists, kanban boards, tables or Gantt charts, alone or with your team. Stored in SQLite on your server. You create your account on the first visit. It needs its domain: its links point to it.

Sign-up starts open so you can create your account. Once you are in, set `VIKUNJA_SERVICE_ENABLEREGISTRATION` to `false` with `moin env set` and run `moin app restart`.

Set `files: true` in `moin.yml` and run `moin app deploy`, so attachments in `./data/files` are backed up too.

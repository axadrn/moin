---
name: ntfy
pitch: Send notifications to your phone with a single curl.
category: Communication
website: "https://ntfy.sh"
source: github.com/binwiederhier/ntfy
license: Apache-2.0
image: binwiederhier/ntfy
database: sqlite
logo: https://github.com/binwiederhier/ntfy/blob/HEAD/.github/images/logo.png
---

Send a message to a topic with one request and every phone and browser subscribed gets it. Great for scripts, backups and alerts. Its saved messages live in SQLite on your server.

Topics are open to anyone by default. Put it behind `moin password set` or Tailscale, or turn on ntfy accounts: set `NTFY_AUTH_FILE` to `/var/cache/ntfy/user.db` and `NTFY_AUTH_DEFAULT_ACCESS` to `deny-all` with `moin env set`, run `moin app restart`, then add your user with `moin app exec --app ntfy --server <server> -- ntfy user add --role=admin you`.

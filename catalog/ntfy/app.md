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

Topics start open: anyone who knows the address can read and write them. To allow only your own users:

1. Set `NTFY_AUTH_DEFAULT_ACCESS` to `deny-all` with `moin env set`.
2. Run `moin app restart`.
3. Add your user with `moin app exec --app <app> --server <server> -- ntfy user add --role=admin <name>`. It asks for a password.

Then sign in with that user in the phone app, and send with `curl -u <name>:<password>`.

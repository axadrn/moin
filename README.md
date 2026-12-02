# moin

Deploy anything. Lose nothing.

One command puts your app on your own server. Your backups are restored and checked every day. Nothing but your SSH key can command your server.

```bash
curl -fsSL https://moin.run/cli.sh | sh
moin servers add root@203.0.113.7             # moin on your server, which you name my-server
cd my-app
moin deploy --app my-app --server my-server   # ✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
moin                                          # every server, every app, what needs you
moin backups --app my-app --server my-server  # the copies, and the last restore check
```

If `ssh root@203.0.113.7` works, moin works. No account, no dashboard, no Docker on your laptop.

A watcher on another machine alerts you when a server goes silent. moin cloud is the watcher we run: `moin watcher connect --server my-server`. It keeps a copy of every database that a hacked server can't delete.

## Documentation

Everything else is in the docs: [moin.run/docs](https://moin.run/docs).

News on X: [@usemoin](https://x.com/usemoin).

## License

Open source, all of it, under [Apache-2.0](LICENSE): [what it covers](https://moin.run/docs/faq#is-moin-open-source). Bugs, ideas, questions: [CONTRIBUTING.md](CONTRIBUTING.md). The name and the logo: [TRADEMARKS.md](TRADEMARKS.md).

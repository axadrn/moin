# moin

Deploy anything. Lose nothing.

One command puts your app on your own server. Your backups are restored and checked every day. Nothing but your SSH key can command your server.

```bash
curl -fsSL https://moin.run/cli.sh | sh
moin server add root@203.0.113.7                 # moin on your server, which you name my-server
cd my-app
moin app deploy --app my-app --server my-server  # ✓ my-app v1 is live: https://my-app.203-0-113-7.sslip.io
moin                                             # every server, every app, what needs you
moin backup --app my-app --server my-server      # the backups, and the last restore check
```

If `ssh root@203.0.113.7` works, moin works. No account, no dashboard, no Docker on your computer.

moin cloud notices when a server goes silent: `moin cloud connect --server my-server`. It keeps a backup of every database that a hacked server can't delete.

## Documentation

Everything else is in the docs: [moin.run/docs](https://moin.run/docs).

## License

Open source, all of it, under [Apache-2.0](LICENSE): [what it covers](https://moin.run/docs/faq#is-moin-open-source). Contributing: [CONTRIBUTING.md](CONTRIBUTING.md). A merged pull request earns a [year of moin cloud free](https://github.com/axadrn/moin/discussions/178). The name and the logo: [TRADEMARKS.md](TRADEMARKS.md).

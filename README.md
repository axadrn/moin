# moin

Deploy Docker, Docker Compose, and Railpack apps to any Linux VPS over SSH. Declarative `moin.yml`, automatic encrypted S3 backups tested by real restores every day, and zero admin ports on your server.

```bash
curl -fsSL https://moin.run/cli.sh | sh
moin server add root@203.0.113.7   # installs Docker + moin daemon on your VPS
cd my-app
moin init                          # creates moin.yml (app, server, domains, backups)
git add moin.yml && git commit -m "add moin.yml"
moin app deploy                    # builds, swaps with zero downtime, serves HTTPS
moin                               # 5-tab TUI: every server, every app, backups, cloud
moin backup --app my-app --server my-server
```

Works on any 64-bit Ubuntu or Debian Linux VPS (Hetzner, DigitalOcean, Vultr, Linode, Scaleway, OVHcloud, Netcup) reachable over SSH. No account, no server-side web dashboard, and no Docker required on your computer.

## Why moin

- **Glass-box Linux tooling:** wraps native `SSH`, `Docker`, `Docker Compose`, `Railpack`, `Traefik` (`traefik:v3.8.3`), `Let's Encrypt`, `nftables`, `Tailscale`, and `age`. See every command it executes in [What moin runs](https://moin.run/docs/what-moin-runs).
- **Declarative `moin.yml`:** domains, private networks, backup schedules, file backups, and CI `follow` rules live in git and sync on every `moin app deploy`.
- **Daily restore-tested S3 backups:** detects PostgreSQL, SQLite, MySQL, MariaDB, MongoDB, and ClickHouse automatically, encrypts with post-quantum `age`, uploads to your S3 bucket (Cloudflare R2, AWS S3, Backblaze B2, Hetzner Object Storage), and restores a copy into a throwaway container every day to prove it reads cleanly.
- **Optional `moin cloud`:** adds two things without SSH access to your server: external server-offline and 1-minute domain-down alerts, plus 14-day locked, un-deletable Cloudflare R2 off-site backups (`moin cloud connect --server my-server`).

## Documentation

Full docs: [moin.run/docs](https://moin.run/docs) · Command internals: [moin.run/docs/what-moin-runs](https://moin.run/docs/what-moin-runs).

## License

Open source under [Apache-2.0](LICENSE): [what it covers](https://moin.run/docs/faq#is-moin-open-source). Contributing: [CONTRIBUTING.md](CONTRIBUTING.md). A merged pull request earns a [year of moin cloud free](https://github.com/axadrn/moin/discussions/178). Name and logo: [TRADEMARKS.md](TRADEMARKS.md).

# moin

Ship your apps to your own VPS over SSH. Zero-downtime deploys. Database backups test-restored daily.

![moin: Deploy anything. Lose nothing.](.github/moin.png)

```bash
curl -fsSL https://moin.run/cli.sh | sh
```

```yaml
# moin.yml
app: shop
server: prod-1
build: railpack
volumes: [./data:/app/data]
domains: [shop.example.com]
backups: hourly
keep: 7d
files: true
follow: off
```

```bash
moin init
moin app deploy
```

## Documentation

Read the docs at [moin.run/docs](https://moin.run/docs).

## Contributing

Read the [contributing guide](CONTRIBUTING.md).

## License

[Apache-2.0](LICENSE). The name and logo are [trademarks](TRADEMARKS.md).

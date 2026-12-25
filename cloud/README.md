# moin cloud

The headless moin cloud API at cloud.moin.run: daemon reports, alerts, CLI
sign-in, Stripe billing, and write-only backup uploads and downloads.

Read `DESIGN.md` for how the sign-in pages look. The docs live in
`../site/content/docs`, served at `https://moin.run/docs`: the only source of
truth for how moin works.

## Develop

```bash
task dev   # the API on a free port, with hot reload
```

Copy `.env.example` to `.env` and fill in what you need: the API loads it in
development.

The image builds from the repo root: `docker build .`

## License

Open source: [what the licenses cover](https://moin.run/docs/faq#is-moin-open-source).

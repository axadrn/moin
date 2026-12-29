---
name: DocuSeal
pitch: Fill, sign and send documents. Legally binding e-signatures.
category: Documents
website: "https://www.docuseal.com"
source: github.com/docusealco/docuseal
license: AGPL-3.0
image: docuseal/docuseal
database: sqlite
login: "The first visit asks you to create the admin."
logo: https://github.com/docusealco/docuseal/blob/HEAD/public/logo.svg
---

Instead of DocuSign. Build a template from a PDF, send it for signing and keep the signed copies. Stored in SQLite on your server, with the files next to it. It needs its domain: its links point to it. Set the SMTP settings in its admin to send documents by email.

Set `files: true` in `moin.yml` and run `moin app deploy`, so your PDFs, signed documents and the key in `./data/docuseal/docuseal.env` are backed up too. Without that key, DocuSeal cannot read its saved settings.

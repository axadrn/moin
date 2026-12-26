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

Instead of DocuSign. Build a template from a PDF, send it for signing and keep the signed copies. Stored in SQLite on your server, with the files next to it. Turn on `moin backup files on` so your PDFs and signed documents in `./data` are backed up too. It needs its domain: its links point to it. Set the SMTP settings in its admin to send documents by email.

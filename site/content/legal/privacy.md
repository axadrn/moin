---
title: Privacy Policy
description: What the moin website and software store, why, where it lives and how to get rid of it
lastUpdated: January 2, 2027
---

Short version: the `moin` program runs on your own computers and servers and sends us nothing. The website sets no cookies, shows no ads and never sells your data. Your code, your apps and their data stay on your own servers and in your own bucket.

This policy covers the website moin.run and the open-source `moin` software you download from it.

## Who we are

moin is run by Berry Good Ideas LLC, 30 N Gould St Ste N, Sheridan, WY 82801, USA ("we"). We decide how the data described here is used. Write to [{{support_email}}](mailto:{{support_email}}) about anything in this policy.

## Website visits and server logs

To answer a request, the server must process your IP address, the time, the page you asked for, and your browser and operating system. The site logs the time, page and result of each request, without your IP address or your browser, for security and troubleshooting. These logs are rotated and kept only for a short time.

Downloading moin from the site, such as with `curl -fsSL https://moin.run/cli.sh | sh`, or from GitHub, is a website visit like any other.

Legal basis: our legitimate interest in a secure, working service (Art. 6(1)(f) GDPR).

## Page views

We count page views with Umami, an open source page counter, on a server we run. Umami sets no cookies, uses your IP address only to tell the country and does not store it, and shows us only totals, such as which pages are read and which site sent a visitor. We do not use Google Analytics or any advertising network.

Legal basis: our legitimate interest in knowing which pages help (Art. 6(1)(f) GDPR).

## Posts from X

The home page shows posts from X. The text of each post is on our page, but the profile pictures and photos in them load straight from X's servers (`pbs.twimg.com`). So when your browser shows those pictures, X gets your IP address, your browser and the page you came from, like with any image from another site. What X does with it is covered by [X's privacy policy](https://x.com/privacy).

Legal basis: our legitimate interest in showing what people say about the problem moin solves (Art. 6(1)(f) GDPR).

## Cookies and browser storage

The website sets no cookies, so there is no cookie banner. Your light or dark theme stays in your browser's local storage and is never sent to us.

## The moin program

`moin` runs on your computer and your servers. It talks to your servers over SSH, with your key, to the S3 bucket you choose, and to the alert channels you configure. It sends us nothing: no usage counts, no names, no addresses. Downloading or updating it is a download from the site or from GitHub, like any other. Your apps, their files, their databases, their env vars and their backups never pass through us.

If your apps hold personal data of other people, you are the controller for that data. We host nothing for you and store none of it.

## When you write to us

When you mail us, we keep your message and our answer, to help you and to keep track of what we said.

Legal basis: our legitimate interest in good support (Art. 6(1)(f) GDPR).

## Who else processes data

We share data only with the services that run the website and our inbox, and only what each one needs:

| Service | What it does | What it gets |
| --- | --- | --- |
| Hetzner Online (EU) | Hosts the site | Website requests and server logs, without your IP address |
| Cloudflare (USA) | Protects the site and carries its traffic | Every request to the site |
| GitHub (USA) | Downloads of moin and the source code | What you allow on GitHub |
| Our mail provider | Our inbox | The mails you send us |

Umami runs on a server we control, so no other company gets the page views. X gets what your browser sends when it loads pictures from X (see Posts from X); X does not work for us.

We never sell your data, and we do not share it for advertising. We hand data to authorities only when the law forces us to.

## Data outside the EU

Cloudflare and GitHub are based in the USA. Where they handle personal data from the EU, they are bound by the EU standard contractual clauses or certified under the EU-US Data Privacy Framework.

## How long we keep data

- **Server logs**: a short time, for security and troubleshooting.
- **Mails**: as long as we need them to help you, then deleted. Ask and we delete them sooner.
- **Theme**: only in your browser's local storage until you clear it.

## Your rights

You can ask for access to your data, a copy of it in a common format, its correction or deletion, and you can restrict or object to its processing (Art. 15 to 21 GDPR). An email to [{{support_email}}](mailto:{{support_email}}) is enough; we answer within one month. You can also complain to the data protection authority where you live.

## Security

Your secrets stay on your server. moin has no accounts and no central service that stores your data. Traffic to the website reaches it only through Cloudflare. No system is perfectly secure, though. If we learn that your data was exposed, we tell you without delay.

## Age

The website is not meant for anyone under 16. If we learn that a child has sent us personal data, we delete it.

## Changes

When this policy changes, this page and its date change with it.

---
title: "Security"
description: "Who can command your server. SSH only over Tailscale. Tailnet Lock. Cloudflare Tunnel. The firewall. The way back in. Updates. What moin encrypts."
group: "Servers and data"
order: 2
---

Your server has doors to the internet, called ports. Each open door is a place to knock.

moin keeps the doors shut. And no service holds a key to your server: only you do.

## Who can command your server

Whoever can SSH to it as root. Nobody else.

- Not a watcher, not moin cloud, not us. They only receive reports, and moin cloud copies.
- The daemon acts on nothing a watcher answers, with one exception. After a copy, moin cloud answers with one address to upload that copy to. The daemon uses it only over https, only to a public address, for one PUT, and follows no redirect.
- Every SSH user who may run moin is as strong as root on that server. For a user who is not root, moin runs `sudo` by itself. That needs sudo without a password.
- With `moin follow`, whoever can push to the branch it follows can deploy too. [Deploy from CI](/docs/deploy#deploy-from-ci)

## The team

Your team is the SSH keys on the server. Whoever has a key there is on the team. More in [Teams](/docs/teams).

```bash
moin keys --server my-server
moin keys add anna.pub --name anna --server my-server
moin keys rm anna --server my-server
```

- `moin keys --server my-server` lists the keys that may log in as root, by name and fingerprint. They are the lines of `/root/.ssh/authorized_keys`.
- `moin keys add` adds a public key, from its `.pub` file. Only a plain key: no options, nothing else on its line. A private key never leaves your laptop: moin refuses one.
- Every key gets a name, the person it is for. It is the comment at the end of its line. `moin keys rm` takes it by that name, or by its fingerprint. Anna can't log in from then on.
- The name is only a label. Anyone with a key on the server can rename any key: `moin keys rename anna anna-work --server my-server`. The fingerprint is what really names a key.
- `moin keys rm` asks first and names the key. It can take out your own key too. Then this laptop can't log in any more: your VPS provider's console lets you back in.
- The server always keeps one plain key for root, a line with just the type, the key and a name, as `moin keys add` writes it. A line with options, a DSA key or a certificate may let nobody in, so it does not count.
- moin reads `/root/.ssh/authorized_keys` with ssh's own parser. A new name changes only the comment of that key's line. A removed key takes only its own lines. Every other line stays as it is.

With Tailscale, your tailnet's rules decide too: who may reach the server at all. There are no moin accounts.

## SSH only over Tailscale

A fresh server only answers SSH on public port 22. So `moin servers add` and the first deploy go that way. Right after it, moin asks:

```text
? Close public SSH, only Tailscale from now on? [y/N]
```

Press `y` for yes. Each step shows as it runs: putting the server in your tailnet, a new SSH session over Tailscale, closing the ports, one more session. Then:

1. moin puts the server in your tailnet, your own private network. Paste a Tailscale auth key, or press Enter for a link to log in.
2. It opens a new SSH session over Tailscale. The server must show the same host key as on its public address.
3. Only when that works, the server closes public port 22. First it sets a guard: in 2 minutes it opens port 22 again by itself.
4. moin opens one more new SSH session over Tailscale. That session runs `moin here secure confirm`, which stops the guard. It stops it only when the firewall is what `/etc/moin/config.yml` says. If it never comes, the guard opens port 22 again. So a change that would lock you out undoes itself.
5. moin prints the line for your `~/.ssh/config`. It never edits that file itself:

```text
  moin reaches my-server at 100.64.0.7 from now on.
  For ssh of your own, point my-server at the tailnet. In ~/.ssh/config, set:
    Host my-server
      HostName 100.64.0.7
```

moin itself needs no line: it keeps the server's name and connects to it at its tailnet address, which `~/.config/moin/servers` keeps beside the name. It is the address, not the tailnet name: the address stays when the server gets a new name. A server you added by its address, like `root@203.0.113.7`, keeps working the same way. For ssh of your own, moin prints `ssh root@100.64.0.7`.

From then on, `moin deploy` goes over Tailscale. To the rest of the internet, port 22 is gone.

- It needs a Tailscale account, and Tailscale on your laptop, logged in, with its `tailscale` command. moin checks that before the server joins a tailnet. Without it, the server stays as it is.
- On a Mac, the Tailscale app from [tailscale.com/download](https://tailscale.com/download) adds the `tailscale` command: Settings, CLI integration, Install Now. The app from the App Store has no such button.
- Over Tailscale, sshd or Tailscale SSH may answer. What counts is that a new SSH session over Tailscale works.
- moin closes port 22. sshd on another port stays open to the internet, until `moin secure` closes every port.
- Tailscale keeps `41641/udp` open, for direct connections. If it is closed, Tailscale still works, through its relays.
- Said no? moin says `Port 22 stays open to the internet. Close it later with moin secure --server my-server`, and `moin` shows a `!` line until it is closed: `my-server: port 22 is open to the internet.`
- A server's Tailscale key expires, and then SSH to it stops. Two weeks before, the server alerts and `moin` shows it. Better: turn key expiry off for the server. Tailscale admin console, Machines, the server, the ⋯ menu, Disable key expiry.

## Tailnet Lock

Turn it on. With [Tailnet Lock](https://tailscale.com/kb/1226/tailnet-lock), a new device joins your tailnet only when one of your own devices signs it. Not even Tailscale can add one.

Without it, whoever controls your Tailscale account could add a device to your tailnet, and reach your server's SSH.

## Cloudflare Tunnel and the firewall

```bash
moin secure --server my-server
```

It closes public SSH as above, then asks for the token of a Cloudflare Tunnel. Make one in the Cloudflare dashboard: Networks, Tunnels, Create a tunnel, Cloudflared. The token is the long text after `--token`. Enter without one keeps the web on ports 80 and 443.

This closes the last open ports:

- **Web through Cloudflare Tunnel.** Visitors come through Cloudflare. Ports 80 and 443 close. Cloudflare serves HTTPS.
- **A firewall around the rest.** moin adds its own table to nftables, the firewall built into Linux. It lets in what the server needs, and drops everything else.

After it, no public TCP port is left on the server.

- It needs a Cloudflare account with your domain in it.
- Cloudflare sees the web traffic it carries. That is the trade.
- The instant address, `*.sslip.io`, needs ports 80 and 443. Behind the tunnel, use your own domain.
- Your provider may have a cloud firewall in front of the server. moin does not touch it.
- Every minute the daemon compares the firewall with `/etc/moin/config.yml`. When they differ, it loads the rules again. Someone changed or removed them? They are back within a minute.
- `/etc/moin/firewall.nft` is a copy of the rules for boot. It loads them before the network comes up.
- Ports your apps publish, like `5432` in a `compose.yml`, are closed to the internet too. Your tailnet still reaches them. Without a tunnel, 80 and 443 stay open for the web.
- The tunnel takes the web only once it reaches Cloudflare. With a wrong token, the web stays where it was.
- In the tunnel's Public Hostnames, send each domain to `http://moin-traefik:8080`.
- `moin secure --server my-server --tunnel off` takes the web out of the tunnel. It comes on ports 80 and 443 again.

### A server without apps

A server can run moin with no app. Then moin is only there for the firewall, the knocks and the reports. `moin servers add root@203.0.113.7 --name my-server` sets it up. It starts no proxy. So nothing listens on 80 and 443. `moin secure --server my-server` closes public SSH. It closes every other port too. It does not ask about a tunnel, because nothing needs to come in. The first deploy starts the proxy. Then 80 and 443 open.

## The proxy

The proxy takes the web traffic of every app, on ports 80 and 443 or from the tunnel. It is the part of moin that faces the internet. So it gets as little as it can:

- It has no Docker access.
- It writes only its own folder, `/var/lib/moin/traefik`: its certificates.
- It reads the routes from `/var/lib/moin/routes`, one file per app, read-only. moin writes that file when the app deploys, and removes it with the app. The proxy can't change the routes.
- An app's password is in that file as a bcrypt hash. Never the password.
- It never sees the env vars or the data of your apps.

The proxy also keeps your apps apart:

- Each app has its own network. Apps share one only when you put them on it, with `moin networks add`. There each answers only to its app's name. [Several apps on one server](/docs/deploy#several-apps-on-one-server)
- The proxy joins the network of each service with a domain. It never joins a network of `moin networks`.
- So an app reaches another only like a visitor does, on its domain, with HTTPS and its password. Unless both are on one network: then it reaches every port of the other.
- The proxy's own network, `moin-proxy`, holds only the proxy and the tunnel. No app can join it.
- Only the tunnel can tell the proxy how a visitor came, like `https`. An app that tries is not believed.

## Knocks

Bots try every new server within minutes: SSH, databases, admin pages. Each connection attempt is a knock. Once public SSH is closed, moin's firewall drops them, and counts each one under the name of its port.

```bash
moin knocks --server my-server
```

```text
my-server
PORT       HOUR   TODAY   7 DAYS   YEAR      TOTAL     PER MINUTE
ssh        47     1,120   7,904    131,220   240,017   0.8
postgres   6      142     1,003    17,436    30,551    0.1
all        71     1,843   12,880   212,904   389,117   1.2
Connection attempts, all dropped. Counted since March 2, 2026.
```

- Without a server, it shows every server, one after the other. `--json` prints the numbers for a script.
- Ports 80 and 443 are not counted: who comes there is a visitor.
- Until public SSH is closed, nothing is counted.
- Every report tells your watchers the knocks of the day.

## A second wall

moin's firewall closes every port on the server and counts the knocks. For defense in depth, put your provider's firewall in front of it too.

- Let in Tailscale, UDP port 41641, and ping.
- With a Cloudflare Tunnel, let in nothing else. Without one, also TCP ports 80 and 443 for the web.
- The trade: a knock your provider drops never reaches the server, so moin cannot count it.

## The way back in

Lost your laptop, or your tailnet? Use your provider's web console. It is a screen and a keyboard on the server, in your browser.

Log in there as root and run:

```bash
/usr/local/bin/moin unlock
```

It opens public port 22 again, and starts sshd if it is off. Then SSH works as on day one. The full path also works with `sudo`, which may not look in `/usr/local/bin`.

It works even when `/etc/moin/config.yml` has a mistake. Then moin can't tell what else is closed, so it takes its whole firewall down. Every port an app publishes, like a database on 5432, is open to the internet then too. Fix the file and run `moin unlock` once more.

Otherwise no port opens by itself. Only the guard does, in the 2 minutes after a change that did not let you back in.

`moin daemon uninstall` without `--apps` opens port 22 too, and takes the firewall away: `moin unlock` goes with moin, so nothing may stay closed behind it. The tunnel stays. It still carries the web. [Remove moin](/docs/cli#remove-moin-from-a-server)

## Troubleshooting

**This computer does not reach the server over Tailscale.** moin says so, and public SSH stays open. Turn Tailscale on here, in the same tailnet, then `moin secure --server my-server` again.

**Both are in the tailnet, but port 22 does not answer.** Your tailnet's rules keep them apart. moin prints the fix, with the name your rules know this computer by. In the Tailscale admin console, Access controls, add a tag for servers and let this computer reach it on port 22:

```json
"tagOwners": {"tag:server": ["autogroup:admin"]},
"grants": [{"src": ["ada@example.com"], "dst": ["tag:server"], "ip": ["tcp:22"]}]
```

The source is this computer: its tags if it has any, like `tag:laptop`, else your login. Then give the server the tag: Machines, the server, the ⋯ menu, Edit ACL tags, `tag:server`. Then `moin secure --server my-server` again. A tagged server's key does not expire.

**moin says "No new SSH session over Tailscale came through".** The change closed something that kept you out. Wait 2 minutes: the guard opens port 22 again by itself. Then `ssh my-server` over the public address works, and `moin secure --server my-server` tries again.

**`moin` says Tailscale does not run on the server.** SSH only comes through it. In your provider's web console, run `tailscale up`, or `/usr/local/bin/moin unlock`.

## Updates

Your server never updates by itself. Not moin, not ever.

```bash
moin update
moin update --server my-server
```

- `moin update` updates the CLI on your laptop.
- `moin update --server my-server` puts that same version on the server, over SSH. Your apps keep running.
- A server older than v1.0.0-beta.48 is too old for `moin update --server`. Download moin v1.0.0-beta.48 from [GitHub](https://github.com/axadrn/moin/releases/tag/v1.0.0-beta.48), run its `update --server my-server`, then `moin update --server my-server` again. Do not uninstall moin or add the server again.
- Once an hour at most the CLI asks GitHub for the newest release, and says so when one is out. You decide when. A watcher you run asks GitHub the same, once an hour. `MOIN_NO_UPDATE_CHECK=1` turns it off, on your laptop and where the watcher runs. [New versions](/docs/cli#new-versions)
- `moin deploy` says so when the server runs another version than your CLI. The watcher's pages show the version of each server.
- A server that runs an older moin than the newest release is outdated. `moin servers`, the terminal UI and the watcher's pages say so.

Each release is signed. moin checks the signature before it installs anything. The signing key never leaves a protected place in GitHub: only a release tag reaches it, and only after a maintainer approves.

How that works, in short:

- A hash is the fingerprint of a file. Change one bit, and it is a different hash.
- `SHA256SUMS` lists the hash of every file of a release.
- The signature proves that list is ours. Only our private key can make it. Every moin checks it with the public key built into it.
- So: the signature proves the list, the list names the hash, the hash proves the file. A file that does not match the signed list is never installed.

How a server gets moin, with `moin servers add` and `moin update --server my-server`:

- The CLI downloads the release for the server, checks its signature and its hash.
- It sends the file to the server over SSH, with that hash.
- The server checks the hash again before it swaps the file. So a cut-off upload is never installed.
- The server runs the new file once. It must say the version of your CLI. Only then it replaces the old one and restarts the daemon.
- The server never reaches GitHub for an update. SSH is all it needs.

The files:

- Every download comes from the GitHub release: the binaries, `SHA256SUMS`, and two signatures of it.
- `SHA256SUMS.sig` is for the CLI. It checks it itself, for `moin update` and before it sends moin to a server.
- `SHA256SUMS.sshsig` is for `cli.sh`. It checks it with `ssh-keygen`, which every Mac and Linux has. It needs OpenSSH 8.1 or newer: `ssh -V` says which.
- Both are made with the same key. A second key, the spare, is kept offline. moin trusts both the same. So the spare can take over when the first key is lost, but it cannot block a stolen one. That takes a new release without the stolen key.

Check a download by hand, the way `cli.sh` does:

```bash
curl -fsSLO https://github.com/axadrn/moin/releases/download/v1.2.3/moin-linux-amd64
curl -fsSLO https://github.com/axadrn/moin/releases/download/v1.2.3/SHA256SUMS
curl -fsSLO https://github.com/axadrn/moin/releases/download/v1.2.3/SHA256SUMS.sshsig
cat > allowed_signers <<'KEYS'
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHZMF3btxHJfEbOLX18SK74qTn0WuUetbX1hHSiEsNyw
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICtglRxa7QWCtSE+7Pvtv0fy2TcTuvoxj3OvBGYlAyoU
KEYS
ssh-keygen -Y verify -f allowed_signers -I moin-release -n moin-release -s SHA256SUMS.sshsig < SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS
```

You want `Good "moin-release" signature`, then `OK` next to the binary. On a Mac, `shasum -a 256 --check --ignore-missing SHA256SUMS`. Anything else: do not run it.

## If a watcher is hacked

A watcher only listens. If someone takes it over:

- **They see** the names of your servers and apps, your domains, and when backups and checks ran.
- **They see** your alert channels as reports come in: the Telegram bot token and chat, the Slack, Discord or webhook addresses, and for an email the SMTP server, user and password you set with `moin alerts add`. A watcher holds them only in memory so it can alert you when the server can't, never on disk or in a database. A stolen database or backup holds none.
- **They can** post to those channels, and send mail as that SMTP user. Nothing more: a channel reaches no server. So give moin channels of their own: a bot, a webhook, an SMTP user that can only send. Make a new bot token, webhook or SMTP password, then `moin alerts rm` the old one and `moin alerts add` the new.
- **They can** silence its alerts. So run two watchers, best at two providers.
- **They can't** reach any server. A daemon sends reports out, and acts on nothing that comes back. The one exception is the upload address of a copy, above: the most a false one gets is an encrypted copy.

What a watcher holds:

- **Your own watcher and moin cloud** keep alert channels only in memory, from the last report, never on disk or in a database. A stolen database or backup holds none. After a restart, alerts go to the watcher's own channel until the server reports again.
- **Both** send a server's alerts only to public addresses: a webhook over `https://`, an email through a public SMTP server. They follow no redirect. A report can't make a watcher knock on its own network.
- **An email** goes out only after the SMTP server turned on TLS with STARTTLS. Without it nothing is sent, the password least of all.
- **On the way**, a report goes only over HTTPS, or inside your tailnet.

## If a server is hacked

Then they are root on it, as you are. They can read its apps, its data and its env vars. They can also use its bucket key, and that key can delete copies.

That is why moin cloud keeps a second copy the server can only add to, never delete. [moin cloud](/docs/cloud#a-copy-your-server-cant-delete)

## What moin encrypts, and with what

Almost all crypto is built from four building blocks:

| The picture | Its real name | Usually used for | What moin uses it for |
| --- | --- | --- | --- |
| **A mailbox.** Anyone drops a letter in with the public key. Only the private key opens it. | Asymmetric crypto: a public key you share, and a private key you keep | Agreeing on a key with someone you never met. Signing: only the private key can sign, and anyone with the public key can check it | SSH and Tailscale, backups with age (a tool that encrypts files), the key exchange of HTTPS, the signature on each release |
| **A safe with one key.** The same key locks and opens it. | Symmetric crypto: AES, ChaCha20 | Encrypting lots of data fast | The content of each backup copy, and the data over SSH, Tailscale and HTTPS once a key is agreed |
| **A meat grinder.** It turns anything into a fingerprint, called a hash. Nothing turns it back. | A hash: SHA-256, bcrypt. HMAC is a fingerprint with a secret in it | Storing passwords. Checking that nothing was changed | The tokens moin cloud keeps, the app password, the watcher's sign-in cookie, the signature on webhook alerts, the sums of each download |
| **A die nobody can predict.** Real chance. | Cryptographic random numbers: Go's `crypto/rand` | Making keys and tokens | Every key, token and password moin makes |

There are more kinds, built for special jobs. Secret sharing splits a key, so that any two of three people can open it together. A zero-knowledge proof shows you know something without saying what. Homomorphic encryption computes on data that stays encrypted. moin uses none of them.

A quantum computer could one day open the mailbox kind. The other three hold.

| Where | What for | With what | Safe against quantum computers? |
| --- | --- | --- | --- |
| Backups | every copy, in your bucket and in moin cloud | [age](https://age-encryption.org): the copy locked with ChaCha20-Poly1305, its own key sealed with ML-KEM-768 and X25519. [Encryption](/docs/backups#encryption) | yes |
| Releases | that a download is ours | an Ed25519 signature, checked by moin and by `ssh-keygen` | not yet. It waits until OpenSSH and Go can check an ML-DSA signature |
| Downloads | that a file is whole | SHA-256 sums of each release, and of the Railpack moin fetches | yes |
| SSH | your commands to the server | the `ssh` of your system. With sshd, [OpenSSH 9.0](https://www.openssh.org/txt/release-9.0) and newer pick sntrup761x25519, [10.0](https://www.openssh.org/txt/release-10.0) and newer mlkem768x25519. Tailscale SSH offers mlkem768x25519 first, from [Go's SSH](https://github.com/golang/crypto/blob/v0.59.0/ssh/common.go) | depends on your ssh |
| Tailscale | the private network to your server | [WireGuard](https://www.wireguard.com/protocol/): Curve25519, ChaCha20-Poly1305 | not yet |
| TLS moin makes | reports to watchers, copies to your bucket and moin cloud, the CLI to moin cloud and GitHub, webhook alerts. Email alerts over SMTP with STARTTLS | Go's TLS as it comes, which offers X25519MLKEM768 first | depends on the other side |
| Your apps' HTTPS | visitors on ports 80 and 443 | Traefik 3.6, with [Go's TLS as it comes](https://github.com/traefik/traefik/blob/v3.6.25/pkg/tls/tlsmanager.go), X25519MLKEM768 first. Certificates from Let's Encrypt, signed with [RSA 4096](https://doc.traefik.io/traefik/reference/install-configuration/tls/certificate-resolvers/acme/) | the key exchange depends on the browser. The certificates: not yet |
| Cloudflare Tunnel | the web of your apps through Cloudflare | cloudflared [prefers X25519MLKEM768](https://github.com/cloudflare/cloudflared/blob/2026.9.3/crypto/doc.go) to Cloudflare, with a classic fallback | yes, unless it falls back |
| moin cloud | sign-in links, sessions, the tokens of your servers | random, and kept only as a SHA-256 fingerprint | yes |
| App password | the password page in front of an app | a bcrypt hash. Never the password | yes |
| Watcher | its sign-in cookie | HMAC-SHA256, with a key from your password | yes |
| Webhook alerts | that an alert comes from your watcher | an HMAC-SHA256 signature | yes |
| Deploy key | a branch moin follows, read only | an Ed25519 key, made with `ssh-keygen` | not yet |
| Secrets on your server | env vars, the config, keys | plain files that only root can read, [below](#where-your-secrets-live). moin does not encrypt them on top | nothing to break |
| Random values | keys, tokens, passwords moin makes | Go's `crypto/rand` | yes |

moin uses the crypto that Go or the tool brings, as it comes. Nothing is made by hand.

moin cloud keeps some things plain, not encrypted: your email, the IDs of your payment at Stripe, the names of your servers, apps and databases, the last reports (without alert channels), domains, outages, and the times and sizes of your copies.

Litestream, a tool that copies a database to a bucket with every change, copies moin cloud's own database to a private bucket. That copy has no key of its own today, because Litestream 0.5 removed its encryption. So the plain things above are readable in it. No alert channel is in the database, and the tokens stay fingerprints. The copy gets encrypted once Litestream can again ([#323](https://github.com/axadrn/moin/issues/323)).

## Where your secrets live

On your server, and only there. Root only.

| File | What is in it |
| --- | --- |
| `/var/lib/moin/apps/<app>/app.env` | the env vars of one app |
| `/etc/moin/config.yml` | the bucket key, the alert tokens and SMTP passwords, the watcher tokens, the Cloudflare Tunnel token |
| `/etc/moin/backup.key` | the server's own backup key, which opens its copies |
| `/var/lib/moin/apps/<app>/deploy.key` | the read-only deploy key of an app that follows a branch |
| `/root/.docker/config.json` | the logins of the private registries, from `moin registry set`. Mode 600 |

They reach the server over your SSH connection, and nothing else. No copy of them is kept anywhere but on the server.

Every file moin keeps on a server, secret or not: [Files on the server](/docs/how-it-works#files-on-the-server)

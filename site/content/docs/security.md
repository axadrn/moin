---
title: "Security"
nav: "Security"
description: "Four simple rules, a factual comparison against Dokploy, Coolify, and Kamal, and every technical detail of how moin locks down your server."
group: "Docs"
order: 5
---

Every open port is a door. Every dashboard holding SSH keys is a master key to all your servers.

moin follows four simple rules.

1. There is no web panel on your server. `moin web` runs only on your laptop (`127.0.0.1`) with a one-time token and strict CSRF/CSP, leaving zero admin ports open on your server.
2. There are two one-way roads. Commands go from the CLI to your server over SSH, and reports go from the daemon to moin cloud (`cloud.moin.run`). moin cloud can never command your server, with one exception: a single encrypted backup PUT URL.
3. Doors stay closed and the proxy stays isolated. Tailscale closes port 22, Cloudflare Tunnel closes ports 80 and 443, and Traefik has no Docker socket and reads routes read-only.
4. A hacked server cannot read or delete your backups. Every copy is encrypted with post-quantum age (ML-KEM-768 + X25519) before leaving the server, protected by a bucket lock or append-only moin cloud storage, and restored and checked every day.

## Side by side: moin vs Dokploy vs Coolify vs Kamal

Every cell below comes from our sourced comparison. See [/compare](/compare) for every citation, link, and the uncloud and Dokku rows.

| Security check | moin | Dokploy | Coolify | Kamal |
| --- | --- | --- | --- | --- |
| Who can command your server | You, over SSH (moin cloud cannot) | Whoever runs Dokploy (SSH key, often root) | Whoever runs Coolify (keeps SSH private key) | Who has SSH |
| Open ports | 80 & 443; none with tunnel | 3000 & SSH (+ 80/443) | 8000, 6001, 6002 & SSH (+ 80/443) | SSH (22) |
| Proxy Docker socket | No Docker access | Yes (read-write on recreate) | Yes (read-only still full API) | No Docker access |
| Blast radius of a break-in | That one server | Every remote server | Every server it manages | That one server |
| Encrypted backups | Always (age, post-quantum) | Not documented | Not documented | No backups |
| Un-deletable backups | Bucket lock or moin cloud | Its key can delete | Its key can delete | No backups |
| Signed releases, checked | Yes (Ed25519 + SHA-256) | Not checked | Not checked | Not documented |
| Security advisories (2 yrs) | None | 135 (64 critical, 45 high, 24 med, 2 low) | 70 (21 critical, 26 high, 15 med, 8 low) | None (2 for kamal-proxy) |

## Who can command your server

Only someone who can SSH to your server as root can command it. Nobody else can.

moin cloud cannot, and we cannot. It only receives reports and encrypted backups. The daemon acts on nothing moin cloud returns, with one exception: after a backup, moin cloud hands back one pre-signed HTTPS PUT URL to a public address, and the daemon uploads once without following redirects.

Non-root SSH users need passwordless sudo and hold the same power as root. With `moin follow`, whoever can push to the followed branch or image tag can deploy too. See [Deploy from CI](/docs/deploy#deploy-from-ci).

## The local web UI

`moin web` runs only on your laptop and disappears when you exit. No port opens on your server and no keys leave your machine.

It binds strictly to `127.0.0.1` on a random free port with no `0.0.0.0` option. The first visit exchanges a one-time URL token for an `HttpOnly`, `SameSite=Strict` cookie and strips the token from the URL. Replays return `403`.

Requests with any `Host` header other than `127.0.0.1:<port>` are rejected to block DNS rebinding. Every POST requires a matching `Origin`, `Sec-Fetch-Site: same-origin` when sent, and a per-session CSRF header. No CORS headers are sent.

Commands run by spawning the local `moin` CLI with the same question pipe as the TUI, under a strict nonce-based CSP.

## The team

Your team is the SSH public keys in `/root/.ssh/authorized_keys`. There are no moin accounts and no roles. See [Teams & Agents](/docs/teams).

```bash
moin key --server my-server
moin key add anna.pub --name anna --server my-server
moin key rm anna --server my-server
```

`moin key add` accepts plain public keys only (no options, never private keys). `moin key rm` uses SSH's own parser, asks first, and never removes root's last plain key.

With Tailscale enabled, your tailnet ACLs also govern who can reach port 22.

## SSH only over Tailscale

A fresh server answers SSH on public port 22. Right after the first deploy, moin asks to close it:

```text
? Close public SSH, only Tailscale from now on? [y/N]
```

moin installs and joins Tailscale using an auth key or login link, opens a new SSH session over Tailscale, and checks that the host key matches. Only then does it close public port 22, after setting a 2-minute guard timer that reopens port 22 automatically.

A second Tailscale SSH session runs `moin here secure confirm` to disarm the guard. If it never arrives, port 22 opens back up by itself. moin saves the server's `100.x.y.z` tailnet address in `~/.config/moin/servers` and prints the snippet for your `~/.ssh/config`.

Install Tailscale and sign in on your computer first. On macOS, use the installer from [tailscale.com/download](https://tailscale.com/download), not the App Store version.

Tailscale keeps `41641/udp` open for direct connections. Disable key expiry for server machines in the Tailscale admin console (or tag them); moin alerts two weeks before a key expires. If you say no during setup, moin keeps showing a `!` line until you run `moin server secure --server my-server`.

## Tailnet Lock

Turn on [Tailnet Lock](https://tailscale.com/kb/1226/tailnet-lock) so a new device can join your tailnet only when one of your own devices signs it. Not even Tailscale can add one without your signature.

## No open ports

Most servers can close every inbound port and still deploy, accept SSH, and serve visitors. Inbound connections start from outside; outbound connections start from your server, and nobody can initiate a session with a machine that only dials out.

By hand on a plain VPS, you install Tailscale with `tailscale up --ssh`, deny incoming traffic in `ufw` while allowing `tailscale0`, and route web traffic through a Cloudflare Tunnel. Watch out for Docker's trap: a published port like `ports: "5432:5432"` bypasses `ufw` because Docker writes its own iptables rules first, so bind local ports to `127.0.0.1` or omit `ports` altogether.

moin automates all of this for you. `moin server secure --server my-server` moves SSH onto Tailscale, optionally connects a Cloudflare Tunnel, and locks everything else down with nftables rules that Docker cannot bypass.

See also [How one server ended up with no open ports](https://axeladrian.com/blog/no-open-ports).

## Cloudflare Tunnel and the firewall

```bash
moin server secure --server my-server
```

This closes public SSH as above, then asks for a Cloudflare Tunnel token (from the Cloudflare dashboard under Networks, Tunnels, Cloudflared). Press Enter to skip the tunnel and keep ports 80 and 443 open.

With a tunnel enabled, ports 80 and 443 close and you route each Public Hostname to `http://moin-traefik:8080`. moin's nftables table drops everything else, including published Docker ports like 5432.

The daemon compares live firewall rules against `/etc/moin/config.yml` every minute and restores them if altered. `/etc/moin/firewall.nft` loads at boot before the network comes up.

Keep the trade-off in mind: Cloudflare sees traffic it proxies, and `*.sslip.io` requires ports 80 and 443. You can turn the tunnel off anytime with `moin server secure --server my-server --tunnel off`.

### A server without apps

`moin server add root@203.0.113.7 --name my-server` starts no proxy, so 80 and 443 stay closed. `moin server secure --server my-server` closes SSH and every other port without asking for a tunnel. The first deploy starts the proxy.

## The proxy

Traefik faces the internet, so moin gives it the minimum possible access. It mounts no Docker socket and cannot talk to Docker.

It reads routes read-only from `/var/lib/moin/routes/<app>.yml`, written by moin on deploy, and writes only certificates inside `/var/lib/moin/traefik`. App passwords are bcrypt hashes, and Traefik never sees env vars or app data.

Each app gets its own Docker network. Apps cannot talk directly unless you join them with `moin network add`. The proxy joins only networks for apps with domains—never user-created networks—and only `moin-cloudflared` shares `moin-proxy` with it.

## A second wall

Put your provider's cloud firewall in front of the server for defense in depth. Allow Tailscale (`41641/udp`) and ping, and allow nothing else with a Cloudflare Tunnel (or TCP 80 and 443 without one).

## The way back in

If you lose your laptop or tailnet, open your provider's web console as root and run:

```bash
/usr/local/bin/moin daemon unlock
```

This opens public port 22 and starts `sshd` if stopped. If `/etc/moin/config.yml` is invalid, it drops moin's firewall entirely so you can fix the config and re-run it.

`moin daemon uninstall` (without `--apps`) also opens port 22 and removes the firewall while keeping your tunnel running. See [Remove moin from a server](/docs/cli#remove-moin-from-a-server).

## Troubleshooting

If you cannot reach the server over Tailscale, confirm Tailscale is running on the same tailnet and re-run `moin server secure --server my-server`.

If you are in the tailnet but port 22 is blocked, add a Tailscale ACL grant:

```json
"tagOwners": {"tag:server": ["autogroup:admin"]},
"grants": [{"src": ["ada@example.com"], "dst": ["tag:server"], "ip": ["tcp:22"]}]
```

If moin says no new SSH session over Tailscale came through, wait two minutes and the guard reopens port 22. If Tailscale stopped on the server, run `tailscale up` or `/usr/local/bin/moin daemon unlock` in your provider's web console.

## Updates

Your server never updates by itself. Update when you choose with:

```bash
moin update
moin server update --server my-server
```

At most once an hour, the CLI checks GitHub Releases and prints a notice when a newer version exists. Set `MOIN_NO_UPDATE_CHECK=1` to turn that check off.

CLI and servers always run the same version. A mismatch refuses commands except `moin update`.

Every release ships `SHA256SUMS`, `SHA256SUMS.sig` (verified by moin), and `SHA256SUMS.sshsig` (verified by `ssh-keygen` in `cli.sh`). Signing keys stay locked inside GitHub's `release` environment behind maintainer approval, with a spare key kept offline.

The server never touches GitHub. The CLI downloads the binary, verifies the signature, uploads it over SSH, and the server checks SHA-256 and runs `<new> version` before swapping.

Verify a download by hand:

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

Look for `Good "moin-release" signature` and `OK`. On macOS, use `shasum -a 256 --check --ignore-missing SHA256SUMS`.

## If moin cloud is hacked

Attackers could see server and app names, domains, and backup or check timestamps. Alert channels sit only in memory as reports arrive and are never written to disk or the database, though you should still give moin dedicated bot tokens, webhooks, and send-only SMTP accounts.

They could post to those channels or silence moin cloud alerts, while your servers and their own alerts keep running. They cannot reach or command any server; at worst, a fake upload URL receives an already-encrypted backup.

For outbound safety, moin cloud posts webhooks only over `https://` to public addresses, requires STARTTLS/TLS for SMTP, and follows no redirects.

## If a server is hacked

Attackers get root on that single server. They can read its apps, data, env vars, and its own bucket key—which can delete unlocked backups.

That is why you should [lock your bucket](/docs/backups#lock-your-bucket) or enable [moin cloud backups](/docs/cloud#a-backup-your-server-cant-delete), which a server can append to but never read or delete.

## What moin encrypts, and with what

Every primitive comes straight from Go's standard library or the upstream tool. Nothing is home-grown.

| Where | What for | Algorithm | Post-quantum? |
| --- | --- | --- | --- |
| Backups | Every backup in your bucket and moin cloud | [age](https://age-encryption.org): ChaCha20-Poly1305 + ML-KEM-768 + X25519 | Yes |
| Releases | Authenticity of downloads | Ed25519 (moin + ssh-keygen) | Not yet (awaits OpenSSH/Go ML-DSA) |
| Downloads | Integrity of release binaries & Railpack | SHA-256 | Yes |
| SSH | Commands to your server | System ssh (sntrup761x25519 on OpenSSH 9+, mlkem768x25519 on 10+; Tailscale SSH prefers mlkem768x25519) | Depends on SSH |
| Tailscale | Private mesh network | WireGuard (Curve25519, ChaCha20-Poly1305) | Not yet |
| TLS (outbound) | Reports, backups, GitHub, webhooks, SMTP STARTTLS | Go TLS (X25519MLKEM768 first) | Depends on peer |
| HTTPS (apps) | Visitor traffic on 80/443 | Traefik 3.6 (X25519MLKEM768 first) + Let's Encrypt RSA 4096 | Key exchange depends on browser; cert not yet |
| Cloudflare Tunnel | Traffic through Cloudflare | cloudflared (X25519MLKEM768 preferred) | Yes, unless fallback |
| moin cloud auth | Sign-in links, sessions, server tokens | crypto/rand, stored as SHA-256 hash | Yes |
| App password | Basic-auth gate in front of an app | bcrypt hash | Yes |
| Webhook alerts | Payload authenticity | HMAC-SHA256 | Yes |
| Deploy key | Read-only branch follow | Ed25519 (ssh-keygen) | Not yet |
| Secrets on server | Env vars, config, keys | Root-only plain files ([below](#where-your-secrets-live)) | N/A |
| Random values | Keys, tokens, passwords | Go crypto/rand | Yes |

moin cloud stores non-secret metadata unencrypted (email, Stripe IDs, server, app, and database names, latest report without alert channels, domains, outages, and backup timestamps and sizes). Litestream backs up its SQLite database unencrypted until Litestream re-adds encryption ([#323](https://github.com/axadrn/moin/issues/323)).

## Where your secrets live

On your server, these files are readable only by root (`0600`) and travel only over SSH:

| File | Contents |
| --- | --- |
| `/var/lib/moin/apps/<app>/app.env` | Env vars for one app |
| `/etc/moin/config.yml` | Bucket key, alert tokens/SMTP password, moin cloud token, Cloudflare Tunnel token |
| `/etc/moin/backup.key` | Server's private backup key |
| `/var/lib/moin/apps/<app>/deploy.key` | Read-only deploy key for `moin follow` |
| `/root/.docker/config.json` | Private registry logins from `moin registry add` |

For the full directory tree, see [Files on the server](/docs/how-it-works#files-on-the-server).

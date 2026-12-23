---
title: "Security"
description: "Four simple rules, a factual comparison against Dokploy, Coolify, and Kamal, and every technical detail of how moin locks down your server."
group: "Run"
order: 4
---

Every open port is a door. Every dashboard holding SSH keys is a master key to all your servers.

moin follows **four simple rules**:

1. **No web panel on your server.** `moin web` runs only on your laptop (`127.0.0.1`) with a one-time token and strict CSRF/CSP. Zero admin ports open on your server.
2. **Two one-way roads.** Commands go CLI → Server over SSH. Reports go Daemon → `moin cloud` (`api.moin.run`). `moin cloud` can never command your server (one exception: a single encrypted backup PUT URL).
3. **Closed doors & isolated proxy.** Tailscale closes port 22. Cloudflare Tunnel closes ports 80 and 443. Traefik has no Docker socket, reads routes read-only, and every app gets its own network.
4. **Backups a hacked server can't read or delete.** Encrypted with `age` (post-quantum `ML-KEM-768` + `X25519`) before leaving the server. Bucket lock or append-only `moin cloud`, restored and checked every day.

## Side by side: moin vs Dokploy vs Coolify vs Kamal

Every cell below comes from our sourced comparison—see [/compare](/compare) for every citation, link, and uncloud/Dokku rows.

| Security check | moin | Dokploy | Coolify | Kamal |
| --- | --- | --- | --- | --- |
| **Who can command your server** | You, over SSH (`moin cloud` cannot) | Whoever runs Dokploy (SSH key, often root) | Whoever runs Coolify (keeps SSH private key) | Who has SSH |
| **Open ports** | 80 & 443; **none** with tunnel | 3000 & SSH (+ 80/443) | 8000, 6001, 6002 & SSH (+ 80/443) | SSH (22) |
| **Proxy Docker socket** | No Docker access | Yes (read-write on recreate) | Yes (read-only still full API) | No Docker access |
| **Blast radius of a break-in** | That one server | Every remote server | Every server it manages | That one server |
| **Encrypted backups** | Always (`age`, post-quantum) | Not documented | Not documented | No backups |
| **Un-deletable backups** | Bucket lock or `moin cloud` | Its key can delete | Its key can delete | No backups |
| **Signed releases, checked** | Yes (Ed25519 + SHA-256) | Not checked | Not checked | Not documented |
| **Security advisories (2 yrs)** | None | 135 (64 critical, 45 high, 24 med, 2 low) | 70 (21 critical, 26 high, 15 med, 8 low) | None (2 for `kamal-proxy`) |

## Who can command your server

Only someone who can SSH to your server as root. Nobody else.

- Not `moin cloud`, not us. `moin cloud` only receives reports and encrypted backups.
- The daemon acts on nothing `moin cloud` answers, with one exception: after a backup, `moin cloud` returns one pre-signed HTTPS PUT URL to a public address. The daemon uploads once and follows no redirects.
- Non-root SSH users need passwordless `sudo` and hold the same power as root.
- With `moin follow`, whoever can push to the followed branch or image tag can deploy too. [Deploy from CI](/docs/deploy#deploy-from-ci)

## The local web UI

`moin web` runs only on your laptop and disappears when you exit. No port opens on your server and no keys leave your machine.

- Binds strictly to `127.0.0.1` on a random free port (no `0.0.0.0` flag).
- Prints a one-time token URL; first load swaps it for an `HttpOnly`, `SameSite=Strict` cookie and strips it from the URL. Replays return `403`.
- Rejects any `Host` header other than `127.0.0.1:<port>` (blocks DNS rebinding).
- Requires matching `Origin`, `Sec-Fetch-Site: same-origin` (when sent), and a per-session CSRF header on every `POST`. No CORS headers.
- Runs commands by spawning the local `moin` CLI with the same question pipe as the TUI, under a strict nonce-based CSP.

## The team

Your team is the SSH public keys in `/root/.ssh/authorized_keys`. No moin accounts, no roles. [Teams](/docs/teams)

```bash
moin key --server my-server
moin key add anna.pub --name anna --server my-server
moin key rm anna --server my-server
```

- `moin key add` accepts plain public keys only (no options, never private keys).
- `moin key rm` uses SSH's own parser, asks first, and never removes root's last plain key.
- With Tailscale, your tailnet ACLs also govern who can reach port 22.

## SSH only over Tailscale

A fresh server answers SSH on public port 22. Right after the first deploy, moin asks to close it:

```text
? Close public SSH, only Tailscale from now on? [y/N]
```

1. moin installs and joins Tailscale (auth key or login link).
2. It opens a new SSH session over Tailscale and checks the host key matches.
3. Only then it closes public port 22—after setting a 2-minute guard timer that reopens port 22 automatically.
4. A second Tailscale SSH session runs `moin here secure confirm` to disarm the guard. If it never arrives, port 22 opens back up by itself.
5. moin saves the server's `100.x.y.z` tailnet address in `~/.config/moin/servers` and prints the snippet for your `~/.ssh/config`.

Tailscale needs to be installed and logged in on your computer first (on Mac, use the installer from [tailscale.com/download](https://tailscale.com/download), not the App Store version).

- Tailscale keeps `41641/udp` open for direct connections.
- Disable key expiry for server machines in the Tailscale admin console (or tag them). moin alerts two weeks before a key expires.
- Said no? `moin` shows a `!` line until you run `moin server secure --server my-server`.

## Tailnet Lock

Turn on [Tailnet Lock](https://tailscale.com/kb/1226/tailnet-lock). Then a new device joins your tailnet only when one of your own devices signs it—not even Tailscale can add one.

## Cloudflare Tunnel and the firewall

```bash
moin server secure --server my-server
```

Closes public SSH as above, then asks for a Cloudflare Tunnel token (Cloudflare dashboard → Networks → Tunnels → Cloudflared). Press Enter to skip the tunnel and keep ports 80 and 443 open.

- **Web via Cloudflare Tunnel.** Ports 80 and 443 close. Route each Public Hostname to `http://moin-traefik:8080`.
- **Zero open TCP ports.** moin's `nftables` table drops everything else, including published Docker ports like `5432` (Docker can't bypass it).
- **Self-healing every minute.** The daemon compares live firewall rules against `/etc/moin/config.yml` and restores them if altered. `/etc/moin/firewall.nft` loads at boot before the network comes up.
- **Note the trade-off:** Cloudflare sees traffic it proxies, and `*.sslip.io` requires ports 80 and 443.
- Turn the tunnel off anytime: `moin server secure --server my-server --tunnel off`.

### A server without apps

`moin server add root@203.0.113.7 --name my-server` starts no proxy, so 80 and 443 stay closed. `moin server secure --server my-server` closes SSH and every other port without asking for a tunnel. The first deploy starts the proxy.

## The proxy

Traefik faces the internet, so moin gives it the minimum possible access:

- **No Docker socket.** It cannot talk to Docker.
- **Read-only routes.** Reads `/var/lib/moin/routes/<app>.yml`, written by moin on deploy.
- **Writes only certificates** inside `/var/lib/moin/traefik`.
- **No secrets.** App passwords are bcrypt hashes; it never sees env vars or app data.

Each app also gets its own Docker network. Apps can't talk directly unless you join them with `moin network add`. The proxy joins only networks for apps with domains—never user-created networks—and only `moin-cloudflared` shares `moin-proxy` with it.

## A second wall

Put your provider's cloud firewall in front of the server for defense in depth:

- Allow Tailscale (`41641/udp`) and ping.
- Allow nothing else with a Cloudflare Tunnel, or TCP `80` and `443` without one.

## The way back in

Lost your laptop or tailnet? Open your provider's web console as root and run:

```bash
/usr/local/bin/moin daemon unlock
```

It opens public port 22 and starts `sshd` if stopped. If `/etc/moin/config.yml` is invalid, it drops moin's firewall entirely—fix the config and re-run it.

`moin daemon uninstall` (without `--apps`) also opens port 22 and removes the firewall while keeping your tunnel running. [Remove moin](/docs/cli#remove-moin-from-a-server)

## Troubleshooting

- **Can't reach the server over Tailscale.** Turn Tailscale on in the same tailnet and re-run `moin server secure --server my-server`.
- **In the tailnet, port 22 blocked.** Add a Tailscale ACL grant:

  ```json
  "tagOwners": {"tag:server": ["autogroup:admin"]},
  "grants": [{"src": ["ada@example.com"], "dst": ["tag:server"], "ip": ["tcp:22"]}]
  ```

- **"No new SSH session over Tailscale came through".** Wait 2 minutes; the guard automatically reopens port 22.
- **Tailscale stopped on the server.** Run `tailscale up` or `/usr/local/bin/moin daemon unlock` in your provider's web console.

## Updates

Your server never updates by itself.

```bash
moin update
moin server update --server my-server
```

- At most once an hour, the CLI checks GitHub Releases and prints a notice if a newer version exists. Set `MOIN_NO_UPDATE_CHECK=1` to disable.
- CLI and servers run the exact same version. A mismatch refuses commands except `moin update`.
- Every release ships `SHA256SUMS`, `SHA256SUMS.sig` (verified by `moin`), and `SHA256SUMS.sshsig` (verified by `ssh-keygen` in `cli.sh`). Signing keys stay locked inside GitHub's `release` environment behind maintainer approval; a spare key lives offline.
- The server never touches GitHub: the CLI downloads, verifies the signature, uploads over SSH, and the server checks SHA-256 and runs `<new> version` before swapping.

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

Look for `Good "moin-release" signature` and `OK`. On macOS use `shasum -a 256 --check --ignore-missing SHA256SUMS`.

## If moin cloud is hacked

- **They see** server/app names, domains, and backup/check timestamps.
- **They see** alert channels only in memory as reports arrive (never written to disk or the database). Give moin dedicated bot tokens, webhooks, and send-only SMTP accounts.
- **They can** post to those channels or silence `moin cloud` alerts. Your servers and their own alerts keep running.
- **They can't** reach or command any server. At worst, a fake upload URL receives an already-encrypted backup.
- **Outbound safety:** `moin cloud` posts webhooks only over `https://` to public addresses, requires STARTTLS/TLS for SMTP, and follows no redirects.

## If a server is hacked

Attackers have root on that single server. They can read its apps, data, env vars, and its own bucket key—which can delete unlocked backups.

That is why you should [lock your bucket](/docs/backups#lock-your-bucket) or enable [moin cloud backups](/docs/cloud#a-backup-your-server-cant-delete), which a server can append to but never read or delete.

## What moin encrypts, and with what

Every primitive comes straight from Go's standard library or the upstream tool. Nothing home-grown.

| Where | What for | Algorithm | Post-quantum? |
| --- | --- | --- | --- |
| Backups | Every backup in your bucket and `moin cloud` | [age](https://age-encryption.org): ChaCha20-Poly1305 + `ML-KEM-768` + `X25519` | Yes |
| Releases | Authenticity of downloads | Ed25519 (`moin` + `ssh-keygen`) | Not yet (awaits OpenSSH/Go ML-DSA) |
| Downloads | Integrity of release binaries & Railpack | SHA-256 | Yes |
| SSH | Commands to your server | System `ssh` (`sntrup761x25519` on OpenSSH 9+, `mlkem768x25519` on 10+; Tailscale SSH prefers `mlkem768x25519`) | Depends on SSH |
| Tailscale | Private mesh network | WireGuard (Curve25519, ChaCha20-Poly1305) | Not yet |
| TLS (outbound) | Reports, backups, GitHub, webhooks, SMTP STARTTLS | Go TLS (`X25519MLKEM768` first) | Depends on peer |
| HTTPS (apps) | Visitor traffic on 80/443 | Traefik 3.6 (`X25519MLKEM768` first) + Let's Encrypt RSA 4096 | Key exchange depends on browser; cert not yet |
| Cloudflare Tunnel | Traffic through Cloudflare | `cloudflared` (`X25519MLKEM768` preferred) | Yes, unless fallback |
| `moin cloud` auth | Sign-in links, sessions, server tokens | `crypto/rand`, stored as SHA-256 hash | Yes |
| App password | Basic-auth gate in front of an app | bcrypt hash | Yes |
| Webhook alerts | Payload authenticity | HMAC-SHA256 | Yes |
| Deploy key | Read-only branch follow | Ed25519 (`ssh-keygen`) | Not yet |
| Secrets on server | Env vars, config, keys | Root-only plain files ([below](#where-your-secrets-live)) | N/A |
| Random values | Keys, tokens, passwords | Go `crypto/rand` | Yes |

`moin cloud` stores non-secret metadata unencrypted (email, Stripe IDs, server/app/database names, latest report without alert channels, domains, outages, backup timestamps/sizes). Litestream backs up its SQLite database unencrypted until Litestream re-adds encryption ([#323](https://github.com/axadrn/moin/issues/323)).

## Where your secrets live

On your server, readable only by root (`0600`), traveling only over SSH:

| File | Contents |
| --- | --- |
| `/var/lib/moin/apps/<app>/app.env` | Env vars for one app |
| `/etc/moin/config.yml` | Bucket key, alert tokens/SMTP password, `moin cloud` token, Cloudflare Tunnel token |
| `/etc/moin/backup.key` | Server's private backup key |
| `/var/lib/moin/apps/<app>/deploy.key` | Read-only deploy key for `moin follow` |
| `/root/.docker/config.json` | Private registry logins from `moin registry add` |

Full server directory tree: [Files on the server](/docs/how-it-works#files-on-the-server).

---
title: "Security"
nav: "Security"
description: "Four simple rules for keeping your server safe, how moin closes ports and locks backups, and every technical detail."
group: "Docs"
order: 5
---

Every open port is a door. moin keeps as few open as it can:

1. **No control panel on your server.** `moin web` runs only on your laptop (`127.0.0.1`).
2. **Only you give commands.** Commands travel over SSH. moin cloud only receives reports and locked backups.
3. **Doors can close.** Tailscale hides SSH (port 22). Cloudflare Tunnel hides ports 80 and 443. Traefik has no Docker access.
4. **Backups are locked.** Encrypted before upload, tested every day, and un-deletable when you lock your bucket or use moin cloud.

## Access

```text
                                  ┌────────────────────────┐
                                  │ Your server            │
┌───────────────┐                 ├────────────────────────┤
│ Internet      ├─ Cloudflare ───▶│ Apps                   │
│ (visitors)    │  Tunnel         │ 0 public TCP ports     │
└───────────────┘                 │                        │
                                  │                        │
┌───────────────┐                 │                        │
│ Your computer ├─ Tailscale ────▶│ SSH                    │
│ (commands)    │ private network │ only your devices      │
└───────────────┘                 │                        │
                                  │                        │
┌───────────────┐                 │                        │
│ moin cloud    │◀─── reports ────┤ moin daemon            │
│ (no commands) │    + backups    │ cannot be commanded    │
└───────────────┘                 └────────────────────────┘
```

### Who can command your server

Only two groups can change your server:

- **Root SSH users** (or non-root SSH users with passwordless sudo).
- **Anyone who can push** to a branch or image tag your server follows, or to any branch in a repository with branch previews on ([Deploy from CI](/docs/deploy#deploy-from-ci)). Branch previews run with the live app's env vars, so only let people you trust push branches to a repo with previews on.

Nobody else. moin cloud can't command your server and we can't either. The daemon ignores everything moin cloud returns except one single-use HTTPS PUT URL after a backup, uploaded once with no redirects.

### The local web UI

`moin web` listens only on `127.0.0.1` on a random free port (never on the network). Opening the one-time link trades its token for a browser-only session cookie (`HttpOnly`, `SameSite=Strict`), and any reuse of that link gets `403`.

Other websites open in your browser can't touch it: requests with an unexpected `Host` header are rejected (so an outside domain pointed at `127.0.0.1` can't sneak in), other sites aren't allowed to read responses, only scripts carrying that page's one-time random token can run, and every POST must match the local `Origin`, `Sec-Fetch-Site: same-origin` (when sent), and a per-session secret token header. Every action runs by calling your local `moin` CLI over SSH.

### The team

Your team is `/root/.ssh/authorized_keys`. No moin accounts, no roles. See [Teams & Agents](/docs/teams).

```bash
moin key --server my-server
moin key add anna.pub --name anna --server my-server
moin key rm anna --server my-server
```

`moin key add` accepts plain public keys only (never private keys). `moin key rm` asks first and refuses to remove root's last plain key. With Tailscale on, your tailnet ACLs also gate port 22.

## Close SSH

### SSH only over Tailscale

Install [Tailscale](https://tailscale.com/download) (standalone installer on macOS, not App Store) and sign in on your laptop first. After your first deploy, moin asks to move SSH onto Tailscale, or run `moin server secure --server my-server`:

1. Opens SSH over Tailscale and verifies the host key with a fresh session.
2. Starts a 2-minute guard timer and closes public port 22.
3. Confirms over a second Tailscale SSH session. If that never arrives, port 22 reopens after two minutes.
4. Saves the server's `100.x.y.z` tailnet address in `~/.config/moin/servers`.

Turn off key expiry for your server in the Tailscale admin console (moin warns two weeks before expiry). Tailscale keeps `41641/udp` open for direct connections.

### Tailnet Lock

Turn on [Tailnet Lock](https://tailscale.com/kb/1226/tailnet-lock) so no new device can join your tailnet unless one of your own devices signs it.

## No open ports

A server that only dials out leaves zero public TCP ports to attack. `moin server secure --server my-server` moves SSH onto Tailscale, optionally connects a Cloudflare Tunnel, and loads nftables rules that Docker can't bypass (published `ports:` normally walk past `ufw`).

### Cloudflare Tunnel and the firewall

```bash
moin server secure --server my-server
```

After closing public SSH, paste a Cloudflare Tunnel token (from Cloudflare → Networks → Tunnels → Cloudflared), or press Enter to keep ports 80 and 443 open.

- **With a tunnel:** ports 80 and 443 close; route each Public Hostname to `http://moin-traefik:8080`. Cloudflare sees web traffic, and `*.sslip.io` links need 80/443. Turn it off anytime with `moin server secure --server my-server --tunnel off`.
- **Self-healing firewall:** moin's `inet moin` nftables table drops all other inbound traffic (including published Docker ports), loads at boot from `/etc/moin/firewall.nft`, and self-heals every minute against `/etc/moin/config.yml`.
- **Server without apps:** `moin server add` starts no proxy, so 80 and 443 stay closed until your first deploy.
- **Second wall:** optionally mirror these rules in your provider's cloud firewall (allow `41641/udp`, ping, and 80/443 only without a tunnel).

### The proxy

Traefik (`moin-traefik`) routes visitors to your apps. It has no Docker socket, can't control Docker, and can't read env vars or app data.

It reads routes read-only from `/var/lib/moin/routes/<app>.yml` and writes only certificates in `/var/lib/moin/traefik`. Each app has its own Docker network; the proxy joins only networks of apps with domains (never user networks), and shares `moin-proxy` only with `moin-cloudflared`.

## Locked out

### The way back in

Lost your laptop or tailnet? Open your provider's web console as root and run:

```bash
/usr/local/bin/moin daemon unlock
```

This reopens public port 22 and starts `sshd` if stopped (and drops moin's firewall if `/etc/moin/config.yml` is broken). `moin daemon uninstall` (without `--apps`) also opens port 22. See [daemon in the CLI Reference](/docs/cli#daemon).

If you're in the tailnet but port 22 is blocked, add a Tailscale ACL grant for `tcp:22`:

```json
"tagOwners": {"tag:server": ["autogroup:admin"]},
"grants": [{"src": ["ada@example.com"], "dst": ["tag:server"], "ip": ["tcp:22"]}]
```

## Updates

Your server never updates by itself. Update when you choose:

```bash
moin update
moin server update --server my-server
```

- **Verified locally, sent over SSH:** your laptop downloads the release, checks its Ed25519 signature and SHA-256 hash, and uploads it over SSH. Your server never talks to GitHub.
- **Checked before switching:** the server checks SHA-256 and runs `<new> version` before replacing the binary, then restarts the daemon while apps stay up.
- **One version everywhere:** mismatched CLI and server versions refuse commands except `moin update`. Set `MOIN_NO_UPDATE_CHECK=1` to disable the hourly GitHub version check.

Verify a release by hand with `ssh-keygen`:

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

## If hacked

### If a server is hacked

An attacker gets root on that one server: its apps, data, env vars, and bucket key. [Lock your bucket](/docs/backups#lock-your-bucket) or enable [moin cloud backups](/docs/cloud#a-backup-your-server-cant-delete) so a compromised server can't delete backups.

### If moin cloud is hacked

An attacker could see server names, app names, domains, and backup times, or send/silence moin cloud alerts. They can't reach or command your server, and can't read encrypted backups. Your servers, apps, bucket backups, and server-side alerts keep running. Alert credentials live in memory only and are never written to disk; webhooks require public `https://` with no redirects, and SMTP requires STARTTLS/TLS.

For a sourced security comparison against Dokploy, Coolify, Kamal, uncloud, and Dokku, see [/compare](/compare).

## Encryption

### What moin encrypts, and with what

Every tool and algorithm comes straight from Go's standard library or the upstream project.

| Where | Purpose | Algorithm | Post-quantum? |
| --- | --- | --- | --- |
| Backups | Bucket & moin cloud backups | [age](https://age-encryption.org): ChaCha20-Poly1305 + ML-KEM-768 + X25519 | Yes |
| Releases | Download authenticity | Ed25519 (`moin` + `ssh-keygen`) | Not yet |
| Downloads | Release & Railpack integrity | SHA-256 | Yes |
| SSH | Commands to your server | System ssh (`mlkem768x25519` on OpenSSH 10+ / Tailscale SSH) | Depends on SSH |
| Tailscale | Private mesh | WireGuard (Curve25519, ChaCha20-Poly1305) | Not yet |
| TLS (outbound) | Reports, webhooks, SMTP | Go TLS (`X25519MLKEM768` first) | Depends on peer |
| HTTPS (apps) | Visitor traffic on 80/443 | Traefik 3.6 (`X25519MLKEM768`) + Let's Encrypt RSA 4096 | Key exchange only |
| Cloudflare Tunnel | Traffic through Cloudflare | cloudflared (`X25519MLKEM768`) | Yes |
| moin cloud auth | Sessions & server tokens | `crypto/rand`, stored as SHA-256 hash | Yes |
| App password | Basic-auth gate | bcrypt hash | Yes |
| Webhook alerts | Payload authenticity | HMAC-SHA256 | Yes |
| Deploy key | `moin follow` & `moin preview` | Ed25519 (`ssh-keygen`) | Not yet |

moin cloud backs up its own SQLite database every 5 minutes (`VACUUM INTO`, gzip, post-quantum `age`) with a daily restore check.

## Secrets

### Where your secrets live

On your server, these files are root-only (`0600`) and travel only over SSH:

| File | Contents |
| --- | --- |
| `/var/lib/moin/apps/<app>/app.env` | App env vars |
| `/etc/moin/config.yml` | Bucket key, alert tokens/SMTP password, cloud token, tunnel token |
| `/etc/moin/backup.key` | Server's private backup key |
| `/var/lib/moin/apps/<app>/deploy.key` | Read-only deploy key for `follow` and `preview` |
| `/root/.docker/config.json` | Private registry logins |

Full tree: [Server files](/docs/how-it-works#server-files).

---
title: "Security"
nav: "Security"
description: "How moin minimizes attack surface on your Linux VPS: zero admin ports, SSH-only commands, Tailscale SSH, nftables, Cloudflare Tunnel, isolated Traefik v3.8.3, and post-quantum age encryption."
group: "Docs"
order: 6
---

Every open port is an attack surface. moin enforces four core rules:

1. **Zero admin ports on your server.** There is no remote web dashboard; `moin web` binds only to `127.0.0.1` on your computer.
2. **SSH is the only command path.** Every server mutation travels over SSH with your key. `moin cloud` only receives outbound reports and encrypted backups.
3. **Ports close cleanly.** `Tailscale` hides SSH (port 22), `Cloudflare Tunnel` hides ports 80 and 443, `nftables` blocks all other inbound traffic (including published Docker ports), and `Traefik` has zero Docker socket access.
4. **Encrypted, immutable backups.** Every backup is encrypted with post-quantum `age` before upload, restore-tested daily, and protected from deletion by S3 Object Lock or `moin cloud`'s 14-day R2 lock.

## Access

```text
                                  ┌────────────────────────┐
                                  │ Your Linux VPS         │
┌───────────────┐                 ├────────────────────────┤
│ Internet      ├─ Cloudflare ───▶│ Apps                   │
│ (visitors)    │  Tunnel         │ 0 public TCP ports     │
└───────────────┘                 │                        │
                                  │                        │
┌───────────────┐                 │                        │
│ Your computer ├─ Tailscale ────▶│ SSH                    │
│ (commands)    │  tailnet        │ only your devices      │
└───────────────┘                 │                        │
                                  │                        │
┌───────────────┐                 │                        │
│ moin cloud    │◀─── reports ────┤ moin-daemon            │
│ (no commands) │    + backups    │ takes no commands      │
└───────────────┘                 └────────────────────────┘
```

### Who can command your server

Only two groups can change code or configuration on your server:

- **Root SSH users** (or non-root SSH users with passwordless `sudo`).
- **Anyone with push access** to the git branch or tag in `follow` of a `moin.yml`, or to the image it runs ([Auto-deploy](/docs/deploy#auto-deploy)).

Nobody else. `moin cloud` has no SSH key and cannot command your server. `moin-daemon` ignores all response data from `moin cloud` except a single-use presigned HTTPS `PUT` URL bound to the exact backup byte size, uploaded once with redirects disabled.

### The local web UI

`moin web` binds strictly to `127.0.0.1` on a random free port (never exposed on LAN or WAN). Opening the one-time URL exchanges its token for a browser-only session cookie (`HttpOnly`, `SameSite=Strict`); reusing the link returns `403`.

Cross-origin and DNS rebinding protections are enforced on every request: unexpected `Host` headers are rejected, cross-origin reads are blocked, inline scripts require a per-page CSP nonce, and every `POST` validates `Origin`, `Sec-Fetch-Site: same-origin` (when sent), and a per-session CSRF token header. Every action executes by spawning your local `moin` CLI over SSH.

### The team

Server access is managed directly in `/root/.ssh/authorized_keys` with zero moin accounts or proprietary RBAC. See [Teams & Agents](/docs/teams).

```bash
moin key --server prod-1
moin key add anna.pub --name anna --server prod-1
moin key rm anna --server prod-1
```

`moin key add` accepts plain SSH public keys only (never private keys). `moin key rm` confirms first and refuses to delete root's last plain key. When Tailscale is enabled, your tailnet ACLs also gate port 22.

## Close SSH

### SSH only over Tailscale

Install [Tailscale](https://tailscale.com/download) (standalone installer on macOS, not the App Store build) and sign in on your computer first. After your first deploy, confirm when moin offers to secure SSH, or run `moin server secure --server prod-1`:

1. Enables Tailscale SSH and verifies the host key over a fresh Tailscale session.
2. Starts a 2-minute systemd guard timer (`moin daemon unlock`) and blocks public port 22 via `nftables`.
3. Verifies connectivity over a second Tailscale SSH session. If verification does not complete, port 22 automatically reopens after 2 minutes.
4. Records the server's `100.x.y.z` tailnet address in `~/.config/moin/servers`.

Disable key expiry for your server in the Tailscale admin console (moin alerts 14 days before expiry). Tailscale uses `41641/udp` for direct WireGuard connections.

### Tailnet Lock

Enable [Tailnet Lock](https://tailscale.com/kb/1226/tailnet-lock) so no new node can join your tailnet unless signed by one of your trusted devices.

## No open ports

A server that only makes outbound connections leaves zero public TCP ports exposed. `moin server secure --server prod-1` moves SSH onto Tailscale, optionally starts a Cloudflare Tunnel, and loads an `nftables` policy that Docker cannot bypass (published Docker `ports:` bypass `ufw` by default).

### Cloudflare Tunnel and the firewall

```bash
moin server secure --server prod-1
```

After closing public SSH, paste a Cloudflare Tunnel token (Cloudflare → Networks → Tunnels → Cloudflared), or press Enter to keep ports 80 and 443 open directly.

- **With a tunnel:** ports 80 and 443 close; route each Public Hostname to `http://moin-traefik:8080`. Note that Cloudflare terminates TLS and `*.sslip.io` instant links require direct ports 80/443. Turn off anytime with `moin server secure --server prod-1 --tunnel off`.
- **Self-healing `nftables`:** moin's `inet moin` table drops all unsolicited inbound traffic (including Docker forwarded ports), loads at boot via `/etc/moin/firewall.nft` (`moin-firewall.service`), and reconciles every minute against `/etc/moin/config.yml`.
- **Idle servers:** `moin server add` does not start Traefik, so ports 80 and 443 stay closed until your first deploy.
- **Provider firewall:** optionally mirror the same policy in your VPS provider's cloud firewall (allow `41641/udp`, ICMP ping, and TCP 80/443 only when not using a tunnel).

### The proxy

`moin-traefik` runs pinned `traefik:v3.8.3`. It has no Docker socket mount, cannot inspect or control containers, and cannot read app env vars or volumes.

Traefik reads route files read-only from `/var/lib/moin/routes/<app>.yml` and writes Let's Encrypt certificates only to `/var/lib/moin/traefik`. Each app runs on its own Docker network; `moin-traefik` joins only networks of apps with active domains (never shared app networks) and shares `moin-proxy` only with `moin-cloudflared`.

## Locked out

### The way back in

Lost your computer or tailnet access? Open your VPS provider's web console as `root` and run:

```bash
/usr/local/bin/moin daemon unlock
```

This reopens public TCP port 22, starts `sshd` if stopped, and clears moin's firewall if `/etc/moin/config.yml` is invalid. `moin daemon uninstall` (without `--apps`) also reopens port 22. See [daemon in the CLI Reference](/docs/cli#daemon).

If you are connected to Tailscale but TCP port 22 is blocked by ACLs, add a Tailscale grant for `tcp:22`:

```json
"tagOwners": {"tag:server": ["autogroup:admin"]},
"grants": [{"src": ["ada@example.com"], "dst": ["tag:server"], "ip": ["tcp:22"]}]
```

## Updates

Your server never auto-updates. Upgrade explicitly when ready:

```bash
moin update
moin server update --server prod-1
```

- **Verified on your computer, uploaded over SSH:** your computer downloads the release, verifies its Ed25519 signature (`SHA256SUMS.sshsig`) and SHA-256 digest, and streams the binary over SSH. Your server never connects to GitHub.
- **Verified before swap:** the server checks `sha256sum -c` and executes `moin.new version` before replacing `/usr/local/bin/moin` and restarting `moin-daemon` (running app containers are untouched).
- **Strict version match:** mismatched CLI and server versions refuse commands except `moin update`. Set `MOIN_NO_UPDATE_CHECK=1` to disable the hourly local update check.

Verify a release manually with `ssh-keygen`:

```bash
curl -fsSLO https://github.com/axadrn/moin/releases/download/v2.0.0/moin-linux-amd64
curl -fsSLO https://github.com/axadrn/moin/releases/download/v2.0.0/SHA256SUMS
curl -fsSLO https://github.com/axadrn/moin/releases/download/v2.0.0/SHA256SUMS.sshsig
cat > allowed_signers <<'KEYS'
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHZMF3btxHJfEbOLX18SK74qTn0WuUetbX1hHSiEsNyw
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICtglRxa7QWCtSE+7Pvtv0fy2TcTuvoxj3OvBGYlAyoU
KEYS
ssh-keygen -Y verify -f allowed_signers -I moin-release -n moin-release -s SHA256SUMS.sshsig < SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS
```

## If hacked

### If a server is hacked

An attacker with root on one VPS gains access to that server's containers, data, env vars, and S3 bucket credentials. Enable S3 Object Lock ([Lock your bucket](/docs/backups#lock-your-bucket)) or [moin cloud backups](/docs/cloud#a-backup-your-server-cant-delete) so a compromised server cannot delete or overwrite your backup history.

### If moin cloud is hacked

An attacker could read metadata (server names, app names, domains, backup timestamps) or trigger/suppress `moin cloud` alerts. They cannot connect to or command your servers, and cannot decrypt `age`-encrypted backups. Your servers, apps, S3 backups, and server-side alerts keep operating normally. Alert channel credentials stay in memory only and are never written to disk; webhooks require public `https://` with redirects disabled, and SMTP requires STARTTLS or TLS.

See [/compare](/compare) for a sourced security comparison against Dokploy, Coolify, Kamal, uncloud, and Dokku.

## Encryption

### What moin encrypts, and with what

Every cryptographic primitive comes from Go's standard library or the upstream tool.

| Where | Purpose | Algorithm | Post-quantum? |
| --- | --- | --- | --- |
| Backups | S3 bucket and `moin cloud` R2 backups | [age](https://age-encryption.org): ChaCha20-Poly1305 + ML-KEM-768 + X25519 | Yes |
| Releases | Release signature verification | Ed25519 (`moin` + `ssh-keygen`) | Not yet |
| Downloads | Release and Railpack integrity | SHA-256 | Yes |
| SSH | Commands to your server | System `ssh` (`mlkem768x25519` on OpenSSH 10+ / Tailscale SSH) | Depends on SSH |
| Tailscale | Private mesh | WireGuard (Curve25519, ChaCha20-Poly1305) | Not yet |
| Outbound TLS | Reports, webhooks, SMTP | Go TLS (`X25519MLKEM768` preferred) | Depends on peer |
| App HTTPS | Visitor traffic on 80/443 | `traefik:v3.8.3` (`X25519MLKEM768`) + Let's Encrypt RSA 4096 | Key exchange only |
| Cloudflare Tunnel | Traffic via Cloudflare | `cloudflared` (`X25519MLKEM768`) | Yes |
| `moin cloud` auth | Sessions and server tokens | `crypto/rand`, stored as SHA-256 hash | Yes |
| App password | HTTP basic auth | bcrypt hash | Yes |
| Webhook alerts | Payload integrity | HMAC-SHA256 | Yes |
| Git token | Private repos in `follow:` | Read-only token saved on the server, never in Git | Not yet |

`moin cloud` backs up its own SQLite database every 5 minutes (`VACUUM INTO`, gzip, post-quantum `age`) with a daily restore check.

## Secrets

### Where your secrets live

All secret files on your server are root-only (`0600`) and travel exclusively over SSH:

| File | Contents |
| --- | --- |
| `/var/lib/moin/apps/<app>/app.env` | App environment variables |
| `/etc/moin/config.yml` | S3 bucket secret key, alert tokens/SMTP password, cloud token, tunnel token |
| `/etc/moin/backup.key` | Server's private `age` backup key |
| `/etc/moin/config.yml` (`git`) | Read-only git host tokens for private `follow:` repos |
| `/root/.docker/config.json` | Private Docker registry credentials |

Full filesystem layout: [Server files](/docs/how-it-works#server-files).

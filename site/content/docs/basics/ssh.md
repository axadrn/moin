---
title: "SSH and keys"
nav: "SSH"
description: "SSH is how your computer logs in to your server. Make a key. Give the server its public half. moin server add gives it a name."
group: "Basics"
order: 4
---

SSH is an encrypted line from your computer to your server. moin sends every command over it, using a key instead of a password.

## Two halves

```text
your computer                       your server
┌──────────────────┐                ┌─────────────────────────────┐
│ id_ed25519       │                │ /root/.ssh/authorized_keys  │
│ private: secret  │ ── proves ──▶  │   contains the public key   │
│                  │                │   line from id_ed25519.pub  │
│ id_ed25519.pub   │                │                             │
└──────────────────┘                └─────────────────────────────┘
```

- **Private key (`id_ed25519`):** stays on your computer. Never share or paste it anywhere.
- **Public key (`id_ed25519.pub`):** goes on the server. Anyone can see it, and it only opens for your private key.

When you connect, your computer proves it holds the private key without ever sending it.

## Make a key

On your computer:

```bash
ssh-keygen -t ed25519 -C "ada@computer"
```

Press Enter to accept `~/.ssh/id_ed25519` and set a passphrase so a stolen laptop cannot open your server. Unlock the key once with `ssh-add` so your computer's key helper remembers it (`moin` talks to all servers at once and cannot prompt for a passphrase).

Print the public half and paste that `ssh-ed25519` line into your provider's form:

```bash
cat ~/.ssh/id_ed25519.pub
```

## Log in

```bash
ssh root@203.0.113.7
```

The first time, SSH asks to trust the server's fingerprint. Type `yes` to save it in `~/.ssh/known_hosts`. If that fingerprint ever changes later, stop and investigate. Type `exit` to log out.

## Name the server

Add the server once to give it a short name stored on the server:

```bash
moin server add root@203.0.113.7
```

After that, use `--server my-server` in every moin command. Teammates who add the same server get the same name automatically.

moin uses your existing SSH keys and `~/.ssh/known_hosts`. Non-root users like `ada@203.0.113.7` work with passwordless `sudo`. For custom ports, jump hosts (logging in through another server), or alternate keys, configure a `Host` in `~/.ssh/config`:

```text
Host my-box
  HostName 203.0.113.7
  User root
  Port 2222
  IdentityFile ~/.ssh/work_ed25519
```

Then run `moin server add my-box`.

## Team keys

Everyone makes their own key; never share a private key.

```bash
moin key --server my-server
moin key add anna.pub --name anna --server my-server
moin key rm anna --server my-server
```

`moin key add` only accepts public `.pub` files and refuses private keys. [The team](/docs/security#the-team)

## If it fails

- **`Permission denied (publickey)`:** check that your `.pub` line is on the server and `IdentityFile` points to the right key.
- **Lost laptop or leaked key:** remove that key from another computer with `moin key rm ada --server my-server`, or through your provider's web console, and make a new one.
